package systemsService

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"panda/apigateway/helpers"
	"panda/apigateway/services/systems-service/models"

	"github.com/labstack/echo/v4"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type fakePlacementReader struct {
	items      map[string]*placementItemState
	systems    map[string]*placementSystemState
	containers map[string]string
	outsideSet map[string]bool
}

func (f *fakePlacementReader) item(uid string) (*placementItemState, error) { return f.items[uid], nil }
func (f *fakePlacementReader) system(uid string) (*placementSystemState, error) {
	return f.systems[uid], nil
}
func (f *fakePlacementReader) containerUID(purpose string) (*string, error) {
	if uid, ok := f.containers[purpose]; ok {
		return &uid, nil
	}
	return nil, nil
}
func (f *fakePlacementReader) outside(uid string) (bool, error) { return f.outsideSet[uid], nil }
func (f *fakePlacementReader) resolveRef(spec codebookRelSpec, uid string) (*models.CodebookRef, error) {
	if uid == "unknown" {
		return nil, nil
	}
	return &models.CodebookRef{UID: uid, Name: uid}, nil
}

func sp(s string) *string { return &s }

func mustParse(s string) *time.Time {
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		panic(err)
	}
	return &t
}

func newFakeReader() *fakePlacementReader {
	stock := models.ContainerStock
	return &fakePlacementReader{
		items: map[string]*placementItemState{
			"i-a": {UID: "i-a", EUN: sp("A1"), CatalogueName: sp("Pump"), Holders: []string{"s-a"}, HoldersInFacil: true},
			"i-b": {UID: "i-b", Name: "Valve #b", Holders: []string{"s-b"}, HoldersInFacil: true},
		},
		systems: map[string]*placementSystemState{
			"s-a":     {UID: "s-a", Name: "A", InFacility: true, ItemUIDs: []string{"i-a"}, SpareFor: []models.SystemRef{{UID: "s-b", Name: "B"}}},
			"s-b":     {UID: "s-b", Name: "B", InFacility: true, ItemUIDs: []string{"i-b"}},
			"s-e":     {UID: "s-e", Name: "E", InFacility: true, SystemLevel: sp("KEY_SYSTEMS")},
			"s-stock": {UID: "s-stock", Name: "Stock", InFacility: true, Container: &stock},
		},
		containers: map[string]string{models.ContainerStock: "s-stock"},
		outsideSet: map[string]bool{"s-b": true},
	}
}

func seqUIDs() func() string {
	n := 0
	return func() string { n++; return "new-" + string(rune('0'+n)) }
}

func plan(t *testing.T, r placementReader, item string, req *models.PlacementRequest) (*placementPlan, error) {
	t.Helper()
	return buildPlacementPlan(r, seqUIDs(), item, req)
}

func TestPlacementPlanReplaceToStockReleasesSpares(t *testing.T) {
	r := newFakeReader()
	b := "s-b"
	p, err := plan(t, r, "i-a", &models.PlacementRequest{
		Source:      &models.PlacementSource{SystemUID: "s-a", AfterMove: models.AfterMoveKeep},
		Destination: models.PlacementDestination{SystemUID: &b},
		Displaced:   &models.PlacementDisplaced{ExpectedItemUID: "i-b", To: models.DisplacedStock},
	})
	require.NoError(t, err)
	require.Len(t, p.moves, 2)
	assert.Equal(t, "s-b", p.moves[0].to.uid())
	assert.Equal(t, "new-1", p.moves[1].to.uid())
	require.Len(t, p.created, 1)
	assert.Equal(t, "Valve #b", p.created[0].name, "no catalogue name and no EUN: item name")
	assert.Equal(t, "SUBSYSTEMS_AND_PARTS", p.created[0].level)
	require.Len(t, p.releases, 1)
	assert.Equal(t, []string{"s-a", "s-b", "s-stock"}, p.lockSystems())
	assert.Equal(t, []string{"i-a", "i-b"}, p.lockItems)
	assert.True(t, p.outsideByUID["s-b"])

	out := renderPlacementPlan(p, nil)
	assert.True(t, out.DryRun)
	assert.Nil(t, out.CreatedSystems[0].System.UID)
	require.Len(t, out.OutsideResponsibility, 1)
	assert.Equal(t, "B", out.OutsideResponsibility[0].Name)

	entries, order := systemAuditEntries(p)
	assert.Equal(t, []string{"s-a", "s-b", "new-1"}, order)
	assert.Len(t, entries["s-a"], 2, "OUT + released spare link")
	assert.Len(t, entries["s-b"], 3, "IN new item, OUT displaced, released spare link")
}

