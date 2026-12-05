package systemsService

import (
	"errors"
	"fmt"
	"strings"

	"panda/apigateway/helpers"
	"panda/apigateway/services/systems-service/models"
)

// Stock/Trash containers: (:Facility)-[:HAS_DEFAULT_SYSTEM {purpose: 'STOCK'|'TRASH'}]->(:System).
// A configured container never holds an item directly (every item in it sits in its own
// subsystem) and cannot be deleted while configured.

// ErrContainerProtected is returned when deleting a configured container (or an ancestor of one).
var ErrContainerProtected = errors.New("system is a configured stock/trash container")

// containerHoldsItemMarker is the apoc.util.validate message of the in-tx "container must be
// empty" guard of PUT /v1/facility/default-systems.
const containerHoldsItemMarker = "CONTAINER_HOLDS_ITEM"

var containerFields = map[string]string{models.ContainerStock: "stockSystem", models.ContainerTrash: "trashSystem"}

// containerPurposeCypher renders the container purpose (STOCK | TRASH | null) of system alias.
func containerPurposeCypher(alias string) string {
	return `head([(:Facility)-[cd:HAS_DEFAULT_SYSTEM]->(` + alias + `) | cd.purpose])`
}

func systemRefCypher(alias string) string {
	return fmt.Sprintf(`{uid: %[1]s.uid, name: coalesce(%[1]s.name, ""), systemCode: %[1]s.systemCode}`, alias)
}

func GetFacilityDefaultSystemsQuery(facilityCode string) helpers.DatabaseQuery {
	pick := func(purpose string) string {
		return fmt.Sprintf(`head([(f)-[:HAS_DEFAULT_SYSTEM{purpose: '%s'}]->(s:System{deleted: false}) | %s])`, purpose, systemRefCypher("s"))
	}
	return helpers.DatabaseQuery{
		Query: `MATCH (f:Facility{code: $facilityCode})
			RETURN {stock: ` + pick(models.ContainerStock) + `, trash: ` + pick(models.ContainerTrash) + `} AS result`,
		ReturnAlias: "result",
		Parameters:  map[string]interface{}{"facilityCode": facilityCode},
	}
}

type containerCandidate struct {
	models.SystemRef
	Deleted     bool    `json:"deleted"`
	InFacility  bool    `json:"inFacility"`
	HoldsItem   bool    `json:"holdsItem"`
	SystemLevel *string `json:"systemLevel"`
}

func containerCandidateQuery(uid, facilityCode string) helpers.DatabaseQuery {
	return helpers.DatabaseQuery{
		Query: `MATCH (s:System{uid: $uid})
			RETURN {uid: s.uid, name: coalesce(s.name, ""), systemCode: s.systemCode,
				deleted: coalesce(s.deleted, false),
				systemLevel: s.systemLevel,
				inFacility: exists((s)-[:BELONGS_TO_FACILITY]->(:Facility{code: $facilityCode})),
				holdsItem: exists((s)-[:CONTAINS_ITEM]->(:Item))} AS result`,
		ReturnAlias: "result",
		Parameters:  map[string]interface{}{"uid": uid, "facilityCode": facilityCode},
	}
}

// setDefaultSystemQuery replaces the facility's container of one purpose (uid nil = clear).
// The facility is write-locked first; the target is re-checked in the transaction.
func setDefaultSystemsQuery(facilityCode, userUID string, targets map[string]*string, changesJSON string) helpers.DatabaseQuery {
	params := map[string]interface{}{"facilityCode": facilityCode, "userUID": userUID, "changes": changesJSON}
	query := `MATCH (u:User{uid: $userUID})
		MATCH (f:Facility{code: $facilityCode})
		SET f._patchLock = true
		REMOVE f._patchLock
		WITH f, u
		`
	for _, purpose := range []string{models.ContainerStock, models.ContainerTrash} {
		uid, ok := targets[purpose]
		if !ok {
			continue
		}
		pKey := "purpose" + purpose
		params[pKey] = purpose
		query += fmt.Sprintf(`CALL { WITH f OPTIONAL MATCH (f)-[d:HAS_DEFAULT_SYSTEM{purpose: $%s}]->() DELETE d }
		`, pKey)
		if uid == nil {
			continue
		}
		uKey := "uid" + purpose
		params[uKey] = *uid
		query += fmt.Sprintf(`MATCH (c%[1]s:System{uid: $%[2]s, deleted: false})-[:BELONGS_TO_FACILITY]->(f)
		CALL apoc.util.validate(exists((c%[1]s)-[:CONTAINS_ITEM]->(:Item)), '%[3]s', [])
		CREATE (f)-[:HAS_DEFAULT_SYSTEM{purpose: $%[4]s}]->(c%[1]s)
		WITH f, u
		`, purpose, uKey, containerHoldsItemMarker, pKey)
	}
	query += `CREATE (f)-[:WAS_UPDATED_BY{at: datetime(), action: "UPDATE", changes: $changes}]->(u)
		RETURN true AS result`
	return helpers.DatabaseQuery{Query: query, ReturnAlias: "result", Parameters: params}
}

// ContainerInSubtreeQuery reports whether uid or any live descendant is a configured container.
func ContainerInSubtreeQuery(uid string) helpers.DatabaseQuery {
	return helpers.DatabaseQuery{
		Query: `MATCH (r:System{uid: $uid})
			OPTIONAL MATCH (r)-[:HAS_SUBSYSTEM*0..50]->(s:System)<-[:HAS_DEFAULT_SYSTEM]-(:Facility)
			WHERE coalesce(s.deleted, false) = false
			RETURN count(s) > 0 AS result`,
		ReturnAlias: "result",
		Parameters:  map[string]interface{}{"uid": uid},
	}
}

