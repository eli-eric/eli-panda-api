package zoneservice

import (
	"context"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"panda/apigateway/helpers"
	"panda/apigateway/services/zone-service/models"
	"strings"

	"github.com/google/uuid"
	"github.com/neo4j/neo4j-go-driver/v5/neo4j"
)

var (
	ErrNotFound       = errors.New("zone not found")
	ErrDuplicateCode  = errors.New("zone with this code already exists in this facility")
	ErrSelfParent     = errors.New("zone cannot be its own parent")
	ErrParentNotFound = errors.New("parent zone not found")
	ErrMaxDepth       = errors.New("parent zone is already a subzone (max 2 levels of nesting)")
	ErrConflictSub    = errors.New("zone has subzones")
	ErrConflictSys    = errors.New("zone is referenced by systems")
	ErrCSVHeader      = errors.New("failed to read CSV header")
	ErrCSVColumns     = errors.New("CSV must have 'name' and 'code' columns")

	ErrDefaultParentSystemNotFound = errors.New("default parent system not found in this facility")
)

type ZoneService struct {
	neo4jDriver *neo4j.DriverWithContext
}

type IZoneService interface {
	GetAllZones(facilityCode, search string, page, pageSize int, sorting *[]helpers.Sorting) ([]models.Zone, int64, error)
	GetZoneByUID(uid, facilityCode string) (models.Zone, error)
	CreateZone(facilityCode, userUID string, req *models.ZoneCreateRequest) (models.Zone, error)
	UpdateZone(uid, facilityCode, userUID string, req *models.ZoneUpdateRequest) (models.Zone, error)
	DeleteZone(uid, facilityCode, userUID string) error
	ImportZones(facilityCode, userUID string, file io.Reader) (models.ZoneImportResult, error)
}

func NewZoneService(driver *neo4j.DriverWithContext) IZoneService {
	return &ZoneService{neo4jDriver: driver}
}

func (svc *ZoneService) GetAllZones(facilityCode, search string, page, pageSize int, sorting *[]helpers.Sorting) (result []models.Zone, totalCount int64, err error) {
	ctx := context.Background()
	session, _ := helpers.NewNeo4jSession(*svc.neo4jDriver)
	defer session.Close(ctx)

	limit := pageSize
	if limit <= 0 {
		limit = 50
	}
	skip := 0
	if page > 1 {
		skip = (page - 1) * limit
	}

	query := GetAllZonesQuery(facilityCode, search, skip, limit, sorting)
	result, err = helpers.GetNeo4jArrayOfNodes[models.Zone](session, query)
	helpers.ProcessArrayResult(&result, err)

	if err != nil {
		return result, 0, err
	}

	countQuery := GetAllZonesCountQuery(facilityCode, search)
	totalCount, err = helpers.GetNeo4jSingleRecordSingleValue[int64](session, countQuery)

	return result, totalCount, err
}

func (svc *ZoneService) GetZoneByUID(uid, facilityCode string) (result models.Zone, err error) {
	ctx := context.Background()
	session, _ := helpers.NewNeo4jSession(*svc.neo4jDriver)
	defer session.Close(ctx)

	query := GetZoneByUIDQuery(uid, facilityCode)
	result, err = helpers.GetNeo4jSingleRecordAndMapToStruct[models.Zone](session, query)
	return result, err
}

func (svc *ZoneService) CreateZone(facilityCode, userUID string, req *models.ZoneCreateRequest) (result models.Zone, err error) {
	ctx := context.Background()
	session, _ := helpers.NewNeo4jSession(*svc.neo4jDriver)
	defer session.Close(ctx)

	return svc.createZoneWithSession(session, facilityCode, userUID, req)
}

