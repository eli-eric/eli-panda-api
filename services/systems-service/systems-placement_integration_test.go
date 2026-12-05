//go:build neo4jintegration

// Integration tests for POST /v1/physical-item/{uid}/placement on placementFixture (see
// systems-physical-items_integration_test.go) — every scenario of the agreed UX flow.
package systemsService

import (
	"encoding/json"
	"errors"
	"sync"
	"testing"
	"time"

	"panda/apigateway/helpers"
	"panda/apigateway/services/systems-service/models"

	"github.com/neo4j/neo4j-go-driver/v4/neo4j"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var (
	emptyToken = mustTime("2026-02-02T10:00:00Z")
	spareToken = mustTime("2026-02-01T10:00:00Z")
)

func mustTime(s string) *time.Time {
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		panic(err)
	}
	return &t
}

func token(t *time.Time) models.PatchToken { return models.PatchToken{Present: true, Value: t} }

// legacy is the token of a system that has never been written (lastUpdateTime null).
var legacy = models.PatchToken{Present: true}

func sourceOf(uid string, tok models.PatchToken) *models.PlacementSource {
	return &models.PlacementSource{SystemUID: uid, Token: tok, AfterMove: models.AfterMoveKeep}
}

func toSystem(uid string, tok models.PatchToken) models.PlacementDestination {
	return models.PlacementDestination{SystemUID: &uid, Token: tok}
}

func toContainer(purpose string) models.PlacementDestination {
	return models.PlacementDestination{Container: &purpose}
}

func conflictCode(err error) string {
	if errors.Is(err, ErrStaleSystem) {
		return "STALE"
	}
	var c *PlacementConflictError
	if errors.As(err, &c) {
		return c.Code
	}
	return ""
}

func query(t *testing.T, driver neo4j.Driver, cypher string, params map[string]interface{}) []map[string]interface{} {
	t.Helper()
	session := driver.NewSession(neo4j.SessionConfig{})
	defer session.Close()
	res, err := session.Run(cypher, params)
	require.NoError(t, err)
	recs, err := res.Collect()
	require.NoError(t, err)
	out := make([]map[string]interface{}, 0, len(recs))
	for _, r := range recs {
		row := map[string]interface{}{}
		for i, k := range r.Keys {
			row[k] = r.Values[i]
		}
		out = append(out, row)
	}
	return out
}

func holderOf(t *testing.T, driver neo4j.Driver, itemUID string) []interface{} {
	rows := query(t, driver, `MATCH (s:System)-[:CONTAINS_ITEM]->(:Item{uid: $uid}) RETURN collect(s.uid) AS h`, map[string]interface{}{"uid": itemUID})
	return rows[0]["h"].([]interface{})
}

type auditRow struct {
	Action  string
	Outside interface{}
	OpID    interface{}
	Changes []helpers.ChangeEntry
}

// auditsOf returns the system's WAS_UPDATED_BY edges of one operation (action order: INSERT, UPDATE, DELETE).
func auditsOf(t *testing.T, driver neo4j.Driver, systemUID, operationID string) []auditRow {
	rows := query(t, driver, `MATCH (:System{uid: $uid})-[r:WAS_UPDATED_BY]->() WHERE r.operationId = $op
		RETURN r.action AS action, r.changes AS changes, r.outsideResponsibility AS outside, r.operationId AS op
		ORDER BY CASE r.action WHEN 'INSERT' THEN 0 WHEN 'UPDATE' THEN 1 ELSE 2 END`,
		map[string]interface{}{"uid": systemUID, "op": operationID})
	out := []auditRow{}
	for _, r := range rows {
		a := auditRow{Action: r["action"].(string), Outside: r["outside"], OpID: r["op"]}
		if c, ok := r["changes"].(string); ok {
			require.NoError(t, json.Unmarshal([]byte(c), &a.Changes))
		}
		out = append(out, a)
	}
	return out
}

func placementValue(t *testing.T, v interface{}) models.PlacementChangeValue {
	t.Helper()
	b, err := json.Marshal(v)
	require.NoError(t, err)
	var pv models.PlacementChangeValue
	require.NoError(t, json.Unmarshal(b, &pv))
	return pv
}

func findChange(changes []helpers.ChangeEntry, field string) []helpers.ChangeEntry {
	out := []helpers.ChangeEntry{}
	for _, c := range changes {
		if c.Field == field {
			out = append(out, c)
		}
	}
	return out
}

func systemProps(t *testing.T, driver neo4j.Driver, uid string) map[string]interface{} {
	rows := query(t, driver, `MATCH (s:System{uid: $uid}) RETURN s {.*, parent: head([(p)-[:HAS_SUBSYSTEM]->(s) | p.uid]),
		responsible: head([(s)-[:HAS_RESPONSIBLE]->(x) | x.uid]), location: head([(s)-[:HAS_LOCATION]->(x) | x.uid]),
		zone: head([(s)-[:HAS_ZONE]->(x) | x.uid]), facility: head([(s)-[:BELONGS_TO_FACILITY]->(x) | x.code])} AS s`, map[string]interface{}{"uid": uid})
	require.Len(t, rows, 1)
	return rows[0]["s"].(map[string]interface{})
}