func TestPlacementPlanErrors(t *testing.T) {
	b, e, stock, a := "s-b", "s-e", "s-stock", "s-a"
	src := func() *models.PlacementSource {
		return &models.PlacementSource{SystemUID: "s-a", AfterMove: models.AfterMoveKeep}
	}
	trash := models.ContainerTrash
	cases := map[string]struct {
		req  *models.PlacementRequest
		want func(t *testing.T, err error)
	}{
		"two destinations": {&models.PlacementRequest{Source: src(), Destination: models.PlacementDestination{SystemUID: &e, Container: &trash}}, isValidation},
		"same as source":   {&models.PlacementRequest{Source: src(), Destination: models.PlacementDestination{SystemUID: &a}}, isValidation},
		"occupied":         {&models.PlacementRequest{Source: src(), Destination: models.PlacementDestination{SystemUID: &b}}, isConflict(conflictDestinationOccupied)},
		"container":        {&models.PlacementRequest{Source: src(), Destination: models.PlacementDestination{SystemUID: &stock}}, isConflict(conflictContainer)},
		"not configured":   {&models.PlacementRequest{Source: src(), Destination: models.PlacementDestination{Container: &trash}}, isErr(ErrContainerNotConfigured)},
		"stale":            {&models.PlacementRequest{Source: &models.PlacementSource{SystemUID: "s-a", AfterMove: models.AfterMoveKeep, Token: models.PatchToken{Present: true, Value: mustParse("2026-01-01T00:00:00Z")}}, Destination: models.PlacementDestination{SystemUID: &e}}, isErr(ErrStaleSystem)},
		"moved":            {&models.PlacementRequest{Source: &models.PlacementSource{SystemUID: "s-e", AfterMove: models.AfterMoveKeep}, Destination: models.PlacementDestination{SystemUID: &e}}, isConflict(conflictItemMoved)},
		"unknown usage":    {&models.PlacementRequest{Source: src(), Destination: models.PlacementDestination{SystemUID: &e}, Item: &models.PlacementItemFields{ItemUsage: &models.Optional[models.UIDRef]{Value: &models.UIDRef{UID: "unknown"}}}}, isValidation},
		"bad level":        {&models.PlacementRequest{Source: src(), Destination: models.PlacementDestination{NewSystem: &models.PlacementNewSystem{ParentUID: "s-e", SystemLevel: sp("TECHNOLOGY_UNIT")}}}, isValidation},
		"missing parent":   {&models.PlacementRequest{Source: src(), Destination: models.PlacementDestination{NewSystem: &models.PlacementNewSystem{ParentUID: "nope"}}}, isErr(helpers.ERR_NOT_FOUND)},
		"valid swap": {&models.PlacementRequest{Source: src(), Destination: models.PlacementDestination{SystemUID: &b},
			Displaced: &models.PlacementDisplaced{ExpectedItemUID: "i-b", To: models.DisplacedSwap}, Item: nil}, nil},
	}
	for name, tc := range cases {
		_, err := plan(t, newFakeReader(), "i-a", tc.req)
		if tc.want == nil {
			assert.NoError(t, err, name)
			continue
		}
		t.Run(name, func(t *testing.T) { tc.want(t, err) })
	}
}

func TestPlacementPlanDeleteSourceRules(t *testing.T) {
	e, b := "s-e", "s-b"
	r := newFakeReader()
	p, err := plan(t, r, "i-a", &models.PlacementRequest{
		Source:      &models.PlacementSource{SystemUID: "s-a", AfterMove: models.AfterMoveDelete},
		Destination: models.PlacementDestination{SystemUID: &e},
	})
	require.NoError(t, err)
	require.Len(t, p.deletes, 1)
	assert.Equal(t, models.PlacementDeleteAfterMove, p.deletes[0].reason)

	r.systems["s-a"].HasLiveChildren = true
	_, err = plan(t, r, "i-a", &models.PlacementRequest{
		Source:      &models.PlacementSource{SystemUID: "s-a", AfterMove: models.AfterMoveDelete},
		Destination: models.PlacementDestination{SystemUID: &e},
	})
	isConflict(conflictHasChildren)(t, err)

	r = newFakeReader()
	_, err = plan(t, r, "i-a", &models.PlacementRequest{
		Source:      &models.PlacementSource{SystemUID: "s-a", AfterMove: models.AfterMoveDelete},
		Destination: models.PlacementDestination{SystemUID: &b},
		Displaced:   &models.PlacementDisplaced{ExpectedItemUID: "i-b", To: models.DisplacedSwap},
	})
	isValidation(t, err)
}