func (svc *ZoneService) createZoneWithSession(session neo4j.SessionWithContext, facilityCode, userUID string, req *models.ZoneCreateRequest) (result models.Zone, err error) {
	// validate code uniqueness per facility
	codeCount, err := helpers.GetNeo4jSingleRecordSingleValue[int64](session, CheckZoneCodeExistsQuery(req.Code, facilityCode, ""))
	if err != nil {
		return result, err
	}
	if codeCount > 0 {
		return result, ErrDuplicateCode
	}

	// validate default parent system before any writes
	if req.DefaultParentSystemUID != nil && *req.DefaultParentSystemUID != "" {
		if err := validateDefaultParentSystem(session, *req.DefaultParentSystemUID, facilityCode); err != nil {
			return result, err
		}
	}

	uid := uuid.New().String()

	if req.ParentUID != nil && *req.ParentUID != "" {
		if err := validateParentIsRoot(session, *req.ParentUID, facilityCode); err != nil {
			return result, err
		}

		query := CreateSubZoneQuery(uid, req.Name, req.Code, req.Notes, facilityCode, *req.ParentUID, userUID)
		result, err = helpers.WriteNeo4jReturnSingleRecordAndMapToStruct[models.Zone](session, query)
	} else {
		query := CreateRootZoneQuery(uid, req.Name, req.Code, req.Notes, facilityCode, userUID)
		result, err = helpers.WriteNeo4jReturnSingleRecordAndMapToStruct[models.Zone](session, query)
	}

	if err != nil {
		return result, err
	}

	if req.DefaultParentSystemUID == nil || *req.DefaultParentSystemUID == "" {
		// the create query already projected everything (the import path never sets one)
		return result, nil
	}

	setQuery := SetDefaultParentSystemRelQuery(uid, *req.DefaultParentSystemUID, facilityCode)
	if err = helpers.WriteNeo4jAndReturnNothing(session, setQuery); err != nil {
		return result, err
	}

	// re-read so the response carries the default parent system (the create queries build their
	// return value inline and do not know about it). The zone is already committed, so a failed
	// re-read must not turn a successful create into an error - keep the create's own result.
	if reread, rereadErr := helpers.GetNeo4jSingleRecordAndMapToStruct[models.Zone](session, GetZoneByUIDQuery(uid, facilityCode)); rereadErr == nil {
		result = reread
	}
	return result, nil
}

func (svc *ZoneService) UpdateZone(uid, facilityCode, userUID string, req *models.ZoneUpdateRequest) (result models.Zone, err error) {
	ctx := context.Background()
	session, _ := helpers.NewNeo4jSession(*svc.neo4jDriver)
	defer session.Close(ctx)

	// check zone exists in this facility
	_, err = helpers.GetNeo4jSingleRecordAndMapToStruct[models.Zone](session, GetZoneByUIDQuery(uid, facilityCode))
	if err != nil {
		if isNoRecords(err) {
			return result, ErrNotFound
		}
		return result, err
	}

	// validate code uniqueness (exclude current zone)
	codeCount, err := helpers.GetNeo4jSingleRecordSingleValue[int64](session, CheckZoneCodeExistsQuery(req.Code, facilityCode, uid))
	if err != nil {
		return result, err
	}
	if codeCount > 0 {
		return result, ErrDuplicateCode
	}

	// validate parent before any writes (only when explicitly provided)
	if req.ParentUID != nil && *req.ParentUID != "" {
		if *req.ParentUID == uid {
			return result, ErrSelfParent
		}
		if err := validateParentIsRoot(session, *req.ParentUID, facilityCode); err != nil {
			return result, err
		}
	}

	// validate default parent system before any writes (only when explicitly provided)
	if req.DefaultParentSystemUID != nil && *req.DefaultParentSystemUID != "" {
		if err := validateDefaultParentSystem(session, *req.DefaultParentSystemUID, facilityCode); err != nil {
			return result, err
		}
	}

	// update properties
	updateQuery := UpdateZoneQuery(uid, req.Name, req.Code, req.Notes, facilityCode, userUID)
	err = helpers.WriteNeo4jAndReturnNothing(session, updateQuery)
	if err != nil {
		return result, err
	}

	// mutate parent only when explicitly provided (nil = preserve current parent)
	if req.ParentUID != nil {
		// remove existing parent rel
		removeQuery := RemoveParentRelQuery(uid, facilityCode)
		err = helpers.WriteNeo4jAndReturnNothing(session, removeQuery)
		if err != nil {
			return result, err
		}

		// set new parent if non-empty (empty string = explicit detach to root)
		if *req.ParentUID != "" {
			setQuery := SetParentRelQuery(uid, *req.ParentUID, facilityCode)
			err = helpers.WriteNeo4jAndReturnNothing(session, setQuery)
			if err != nil {
				return result, err
			}
		}
	}

	// mutate default parent system only when explicitly provided (nil = preserve current value)
	if req.DefaultParentSystemUID != nil {
		if *req.DefaultParentSystemUID == "" {
			// empty string = explicit detach
			err = helpers.WriteNeo4jAndReturnNothing(session, RemoveDefaultParentSystemRelQuery(uid, facilityCode))
		} else {
			// one query, so the old relationship survives if the new system no longer matches
			err = helpers.WriteNeo4jAndReturnNothing(session, SetDefaultParentSystemRelQuery(uid, *req.DefaultParentSystemUID, facilityCode))
		}
		if err != nil {
			return result, err
		}
	}

	// re-read updated zone
	result, err = helpers.GetNeo4jSingleRecordAndMapToStruct[models.Zone](session, GetZoneByUIDQuery(uid, facilityCode))
	return result, err
}