func opID(t *testing.T, plan models.PlacementPlan) string {
	require.NotNil(t, plan.OperationID)
	return *plan.OperationID
}

// --- Move item ---------------------------------------------------------------------------

func TestIntegration_PlacementMoveToExistingEmptySystem(t *testing.T) {
	svc, driver := placementService(t)
	before := systemProps(t, driver, "s-empty")

	plan, err := svc.PlacePhysicalItem("i-1", "B", "u-editor", &models.PlacementRequest{
		Source:      sourceOf("s-ks", legacy),
		Destination: toSystem("s-empty", token(emptyToken)),
	}, false)
	require.NoError(t, err)
	op := opID(t, plan)

	assert.Equal(t, []interface{}{"s-empty"}, holderOf(t, driver, "i-1"))
	require.Len(t, plan.Moves, 1)
	assert.Equal(t, "s-ks", *plan.Moves[0].From.UID)
	assert.Equal(t, "s-empty", *plan.Moves[0].To.UID)
	assert.Equal(t, models.PlacementOperationMove, plan.Moves[0].Operation)
	assert.Empty(t, plan.CreatedSystems)
	assert.Empty(t, plan.DeletedSystems)

	// the destination is never modified (name, level, responsible), only its token is bumped
	after := systemProps(t, driver, "s-empty")
	for _, k := range []string{"name", "systemLevel", "responsible", "location", "zone", "parent"} {
		assert.Equal(t, before[k], after[k], k)
	}
	assert.NotEqual(t, before["lastUpdateTime"], after["lastUpdateTime"])
	assert.NotNil(t, systemProps(t, driver, "s-ks")["lastUpdateTime"], "source token bumped")

	// system-level history with item + counterpart, shared operationId
	src := auditsOf(t, driver, "s-ks", op)
	require.Len(t, src, 1)
	assert.Equal(t, "UPDATE", src[0].Action)
	assert.Equal(t, true, src[0].Outside, "editor is not responsible")
	out := findChange(src[0].Changes, "physicalItem")
	require.Len(t, out, 1)
	assert.Equal(t, "physicalItem", out[0].Type)
	assert.Nil(t, out[0].NewValue)
	ov := placementValue(t, out[0].OldValue)
	assert.Equal(t, "i-1", ov.UID)
	assert.Equal(t, "EUN1", *ov.EUN)
	assert.Equal(t, "Pump X", *ov.CatalogueName)
	assert.Equal(t, "OUT", ov.Direction)
	assert.Equal(t, models.PlacementCounterpart{UID: "s-empty", Name: "Empty slot"}, *ov.Counterpart)

	dst := auditsOf(t, driver, "s-empty", op)
	require.Len(t, dst, 1)
	in := findChange(dst[0].Changes, "physicalItem")
	require.Len(t, in, 1)
	assert.Nil(t, in[0].OldValue)
	iv := placementValue(t, in[0].NewValue)
	assert.Equal(t, "IN", iv.Direction)
	assert.Equal(t, "s-ks", iv.Counterpart.UID)
	assert.Equal(t, "Key", iv.Counterpart.Name)

	// item move history keeps today's inverted semantics + operation/operationId
	moves := query(t, driver, `MATCH (:Item{uid: 'i-1'})-[r:WAS_MOVED_TO|WAS_MOVED_FROM]->(s)
		RETURN type(r) AS type, s.uid AS sys, r.movedFromUid AS movedFrom, r.movedToUid AS movedTo, r.operation AS op, r.operationId AS opId, r.action AS action`, nil)
	require.Len(t, moves, 2)
	for _, m := range moves {
		assert.Equal(t, op, m["opId"])
		assert.Equal(t, "MOVE", m["op"])
		assert.Equal(t, "ITEM_MOVE", m["action"])
		if m["type"] == "WAS_MOVED_TO" {
			assert.Equal(t, "s-ks", m["sys"], "WAS_MOVED_TO points at the OLD holder")
			assert.Equal(t, "s-empty", m["movedFrom"])
		} else {
			assert.Equal(t, "s-empty", m["sys"], "WAS_MOVED_FROM points at the NEW holder")
			assert.Equal(t, "s-ks", m["movedTo"])
		}
	}

	// the history endpoint exposes the entry with operationId and drops the legacy duplicate
	history, err := svc.GetSystemHistory("s-empty")
	require.NoError(t, err)
	require.Len(t, history, 1)
	assert.Equal(t, "GENERAL", history[0].HistoryType)
	assert.Equal(t, "UPDATE", history[0].Action)
	require.NotNil(t, history[0].OperationID)
	assert.Equal(t, op, *history[0].OperationID)
	assert.Contains(t, *history[0].Changes, `"field":"physicalItem"`)
}