func TestPlacementPlanEmptiedContainerSubsystemIsDeleted(t *testing.T) {
	e := "s-e"
	r := newFakeReader()
	stock := models.ContainerStock
	r.systems["s-a"].ParentContainer = &stock
	req := &models.PlacementRequest{
		Source: &models.PlacementSource{SystemUID: "s-a", AfterMove: models.AfterMoveKeep}, Destination: models.PlacementDestination{SystemUID: &e},
	}
	p, err := plan(t, r, "i-a", req)
	require.NoError(t, err)
	assert.Empty(t, p.deletes, "a legacy container child (no containerHolder marker) is kept")

	r.systems["s-a"].ContainerHolder = true
	p, err = plan(t, r, "i-a", req)
	require.NoError(t, err)
	require.Len(t, p.deletes, 1)
	assert.Equal(t, models.PlacementDeleteContainerEmptied, p.deletes[0].reason)
}

func TestContainerSubsystemNameAndDefaultLevel(t *testing.T) {
	assert.Equal(t, "Pump · EUN A1", containerSubsystemName(&placementItemState{CatalogueName: sp("Pump"), EUN: sp("A1")}))
	assert.Equal(t, "Pump", containerSubsystemName(&placementItemState{CatalogueName: sp("Pump")}))
	lvl, err := firstAllowedChildLevel(sp("KEY_SYSTEMS"))
	require.NoError(t, err)
	assert.Equal(t, "KEY_SYSTEMS", lvl)
	lvl, err = firstAllowedChildLevel(nil)
	require.NoError(t, err)
	assert.Equal(t, "SUBSYSTEMS_AND_PARTS", lvl)
	_, err = firstAllowedChildLevel(sp("TRASH"))
	isValidation(t, err)
}

func TestParsePlacementPayload(t *testing.T) {
	req, err := parsePlacementPayload(rawBody(t, `{
		"source": {"systemUid": "s1", "lastUpdateTime": null, "afterMove": "DELETE"},
		"destination": {"newSystem": {"parentUid": "p1", "name": "N", "location": null}},
		"item": {"itemUsage": {"uid": "u1"}},
		"displaced": {"expectedItemUid": "i2", "to": "SYSTEM", "systemUid": "s3", "lastUpdateTime": "2026-01-01T10:00:00Z", "item": {"conditionStatus": null}}
	}`))
	require.NoError(t, err)
	assert.Equal(t, "s1", req.Source.SystemUID)
	assert.True(t, req.Source.Token.Present)
	assert.Nil(t, req.Source.Token.Value)
	assert.Equal(t, "DELETE", req.Source.AfterMove)
	assert.Equal(t, "p1", req.Destination.NewSystem.ParentUID)
	require.NotNil(t, req.Destination.NewSystem.Location)
	assert.Nil(t, req.Destination.NewSystem.Location.Value)
	assert.Equal(t, "u1", req.Item.ItemUsage.Value.UID)
	assert.Equal(t, "s3", *req.Displaced.SystemUID)
	assert.NotNil(t, req.Displaced.Token.Value)
	require.NotNil(t, req.Displaced.Item.ConditionStatus)

	req, err = parsePlacementPayload(rawBody(t, `{"destination": {"container": "STOCK"}}`))
	require.NoError(t, err)
	assert.Nil(t, req.Source)
	assert.Equal(t, "STOCK", *req.Destination.Container)

	for _, body := range []string{
		`{}`,
		`{"destination": {"systemUid": "s"}, "extra": 1}`,
		`{"destination": {"systemUid": "s", "bogus": 1}}`,
		`{"destination": {"container": "STOCK", "lastUpdateTime": null}}`,
		`{"destination": {"systemUid": 5}}`,
		`{"destination": {"systemUid": "s"}, "item": {"notes": "x"}}`,
	} {
		_, err := parsePlacementPayload(rawBody(t, body))
		assert.Error(t, err, body)
	}
}

func TestMapPlacementWriteError(t *testing.T) {
	var c *PlacementConflictError
	require.ErrorAs(t, mapPlacementWriteError(errors.New("x "+placementOccupiedMarker)), &c)
	assert.Equal(t, conflictDestinationOccupied, c.Code)
	require.ErrorAs(t, mapPlacementWriteError(errors.New(placementHasChildrenMarker)), &c)
	assert.Equal(t, conflictHasChildren, c.Code)
}

func isValidation(t *testing.T, err error) {
	t.Helper()
	var ve *ValidationError
	assert.ErrorAs(t, err, &ve)
}

func isErr(target error) func(t *testing.T, err error) {
	return func(t *testing.T, err error) { t.Helper(); assert.ErrorIs(t, err, target) }
}