func (svc *ZoneService) DeleteZone(uid, facilityCode, userUID string) error {
	ctx := context.Background()
	session, _ := helpers.NewNeo4jSession(*svc.neo4jDriver)
	defer session.Close(ctx)

	// check zone exists in this facility
	_, err := helpers.GetNeo4jSingleRecordAndMapToStruct[models.Zone](session, GetZoneByUIDQuery(uid, facilityCode))
	if err != nil {
		if isNoRecords(err) {
			return ErrNotFound
		}
		return err
	}

	// check subzones
	subCount, err := helpers.GetNeo4jSingleRecordSingleValue[int64](session, CheckZoneHasSubzonesQuery(uid, facilityCode))
	if err != nil {
		return err
	}
	if subCount > 0 {
		return ErrConflictSub
	}

	// check system references
	sysCount, err := helpers.GetNeo4jSingleRecordSingleValue[int64](session, CheckZoneHasSystemRefsQuery(uid, facilityCode))
	if err != nil {
		return err
	}
	if sysCount > 0 {
		return ErrConflictSys
	}

	// soft delete + history log
	err = helpers.WriteNeo4jAndReturnNothingMultipleQueries(session,
		helpers.SoftDeleteNodeQuery(uid),
		helpers.HistoryLogQuery(uid, "DELETE", userUID))

	return err
}