func TestIntegration_PlacementMoveToNewSystemInheritsFromParent(t *testing.T) {
	svc, driver := placementService(t)

	plan, err := svc.PlacePhysicalItem("i-1", "B", "u-owner", &models.PlacementRequest{
		Source:      sourceOf("s-ks", legacy),
		Destination: models.PlacementDestination{NewSystem: &models.PlacementNewSystem{ParentUID: "s-tu"}},
	}, false)
	require.NoError(t, err)
	op := opID(t, plan)
	require.Len(t, plan.CreatedSystems, 1)
	created := plan.CreatedSystems[0]
	require.NotNil(t, created.System.UID)
	newUID := *created.System.UID
	assert.Equal(t, "Pump X", created.System.Name, "name from the catalogue item")
	assert.Equal(t, "TECHNOLOGY_UNIT", created.SystemLevel, "first allowed level under a TECHNOLOGY_UNIT")
	assert.Equal(t, "s-tu", *created.Parent.UID)
	assert.Equal(t, "l-1", created.Location.UID)
	assert.Equal(t, "z-1", created.Zone.UID)
	assert.Equal(t, "e-owner", created.Responsible.UID)

	assert.Equal(t, []interface{}{newUID}, holderOf(t, driver, "i-1"))
	props := systemProps(t, driver, newUID)
	assert.Equal(t, "s-tu", props["parent"])
	assert.Equal(t, "l-1", props["location"])
	assert.Equal(t, "z-1", props["zone"])
	assert.Equal(t, "e-owner", props["responsible"])
	assert.Equal(t, "B", props["facility"])
	assert.Equal(t, false, props["deleted"])
	assert.NotNil(t, props["lastUpdateTime"])

	audits := auditsOf(t, driver, newUID, op)
	require.Len(t, audits, 2)
	assert.Equal(t, "INSERT", audits[0].Action)
	assert.Nil(t, audits[0].Outside, "owner is responsible via root")
	assert.NotEmpty(t, findChange(audits[0].Changes, "name"))
	assert.NotEmpty(t, findChange(audits[0].Changes, "location"))
	assert.Equal(t, "UPDATE", audits[1].Action)
	assert.Len(t, findChange(audits[1].Changes, "physicalItem"), 1)
}

func TestIntegration_PlacementNewSystemExplicitFieldsAndLevelRules(t *testing.T) {
	svc, _ := placementService(t)
	name, level := "Pump slot", "KEY_SYSTEMS"
	plan, err := svc.PlacePhysicalItem("i-1", "B", "u-owner", &models.PlacementRequest{
		Source: sourceOf("s-ks", legacy),
		Destination: models.PlacementDestination{NewSystem: &models.PlacementNewSystem{
			ParentUID: "s-tu", Name: &name, SystemLevel: &level, Location: &models.Optional[models.UIDRef]{},
		}},
	}, true)
	require.NoError(t, err)
	assert.Equal(t, "Pump slot", plan.CreatedSystems[0].System.Name)
	assert.Equal(t, "KEY_SYSTEMS", plan.CreatedSystems[0].SystemLevel)
	assert.Nil(t, plan.CreatedSystems[0].Location, "explicit null location = no inheritance")
	assert.Nil(t, plan.CreatedSystems[0].System.UID, "dry run: no uid")
	assert.True(t, plan.CreatedSystems[0].System.IsNew)

	bad := "SYSTEM_DOMAIN"
	_, err = svc.PlacePhysicalItem("i-1", "B", "u-owner", &models.PlacementRequest{
		Source:      sourceOf("s-ks", legacy),
		Destination: models.PlacementDestination{NewSystem: &models.PlacementNewSystem{ParentUID: "s-tu", SystemLevel: &bad}},
	}, false)
	var ve *ValidationError
	assert.ErrorAs(t, err, &ve)
}

func TestIntegration_PlacementMoveToStockCreatesContainerSubsystem(t *testing.T) {
	svc, driver := placementService(t)
	plan, err := svc.PlacePhysicalItem("i-1", "B", "u-editor", &models.PlacementRequest{
		Source:      sourceOf("s-ks", legacy),
		Destination: toContainer(models.ContainerStock),
		Item:        &models.PlacementItemFields{ItemUsage: refUID("iu-2")},
	}, false)
	require.NoError(t, err)
	require.Len(t, plan.CreatedSystems, 1)
	created := plan.CreatedSystems[0]
	assert.Equal(t, "Pump X · EUN EUN1", created.System.Name)
	assert.Equal(t, "SUBSYSTEMS_AND_PARTS", created.SystemLevel)
	assert.Equal(t, "s-stock", *created.Parent.UID)
	assert.Equal(t, "STOCK", *created.Parent.Container)
	assert.Equal(t, "STOCK", *created.System.Container, "a container subsystem reports its container")
	assert.Equal(t, "STOCK", *plan.Moves[0].To.Container)

	newUID := *created.System.UID
	assert.Equal(t, []interface{}{newUID}, holderOf(t, driver, "i-1"))
	assert.Equal(t, "s-stock", systemProps(t, driver, newUID)["parent"])
	assert.Empty(t, holderOf(t, driver, "i-1")[1:], "the container never holds the item directly")

	require.Len(t, plan.ItemChanges, 1)
	assert.Equal(t, "itemUsage", plan.ItemChanges[0].Changes[0].Field)
	usage := query(t, driver, `MATCH (:Item{uid: 'i-1'})-[:HAS_ITEM_USAGE]->(u) RETURN collect(u.uid) AS u`, nil)
	assert.Equal(t, []interface{}{"iu-2"}, usage[0]["u"])

	// the item field change is audited on its new holder, the OUT entry names the container subsystem
	op := opID(t, plan)
	upd := auditsOf(t, driver, newUID, op)
	require.Len(t, upd, 2)
	itemUsage := findChange(upd[1].Changes, "itemUsage")
	require.Len(t, itemUsage, 1)
	require.NotNil(t, itemUsage[0].Entity)
	assert.Equal(t, "item", itemUsage[0].Entity.Type)
	assert.Equal(t, "i-1", itemUsage[0].Entity.UID)
	src := auditsOf(t, driver, "s-ks", op)
	ov := placementValue(t, findChange(src[0].Changes, "physicalItem")[0].OldValue)
	assert.Equal(t, newUID, ov.Counterpart.UID)
	assert.Equal(t, "STOCK", *ov.Counterpart.Container)
}