func (svc *SystemsService) GetFacilityDefaultSystems(facilityCode string) (models.FacilityDefaultSystems, error) {
	session, _ := helpers.NewNeo4jSession(*svc.neo4jDriver)
	defer session.Close()
	result, err := helpers.GetNeo4jSingleRecordAndMapToStruct[models.FacilityDefaultSystems](session, GetFacilityDefaultSystemsQuery(facilityCode))
	if errors.Is(err, helpers.ERR_NO_ROWS) {
		return result, helpers.ERR_NOT_FOUND
	}
	return result, err
}

func (svc *SystemsService) resolveContainerCandidate(uid, purpose, facilityCode string) (*models.SystemRef, error) {
	session, _ := helpers.NewNeo4jSession(*svc.neo4jDriver)
	defer session.Close()
	c, err := helpers.GetNeo4jSingleRecordAndMapToStruct[containerCandidate](session, containerCandidateQuery(uid, facilityCode))
	if errors.Is(err, helpers.ERR_NO_ROWS) || (err == nil && (c.Deleted || !c.InFacility)) {
		return nil, validationErr("system %s not found in the facility", uid)
	}
	if err != nil {
		return nil, err
	}
	if c.HoldsItem {
		return nil, validationErr("system %s holds a physical item and cannot be a container", uid)
	}
	// every item in a container sits in its own subsystem of the purpose's child level
	if level := containerChildLevel(purpose); !isAllowedChildLevel(c.SystemLevel, level) {
		return nil, validationErr("a %s system cannot be the %s container: it does not allow %s subsystems", *c.SystemLevel, purpose, level)
	}
	ref := c.SystemRef
	return &ref, nil
}

// SetFacilityDefaultSystems sets/clears the facility's Stock and Trash containers and audits the
// change on the Facility. Re-sending the current values is a no-op.
func (svc *SystemsService) SetFacilityDefaultSystems(facilityCode, userUID string, req *models.SetDefaultSystemsRequest) (models.FacilityDefaultSystems, error) {
	current, err := svc.GetFacilityDefaultSystems(facilityCode)
	if err != nil {
		return current, err
	}
	requested := map[string]*models.Optional[models.UIDRef]{models.ContainerStock: req.Stock, models.ContainerTrash: req.Trash}
	currentRefs := map[string]*models.SystemRef{models.ContainerStock: current.Stock, models.ContainerTrash: current.Trash}
	if req.Stock != nil && req.Trash != nil && req.Stock.Value != nil && req.Trash.Value != nil && req.Stock.Value.UID == req.Trash.Value.UID {
		return current, validationErr("stock and trash must be different systems")
	}

	targets := map[string]*string{}
	var changes []helpers.ChangeEntry
	for _, purpose := range []string{models.ContainerStock, models.ContainerTrash} {
		patch := requested[purpose]
		if patch == nil {
			continue
		}
		var next *models.SystemRef
		if patch.Value != nil {
			if next, err = svc.resolveContainerCandidate(patch.Value.UID, purpose, facilityCode); err != nil {
				return current, err
			}
		}
		before := len(changes)
		changes = helpers.AppendIfChanged(changes, containerFields[purpose], helpers.ChangeTypeCodebook, systemRefCodebook(currentRefs[purpose]), systemRefCodebook(next))
		if len(changes) > before {
			if next == nil {
				targets[purpose] = nil
			} else {
				targets[purpose] = &next.UID
			}
		}
	}
	if err := svc.checkSwappedContainers(targets, currentRefs); err != nil {
		return current, err
	}
	if len(changes) == 0 {
		return current, nil
	}

	session, _ := helpers.NewNeo4jSession(*svc.neo4jDriver)
	defer session.Close()
	if _, err := helpers.WriteNeo4jAndReturnSingleValue[bool](session, setDefaultSystemsQuery(facilityCode, userUID, targets, helpers.MarshalChanges(changes))); err != nil {
		if errors.Is(err, helpers.ERR_NO_ROWS) {
			return current, validationErr("container system no longer available")
		}
		if strings.Contains(err.Error(), containerHoldsItemMarker) {
			return current, validationErr("container system holds a physical item")
		}
		return current, err
	}
	return svc.GetFacilityDefaultSystems(facilityCode)
}

// checkSwappedContainers rejects a state where stock and trash would end up the same system.
func (svc *SystemsService) checkSwappedContainers(targets map[string]*string, current map[string]*models.SystemRef) error {
	final := func(purpose string) string {
		if uid, ok := targets[purpose]; ok {
			if uid == nil {
				return ""
			}
			return *uid
		}
		if current[purpose] == nil {
			return ""
		}
		return current[purpose].UID
	}
	if s := final(models.ContainerStock); s != "" && s == final(models.ContainerTrash) {
		return validationErr("stock and trash must be different systems")
	}
	return nil
}

func systemRefCodebook(r *models.SystemRef) *models.CodebookRef {
	if r == nil {
		return nil
	}
	return &models.CodebookRef{UID: r.UID, Name: r.Name, Code: r.SystemCode}
}

// EnsureNotContainerSubtree returns ErrContainerProtected when uid or a descendant is a
// configured container (DELETE /v1/system/{uid} guard).
func (svc *SystemsService) EnsureNotContainerSubtree(uid string) error {
	session, _ := helpers.NewNeo4jSession(*svc.neo4jDriver)
	defer session.Close()
	protected, err := helpers.GetNeo4jSingleRecordSingleValue[bool](session, ContainerInSubtreeQuery(uid))
	if errors.Is(err, helpers.ERR_NO_ROWS) {
		return nil
	}
	if err != nil {
		return err
	}
	if protected {
		return ErrContainerProtected
	}
	return nil
}