func (svc *ZoneService) ImportZones(facilityCode, userUID string, file io.Reader) (result models.ZoneImportResult, err error) {
	ctx := context.Background()
	reader := csv.NewReader(file)
	reader.TrimLeadingSpace = true

	// read header
	header, err := reader.Read()
	if err != nil {
		return result, fmt.Errorf("%w: %v", ErrCSVHeader, err)
	}

	colIndex := mapCSVColumns(header)
	if colIndex["name"] == -1 || colIndex["code"] == -1 {
		return result, ErrCSVColumns
	}

	// single session for entire import (including creates)
	session, _ := helpers.NewNeo4jSession(*svc.neo4jDriver)
	defer session.Close(ctx)

	rowNum := 1
	for {
		record, err := reader.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			result.Errors = append(result.Errors, fmt.Sprintf("row %d: %s", rowNum+1, err.Error()))
			rowNum++
			continue
		}
		rowNum++

		// bounds check
		if colIndex["name"] >= len(record) || colIndex["code"] >= len(record) {
			result.Errors = append(result.Errors, fmt.Sprintf("row %d: too few columns", rowNum))
			continue
		}

		name := strings.TrimSpace(record[colIndex["name"]])
		code := strings.TrimSpace(record[colIndex["code"]])

		if name == "" || code == "" {
			result.Errors = append(result.Errors, fmt.Sprintf("row %d: name and code are required", rowNum))
			continue
		}

		// check if zone exists
		existing, existErr := helpers.GetNeo4jSingleRecordSingleValue[int64](session,
			CheckZoneCodeExistsQuery(code, facilityCode, ""))

		if existErr != nil {
			result.Errors = append(result.Errors, fmt.Sprintf("row %d: error checking existence: %s", rowNum, existErr.Error()))
			continue
		}

		if existing > 0 {
			result.Skipped++
			continue
		}

		// handle parent
		var parentUID *string
		if colIndex["parentCode"] != -1 && colIndex["parentCode"] < len(record) {
			parentCode := strings.TrimSpace(record[colIndex["parentCode"]])
			if parentCode != "" {
				parentZone, pErr := helpers.GetNeo4jSingleRecordAndMapToStruct[models.Zone](session,
					GetZoneByCodeAndFacilityQuery(parentCode, facilityCode))

				if pErr != nil {
					result.Errors = append(result.Errors, fmt.Sprintf("row %d: parent zone '%s' not found", rowNum, parentCode))
					continue
				}

				if parentZone.ParentZone != nil {
					result.Errors = append(result.Errors, fmt.Sprintf("row %d: parent zone '%s' is already a subzone (max 2 levels)", rowNum, parentCode))
					continue
				}

				parentUID = &parentZone.UID
			}
		}

		// create zone using shared session
		req := &models.ZoneCreateRequest{
			Name:      name,
			Code:      code,
			ParentUID: parentUID,
		}
		_, createErr := svc.createZoneWithSession(session, facilityCode, userUID, req)
		if createErr != nil {
			result.Errors = append(result.Errors, fmt.Sprintf("row %d: %s", rowNum, createErr.Error()))
			continue
		}

		result.Created++
	}

	return result, nil
}

func validateParentIsRoot(session neo4j.SessionWithContext, parentUID, facilityCode string) error {
	type parentCheck struct {
		UID       string `json:"uid"`
		HasParent bool   `json:"hasParent"`
	}

	check, err := helpers.GetNeo4jSingleRecordAndMapToStruct[parentCheck](session, CheckParentIsRootQuery(parentUID, facilityCode))
	if err != nil {
		if isNoRecords(err) {
			return ErrParentNotFound
		}
		return fmt.Errorf("error validating parent zone: %w", err)
	}
	if check.HasParent {
		return ErrMaxDepth
	}

	return nil
}

func validateDefaultParentSystem(session neo4j.SessionWithContext, systemUID, facilityCode string) error {
	count, err := helpers.GetNeo4jSingleRecordSingleValue[int64](session, CheckSystemExistsInFacilityQuery(systemUID, facilityCode))
	if err != nil {
		if isNoRecords(err) {
			return ErrDefaultParentSystemNotFound
		}
		return fmt.Errorf("error validating default parent system: %w", err)
	}
	if count == 0 {
		return ErrDefaultParentSystemNotFound
	}

	return nil
}

func isNoRecords(err error) bool {
	return errors.Is(err, helpers.ERR_NO_ROWS)
}

func mapCSVColumns(header []string) map[string]int {
	colIndex := map[string]int{
		"name":       -1,
		"code":       -1,
		"parentCode": -1,
	}
	for i, col := range header {
		normalized := strings.TrimSpace(strings.ToLower(col))
		switch normalized {
		case "name":
			colIndex["name"] = i
		case "code":
			colIndex["code"] = i
		case "parentcode", "parent_code":
			colIndex["parentCode"] = i
		}
	}
	return colIndex
}