func TestIntegration_PlacementMoveToTrashWithCondition(t *testing.T) {
	svc, driver := placementService(t)
	plan, err := svc.PlacePhysicalItem("i-6", "B", "u-editor", &models.PlacementRequest{
		Source:      sourceOf("s-busy", legacy),
		Destination: toContainer(models.ContainerTrash),
		Item:        &models.PlacementItemFields{ConditionStatus: refUID("ic-2")},
	}, false)
	require.NoError(t, err)
	assert.Equal(t, "Pump X · EUN EUN6", plan.CreatedSystems[0].System.Name)
	assert.Equal(t, "TRASH", plan.CreatedSystems[0].SystemLevel, "a Trash per-item subsystem is TRASH level")
	assert.Equal(t, true, systemProps(t, driver, *plan.CreatedSystems[0].System.UID)["containerHolder"], "marked as placement-created")
	assert.Equal(t, "s-trash", systemProps(t, driver, *plan.CreatedSystems[0].System.UID)["parent"])
	cond := query(t, driver, `MATCH (i:Item{uid: 'i-6'})-[:HAS_CONDITION_STATUS]->(c) RETURN c.uid AS c, i.deleted AS deleted`, nil)
	assert.Equal(t, "ic-2", cond[0]["c"])
	assert.Nil(t, cond[0]["deleted"], "trash is reversible, the item is not deleted")
	assert.Empty(t, plan.DeletedSystems, "a regular emptied source is kept by default")
}

func TestIntegration_PlacementOutOfContainerAutoDeletesItsSubsystem(t *testing.T) {
	svc, driver := placementService(t)
	plan, err := svc.PlacePhysicalItem("i-4", "B", "u-editor", &models.PlacementRequest{
		Source:      sourceOf("s-stock-1", legacy),
		Destination: toSystem("s-ks2", legacy),
	}, false)
	require.NoError(t, err)
	require.Len(t, plan.DeletedSystems, 1)
	assert.Equal(t, "s-stock-1", *plan.DeletedSystems[0].System.UID)
	assert.Equal(t, models.PlacementDeleteContainerEmptied, plan.DeletedSystems[0].Reason)
	assert.Equal(t, true, systemProps(t, driver, "s-stock-1")["deleted"])
	audits := auditsOf(t, driver, "s-stock-1", opID(t, plan))
	require.Len(t, audits, 2)
	assert.Equal(t, "UPDATE", audits[0].Action)
	assert.Equal(t, "DELETE", audits[1].Action)
}

func TestIntegration_PlacementAlreadyInContainerIsRejected(t *testing.T) {
	svc, _ := placementService(t)
	_, err := svc.PlacePhysicalItem("i-4", "B", "u-editor", &models.PlacementRequest{
		Source: sourceOf("s-stock-1", legacy), Destination: toContainer(models.ContainerStock),
	}, false)
	var ve *ValidationError
	assert.ErrorAs(t, err, &ve)
}

// --- Replace item -------------------------------------------------------------------------