func isConflict(code string) func(t *testing.T, err error) {
	return func(t *testing.T, err error) {
		t.Helper()
		var c *PlacementConflictError
		require.ErrorAs(t, err, &c)
		assert.Equal(t, code, c.Code)
	}
}

type placementServiceMock struct {
	ISystemsService
	err    error
	dryRun *bool
}

func (m *placementServiceMock) PlacePhysicalItem(itemUID, facilityCode, userUID string, req *models.PlacementRequest, dryRun bool) (models.PlacementPlan, error) {
	m.dryRun = &dryRun
	return models.PlacementPlan{DryRun: dryRun}, m.err
}

func TestPlacePhysicalItemHandler_ErrorMapping(t *testing.T) {
	body := `{"destination": {"container": "STOCK"}}`
	cases := []struct {
		name, query, body string
		err               error
		code              int
		in                string
	}{
		{"ok dry run", "?dryRun=true", body, nil, http.StatusOK, `"dryRun":true`},
		{"bad dryRun", "?dryRun=maybe", body, nil, http.StatusBadRequest, ""},
		{"bad body", "", `{"destination": 1}`, nil, http.StatusBadRequest, ""},
		{"conflict", "", body, &PlacementConflictError{Code: "ITEM_MOVED", Msg: "x"}, http.StatusConflict, `"code":"ITEM_MOVED"`},
		{"stale", "", body, ErrStaleSystem, http.StatusConflict, `"code":"STALE"`},
		{"not configured", "", body, ErrContainerNotConfigured, http.StatusUnprocessableEntity, `"code":"CONTAINER_NOT_CONFIGURED"`},
		{"not found", "", body, helpers.ERR_NOT_FOUND, http.StatusNotFound, ""},
		{"validation", "", body, &ValidationError{Msg: "bad"}, http.StatusBadRequest, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := echo.New()
			req := httptest.NewRequest(http.MethodPost, "/v1/physical-item/i1/placement"+tc.query, strings.NewReader(tc.body))
			req.Header.Set(echo.HeaderContentType, echo.MIMEApplicationJSON)
			rec := httptest.NewRecorder()
			c := e.NewContext(req, rec)
			c.SetParamNames("uid")
			c.SetParamValues("i1")
			c.Set("userUID", "u1")
			c.Set("facilityCode", "B")
			h := &SystemsHandlers{systemsService: &placementServiceMock{err: tc.err}}
			err := h.PlacePhysicalItem()(c)
			assert.Equal(t, tc.code, httpCode(t, err, rec))
			if tc.in != "" {
				assert.Contains(t, rec.Body.String(), tc.in)
			}
		})
	}
}

func TestPlacementShapeDisplacedNeedsExistingDestination(t *testing.T) {
	stock := models.ContainerStock
	for _, d := range []models.PlacementDestination{
		{Container: &stock},
		{NewSystem: &models.PlacementNewSystem{ParentUID: "p"}},
	} {
		err := validatePlacementShape(&models.PlacementRequest{
			Destination: d, Displaced: &models.PlacementDisplaced{ExpectedItemUID: "i", To: models.DisplacedStock},
		})
		isValidation(t, err)
	}
}

func TestPlacementWriteQueriesReturnRowCount(t *testing.T) {
	assert.Contains(t, placementAttachQuery("i", nil, "s", "MOVE", "op", "u", nil).Query, "count(*)")
	assert.Contains(t, placementDeleteQuery("s", "u", "op", false).Query, "count(*)")
}

func TestItemRef_CarriesNameAndSerialForReadableLabels(t *testing.T) {
	ref := itemRef(&placementItemState{UID: "i-x", Name: "Photo detector", SerialNumber: sp("SN-48")})
	if assert.NotNil(t, ref.Name) {
		assert.Equal(t, "Photo detector", *ref.Name)
	}
	if assert.NotNil(t, ref.SerialNumber) {
		assert.Equal(t, "SN-48", *ref.SerialNumber)
	}

	empty := itemRef(&placementItemState{UID: "i-y"})
	assert.Nil(t, empty.Name, "blank item name is omitted, never sent as empty")
	assert.Nil(t, empty.SerialNumber)
}

func TestPlacementEntry_CarriesNameAndSerial(t *testing.T) {
	item := &placementItemState{UID: "i-x", Name: "Photo detector", SerialNumber: sp("SN-48")}
	entry := placementEntry(plannedMove{item: item, operation: "MOVE"}, "IN", nil)
	value, ok := entry.NewValue.(*models.PlacementChangeValue)
	if assert.True(t, ok) {
		assert.Equal(t, "Photo detector", *value.Name)
		assert.Equal(t, "SN-48", *value.SerialNumber)
	}
}