func TestIntegration_PlacementReplaceWithSpareReleasesSpareLinks(t *testing.T) {
	svc, driver := placementService(t)
	plan, err := svc.PlacePhysicalItem("i-2", "B", "u-editor", &models.PlacementRequest{
		Source:      sourceOf("s-spare", token(spareToken)),
		Destination: toSystem("s-ks", legacy),
		Item:        &models.PlacementItemFields{ItemUsage: refUID("iu-1")},
		Displaced: &models.PlacementDisplaced{
			ExpectedItemUID: "i-1", To: models.DisplacedStock,
			Item: &models.PlacementItemFields{ItemUsage: refUID("iu-2")},
		},
	}, false)
	require.NoError(t, err)
	op := opID(t, plan)

	assert.Equal(t, []interface{}{"s-ks"}, holderOf(t, driver, "i-2"))
	require.Len(t, plan.CreatedSystems, 1)
	assert.Equal(t, []interface{}{*plan.CreatedSystems[0].System.UID}, holderOf(t, driver, "i-1"))
	require.Len(t, plan.Moves, 2)
	assert.Equal(t, models.PlacementOperationDisplaced, plan.Moves[1].Operation)
	assert.Len(t, plan.ItemChanges, 2)

	// spare links of the spare system released (both covered systems), audited on both sides
	require.Len(t, plan.ReleasedSpareLinks, 2)
	left := query(t, driver, `MATCH (:System{uid: 's-spare'})-[r:IS_SPARE_FOR]->() RETURN count(r) AS c`, nil)
	assert.Equal(t, int64(0), left[0]["c"])
	spare := auditsOf(t, driver, "s-spare", op)
	require.Len(t, spare, 1)
	assert.Len(t, findChange(spare[0].Changes, "IS_SPARE_FOR"), 2)
	assert.Len(t, findChange(spare[0].Changes, "physicalItem"), 1)
	covered := auditsOf(t, driver, "s-ks2", op)
	require.Len(t, covered, 1)
	rel := findChange(covered[0].Changes, "IS_SPARE_FOR")
	require.Len(t, rel, 1)
	assert.Equal(t, "relationship", rel[0].Type)
	// scoped recalculation: s-ks2 (minimal 1) lost its only spare
	assert.Equal(t, 0.0, systemProps(t, driver, "s-ks2")["sp_coverage"])

	// the destination got OUT of the displaced item + IN of the new item in one audit
	dst := auditsOf(t, driver, "s-ks", op)
	require.Len(t, dst, 1)
	assert.Len(t, findChange(dst[0].Changes, "physicalItem"), 2)
	assert.Len(t, findChange(dst[0].Changes, "itemUsage"), 1)
}

func TestIntegration_PlacementSwap(t *testing.T) {
	svc, driver := placementService(t)
	plan, err := svc.PlacePhysicalItem("i-6", "B", "u-editor", &models.PlacementRequest{
		Source:      sourceOf("s-busy", legacy),
		Destination: toSystem("s-ks", legacy),
		Displaced:   &models.PlacementDisplaced{ExpectedItemUID: "i-1", To: models.DisplacedSwap},
	}, false)
	require.NoError(t, err)
	assert.Equal(t, []interface{}{"s-ks"}, holderOf(t, driver, "i-6"))
	assert.Equal(t, []interface{}{"s-busy"}, holderOf(t, driver, "i-1"))
	assert.Empty(t, plan.CreatedSystems)
	assert.Empty(t, plan.DeletedSystems)
	src := auditsOf(t, driver, "s-busy", opID(t, plan))
	require.Len(t, src, 1)
	assert.Len(t, findChange(src[0].Changes, "physicalItem"), 2, "OUT i-6 + IN i-1")
}

func TestIntegration_PlacementDisplacedToOtherSystem(t *testing.T) {
	svc, driver := placementService(t)
	ks2 := "s-ks2"
	_, err := svc.PlacePhysicalItem("i-6", "B", "u-editor", &models.PlacementRequest{
		Source:      sourceOf("s-busy", legacy),
		Destination: toSystem("s-ks", legacy),
		Displaced:   &models.PlacementDisplaced{ExpectedItemUID: "i-1", To: models.DisplacedSystem, SystemUID: &ks2, Token: legacy},
	}, false)
	require.NoError(t, err)
	assert.Equal(t, []interface{}{"s-ks2"}, holderOf(t, driver, "i-1"))

	// the other system must be empty
	h3 := "s-holder3"
	_, err = svc.PlacePhysicalItem("i-1", "B", "u-editor", &models.PlacementRequest{
		Source:      sourceOf("s-ks2", models.PatchToken{}),
		Destination: toSystem("s-ks", models.PatchToken{}),
		Displaced:   &models.PlacementDisplaced{ExpectedItemUID: "i-6", To: models.DisplacedSystem, SystemUID: &h3},
	}, false)
	assert.Equal(t, "DESTINATION_OCCUPIED", conflictCode(err))
}

// --- Add item -----------------------------------------------------------------------------

func TestIntegration_PlacementAddFromStockIntoEmptySystem(t *testing.T) {
	svc, driver := placementService(t)
	plan, err := svc.PlacePhysicalItem("i-4", "B", "u-editor", &models.PlacementRequest{
		Source:      sourceOf("s-stock-1", legacy),
		Destination: toSystem("s-empty", token(emptyToken)),
		Item:        &models.PlacementItemFields{ItemUsage: refUID("iu-1")},
	}, false)
	require.NoError(t, err)
	assert.Equal(t, []interface{}{"s-empty"}, holderOf(t, driver, "i-4"))
	assert.Len(t, plan.DeletedSystems, 1)
}

func TestIntegration_PlacementLegacyUnplacedItem(t *testing.T) {
	svc, driver := placementService(t)
	seed(t, driver, `MATCH (o:Order{uid: 'o-2'}) CREATE (o)-[:HAS_ORDER_LINE{isDelivered: true}]->(:Item{uid: 'i-7', eun: 'EUN7'})`)
	_, err := svc.PlacePhysicalItem("i-7", "B", "u-editor", &models.PlacementRequest{
		Source: sourceOf("s-ks", legacy), Destination: toSystem("s-empty", models.PatchToken{}),
	}, false)
	assert.Equal(t, "ITEM_MOVED", conflictCode(err), "the item has no holder")

	plan, err := svc.PlacePhysicalItem("i-7", "B", "u-editor", &models.PlacementRequest{
		Destination: toSystem("s-empty", models.PatchToken{}),
	}, false)
	require.NoError(t, err)
	assert.Nil(t, plan.Moves[0].From)
	assert.Equal(t, []interface{}{"s-empty"}, holderOf(t, driver, "i-7"))
}

// --- Source afterwards --------------------------------------------------------------------

func TestIntegration_PlacementDeleteSource(t *testing.T) {
	svc, driver := placementService(t)
	src := sourceOf("s-holder3", legacy)
	src.AfterMove = models.AfterMoveDelete
	plan, err := svc.PlacePhysicalItem("i-3", "B", "u-editor", &models.PlacementRequest{
		Source: src, Destination: toSystem("s-ks2", legacy),
	}, false)
	require.NoError(t, err)
	require.Len(t, plan.DeletedSystems, 1)
	assert.Equal(t, models.PlacementDeleteAfterMove, plan.DeletedSystems[0].Reason)
	assert.Equal(t, true, systemProps(t, driver, "s-holder3")["deleted"])
	audits := auditsOf(t, driver, "s-holder3", opID(t, plan))
	require.Len(t, audits, 2)
	assert.Equal(t, "DELETE", audits[1].Action)
}

func TestIntegration_PlacementDeleteSourceWithChildrenConflicts(t *testing.T) {
	svc, driver := placementService(t)
	src := sourceOf("s-busy", legacy)
	src.AfterMove = models.AfterMoveDelete
	_, err := svc.PlacePhysicalItem("i-6", "B", "u-editor", &models.PlacementRequest{
		Source: src, Destination: toSystem("s-ks2", legacy),
	}, false)
	assert.Equal(t, "HAS_CHILDREN", conflictCode(err))
	assert.Equal(t, []interface{}{"s-busy"}, holderOf(t, driver, "i-6"), "nothing written")

	// DELETE together with SWAP back into the source is contradictory
	_, err = svc.PlacePhysicalItem("i-6", "B", "u-editor", &models.PlacementRequest{
		Source: &models.PlacementSource{SystemUID: "s-busy", AfterMove: models.AfterMoveDelete}, Destination: toSystem("s-ks", legacy),
		Displaced: &models.PlacementDisplaced{ExpectedItemUID: "i-1", To: models.DisplacedSwap},
	}, false)
	var ve *ValidationError
	assert.ErrorAs(t, err, &ve)
}

// --- Conflicts, validation, facility, containers ------------------------------------------

func TestIntegration_PlacementConflicts(t *testing.T) {
	svc, driver := placementService(t)
	req := func(mut func(r *models.PlacementRequest)) *models.PlacementRequest {
		r := &models.PlacementRequest{Source: sourceOf("s-spare", token(spareToken)), Destination: toSystem("s-empty", token(emptyToken))}
		mut(r)
		return r
	}
	cases := map[string]struct {
		item string
		req  *models.PlacementRequest
		code string
	}{
		"stale source": {"i-2", req(func(r *models.PlacementRequest) { r.Source.Token = legacy }), "STALE"},
		"stale dest":   {"i-2", req(func(r *models.PlacementRequest) { r.Destination.Token = legacy }), "STALE"},
		"item moved":   {"i-2", req(func(r *models.PlacementRequest) { r.Source.SystemUID = "s-ks" }), "ITEM_MOVED"},
		"no source":    {"i-2", req(func(r *models.PlacementRequest) { r.Source = nil }), "ITEM_MOVED"},
		"occupied":     {"i-2", req(func(r *models.PlacementRequest) { r.Destination = toSystem("s-ks", legacy) }), "DESTINATION_OCCUPIED"},
		"wrong occupant": {"i-2", req(func(r *models.PlacementRequest) {
			r.Destination = toSystem("s-ks", legacy)
			r.Displaced = &models.PlacementDisplaced{ExpectedItemUID: "i-6", To: models.DisplacedStock}
		}), "DESTINATION_OCCUPIED"},
		"displaced gone": {"i-2", req(func(r *models.PlacementRequest) {
			r.Displaced = &models.PlacementDisplaced{ExpectedItemUID: "i-1", To: models.DisplacedStock}
		}), "ITEM_MOVED"},
		"container dest": {"i-2", req(func(r *models.PlacementRequest) { r.Destination = toSystem("s-stock", models.PatchToken{}) }), "CONTAINER"},
		"container parent": {"i-2", req(func(r *models.PlacementRequest) {
			r.Destination = models.PlacementDestination{NewSystem: &models.PlacementNewSystem{ParentUID: "s-trash"}}
		}), "CONTAINER"},
	}
	for name, tc := range cases {
		for _, dry := range []bool{true, false} {
			_, err := svc.PlacePhysicalItem(tc.item, "B", "u-editor", tc.req, dry)
			assert.Equal(t, tc.code, conflictCode(err), "%s (dryRun=%v): %v", name, dry, err)
		}
	}
	assert.Equal(t, []interface{}{"s-spare"}, holderOf(t, driver, "i-2"))
}

func TestIntegration_PlacementNotFoundValidationAndUnconfiguredContainer(t *testing.T) {
	svc, driver := placementService(t)
	var ve *ValidationError

	_, err := svc.PlacePhysicalItem("i-9", "B", "u-editor", &models.PlacementRequest{
		Source: sourceOf("s-foreign", models.PatchToken{}), Destination: toSystem("s-empty", models.PatchToken{}),
	}, false)
	assert.ErrorIs(t, err, helpers.ERR_NOT_FOUND, "item of another facility")
	_, err = svc.PlacePhysicalItem("i-2", "B", "u-editor", &models.PlacementRequest{
		Source: sourceOf("s-spare", models.PatchToken{}), Destination: toSystem("s-foreign", models.PatchToken{}),
	}, false)
	assert.ErrorIs(t, err, helpers.ERR_NOT_FOUND, "destination of another facility")
	_, err = svc.PlacePhysicalItem("nope", "B", "u-editor", &models.PlacementRequest{Destination: toSystem("s-empty", models.PatchToken{})}, false)
	assert.ErrorIs(t, err, helpers.ERR_NOT_FOUND)
	_, err = svc.PlacePhysicalItem("i-2", "B", "u-editor", &models.PlacementRequest{
		Source: sourceOf("s-spare", models.PatchToken{}), Destination: toSystem("s-spare", models.PatchToken{}),
	}, false)
	assert.ErrorAs(t, err, &ve, "destination equals source")
	_, err = svc.PlacePhysicalItem("i-2", "B", "u-editor", &models.PlacementRequest{
		Source: sourceOf("s-spare", models.PatchToken{}), Destination: toSystem("s-empty", models.PatchToken{}),
		Item: &models.PlacementItemFields{ItemUsage: refUID("nope")},
	}, false)
	assert.ErrorAs(t, err, &ve, "unknown item usage")

	seed(t, driver, `MATCH (:Facility{code: 'B'})-[d:HAS_DEFAULT_SYSTEM{purpose: 'TRASH'}]->() DELETE d`)
	_, err = svc.PlacePhysicalItem("i-2", "B", "u-editor", &models.PlacementRequest{
		Source: sourceOf("s-spare", models.PatchToken{}), Destination: toContainer(models.ContainerTrash),
	}, false)
	assert.ErrorIs(t, err, ErrContainerNotConfigured)
}

// --- dryRun parity ------------------------------------------------------------------------

func normalizePlan(p models.PlacementPlan) models.PlacementPlan {
	p.DryRun, p.OperationID = false, nil
	blank := func(r *models.PlacementSystemRef) {
		if r != nil && r.IsNew {
			r.UID = nil
		}
	}
	for i := range p.Moves {
		blank(p.Moves[i].From)
		blank(&p.Moves[i].To)
	}
	for i := range p.CreatedSystems {
		blank(&p.CreatedSystems[i].System)
	}
	return p
}

func TestIntegration_PlacementDryRunParity(t *testing.T) {
	svc, driver := placementService(t)
	req := &models.PlacementRequest{
		Source:      sourceOf("s-spare", token(spareToken)),
		Destination: toSystem("s-ks", legacy),
		Item:        &models.PlacementItemFields{ConditionStatus: refUID("ic-1")},
		Displaced:   &models.PlacementDisplaced{ExpectedItemUID: "i-1", To: models.DisplacedTrash, Item: &models.PlacementItemFields{ConditionStatus: refUID("ic-2")}},
	}
	auditCount := func() interface{} {
		return query(t, driver, `MATCH ()-[r:WAS_UPDATED_BY]->() RETURN count(r) AS c`, nil)[0]["c"]
	}
	before := auditCount()

	dry, err := svc.PlacePhysicalItem("i-2", "B", "u-editor", req, true)
	require.NoError(t, err)
	assert.True(t, dry.DryRun)
	assert.Nil(t, dry.OperationID)
	assert.Equal(t, before, auditCount(), "dry run writes nothing")
	assert.Equal(t, []interface{}{"s-spare"}, holderOf(t, driver, "i-2"))
	assert.Nil(t, systemProps(t, driver, "s-ks")["lastUpdateTime"])

	real, err := svc.PlacePhysicalItem("i-2", "B", "u-editor", req, false)
	require.NoError(t, err)
	assert.False(t, real.DryRun)
	assert.Equal(t, normalizePlan(dry), normalizePlan(real))

	// the plan names every touched system and the ones outside the caller's responsibility
	assert.NotEmpty(t, dry.TouchedSystems)
	assert.NotEmpty(t, dry.OutsideResponsibility)
	assert.Len(t, dry.ReleasedSpareLinks, 2)
	assert.Len(t, dry.ItemChanges, 2)
}

// --- concurrency --------------------------------------------------------------------------

func TestIntegration_PlacementConcurrentRaceForOneSlot(t *testing.T) {
	svc, driver := placementService(t)
	type attempt struct {
		item, source string
	}
	attempts := []attempt{{"i-2", "s-spare"}, {"i-6", "s-busy"}, {"i-1", "s-ks"}}
	errs := make([]error, len(attempts))
	var wg sync.WaitGroup
	for i, a := range attempts {
		wg.Add(1)
		go func(i int, a attempt) {
			defer wg.Done()
			_, errs[i] = svc.PlacePhysicalItem(a.item, "B", "u-editor", &models.PlacementRequest{
				Source: sourceOf(a.source, models.PatchToken{}), Destination: toSystem("s-ks2", models.PatchToken{}),
			}, false)
		}(i, a)
	}
	wg.Wait()
	ok := 0
	for _, err := range errs {
		if err == nil {
			ok++
			continue
		}
		assert.Equal(t, "DESTINATION_OCCUPIED", conflictCode(err), err.Error())
	}
	assert.Equal(t, 1, ok, "exactly one placement wins the slot")
	rows := query(t, driver, `MATCH (:System{uid: 's-ks2'})-[:CONTAINS_ITEM]->(i) RETURN count(i) AS c`, nil)
	assert.Equal(t, int64(1), rows[0]["c"])
}

// --- review fixes -------------------------------------------------------------------------

func TestIntegration_PlacementMisconfiguredContainerLevel(t *testing.T) {
	svc, driver := placementService(t)
	seed(t, driver, `MATCH (s:System{uid: 's-stock'}) SET s.systemLevel = 'TECHNOLOGY_UNIT'`)
	_, err := svc.PlacePhysicalItem("i-1", "B", "u-editor", &models.PlacementRequest{
		Source: sourceOf("s-ks", legacy), Destination: toContainer(models.ContainerStock),
	}, true)
	assert.ErrorIs(t, err, ErrContainerNotConfigured)
}

func TestIntegration_PlacementNewSystemUnderDeletedSourceHasChildren(t *testing.T) {
	svc, driver := placementService(t)
	src := sourceOf("s-holder3", legacy)
	src.AfterMove = models.AfterMoveDelete
	req := &models.PlacementRequest{
		Source:      src,
		Destination: models.PlacementDestination{NewSystem: &models.PlacementNewSystem{ParentUID: "s-holder3"}},
	}
	for _, dry := range []bool{true, false} {
		_, err := svc.PlacePhysicalItem("i-3", "B", "u-editor", req, dry)
		assert.Equal(t, "HAS_CHILDREN", conflictCode(err), "dryRun=%v", dry)
	}
	assert.Equal(t, []interface{}{"s-holder3"}, holderOf(t, driver, "i-3"))

	// an emptied container subsystem that receives the new system is not auto-deleted
	for _, dry := range []bool{true, false} {
		plan, err := svc.PlacePhysicalItem("i-4", "B", "u-editor", &models.PlacementRequest{
			Source:      sourceOf("s-stock-1", models.PatchToken{}),
			Destination: models.PlacementDestination{NewSystem: &models.PlacementNewSystem{ParentUID: "s-stock-1"}},
		}, dry)
		require.NoError(t, err, "dryRun=%v", dry)
		assert.Empty(t, plan.DeletedSystems, "dryRun=%v", dry)
	}
	assert.Equal(t, false, systemProps(t, driver, "s-stock-1")["deleted"])
}

func TestIntegration_PlacementContainerHoldingItemDirectly(t *testing.T) {
	svc, driver := placementService(t)
	seed(t, driver, `MATCH (c:System{uid: 's-trash'}) CREATE (c)-[:CONTAINS_ITEM]->(:Item{uid: 'i-8', eun: 'EUN8'})`)
	trash := "s-trash"
	for name, d := range map[string]*models.PlacementDisplaced{
		"swap":   {ExpectedItemUID: "i-1", To: models.DisplacedSwap},
		"system": {ExpectedItemUID: "i-1", To: models.DisplacedSystem, SystemUID: &trash},
	} {
		_, err := svc.PlacePhysicalItem("i-8", "B", "u-editor", &models.PlacementRequest{
			Source: sourceOf("s-trash", models.PatchToken{}), Destination: toSystem("s-ks", models.PatchToken{}), Displaced: d,
		}, false)
		assert.Equal(t, "CONTAINER", conflictCode(err), name)
	}
	assert.Equal(t, []interface{}{"s-ks"}, holderOf(t, driver, "i-1"))
}

func TestIntegration_PlacementLegacyContainerChildIsNotAutoDeleted(t *testing.T) {
	svc, driver := placementService(t)
	seed(t, driver, `MATCH (f:Facility{code: 'B'}), (c:System{uid: 's-stock'})
		CREATE (l:System{uid: 's-stock-legacy', name: 'Legacy shelf', deleted: false})-[:BELONGS_TO_FACILITY]->(f)
		CREATE (c)-[:HAS_SUBSYSTEM]->(l)
		CREATE (l)-[:CONTAINS_ITEM]->(:Item{uid: 'i-10', eun: 'EUN10'})`)
	plan, err := svc.PlacePhysicalItem("i-10", "B", "u-editor", &models.PlacementRequest{
		Source: sourceOf("s-stock-legacy", models.PatchToken{}), Destination: toSystem("s-ks2", models.PatchToken{}),
	}, false)
	require.NoError(t, err)
	assert.Empty(t, plan.DeletedSystems)
	assert.Equal(t, false, systemProps(t, driver, "s-stock-legacy")["deleted"])
}
