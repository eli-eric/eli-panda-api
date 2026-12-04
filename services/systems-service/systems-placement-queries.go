package systemsService

import (
	"fmt"

	"panda/apigateway/helpers"
	"panda/apigateway/services/systems-service/models"

	"github.com/neo4j/neo4j-go-driver/v4/neo4j"
)

// apoc.util.validate markers raised by the placement write (in-tx re-checks).
const (
	placementOccupiedMarker    = "PLACEMENT_DESTINATION_OCCUPIED"
	placementHasChildrenMarker = "PLACEMENT_HAS_CHILDREN"
)

// txSingle runs q in tx and maps its single row (nil when there is none).
func txSingle[T any](tx neo4j.Transaction, q helpers.DatabaseQuery) (*T, error) {
	res, err := tx.Run(q.Query, q.Parameters)
	if err != nil {
		return nil, err
	}
	if !res.Next() {
		return nil, res.Err()
	}
	raw, _ := res.Record().Get(q.ReturnAlias)
	if _, err := res.Consume(); err != nil {
		return nil, err
	}
	if raw == nil {
		return nil, nil
	}
	m, ok := raw.(map[string]interface{})
	if !ok {
		return nil, fmt.Errorf("unexpected %s result", q.ReturnAlias)
	}
	v, err := helpers.MapStruct[T](m)
	if err != nil {
		return nil, err
	}
	return &v, nil
}

// txRunExpectRows runs q (which returns count(*) AS q.ReturnAlias) and fails, rolling the
// transaction back, when the statement matched nothing.
func txRunExpectRows(tx neo4j.Transaction, q helpers.DatabaseQuery) error {
	res, err := tx.Run(q.Query, q.Parameters)
	if err != nil {
		return err
	}
	rec, err := res.Single()
	if err != nil {
		return err
	}
	n, _ := rec.Get(q.ReturnAlias)
	if count, ok := n.(int64); !ok || count == 0 {
		return placementConflict(conflictItemMoved, "placement state changed concurrently, reload and retry")
	}
	return nil
}

func txRun(tx neo4j.Transaction, q helpers.DatabaseQuery) error {
	res, err := tx.Run(q.Query, q.Parameters)
	if err != nil {
		return err
	}
	_, err = res.Consume()
	return err
}

// --- reads -------------------------------------------------------------------------------

func placementItemQuery(uid, facilityCode string) helpers.DatabaseQuery {
	return helpers.DatabaseQuery{
		Query: `MATCH (itm:Item{uid: $uid})
		WITH itm, [(h:System{deleted: false})-[:CONTAINS_ITEM]->(itm) | h] AS holders
		RETURN {
			uid: itm.uid,
			name: coalesce(itm.name, ""),
			eun: itm.eun,
			serialNumber: coalesce(itm.serialNumber, itm.serialNUmber),
			catalogueName: head([(itm)-[:IS_BASED_ON]->(ci:CatalogueItem) | ci.name]),
			deleted: coalesce(itm.deleted, false),
			holders: [h IN holders | h.uid],
			holdersInFacility: all(h IN holders WHERE exists((h)-[:BELONGS_TO_FACILITY]->(:Facility{code: $facilityCode}))),
			orderInFacility: exists((:Facility{code: $facilityCode})<-[:BELONGS_TO_FACILITY]-(:Order)-[:HAS_ORDER_LINE]->(itm)),
			itemUsage: head([(itm)-[:HAS_ITEM_USAGE]->(x) | {uid: x.uid, name: x.name, code: x.code}]),
			conditionStatus: head([(itm)-[:HAS_CONDITION_STATUS]->(x) | {uid: x.uid, name: x.name, code: x.code}])
		} AS item`,
		ReturnAlias: "item",
		Parameters:  map[string]interface{}{"uid": uid, "facilityCode": facilityCode},
	}
}

func placementSystemQuery(uid, facilityCode string) helpers.DatabaseQuery {
	return helpers.DatabaseQuery{
		Query: `MATCH (s:System{uid: $uid})
		RETURN {
			uid: s.uid,
			name: coalesce(s.name, ""),
			systemCode: s.systemCode,
			systemLevel: s.systemLevel,
			deleted: coalesce(s.deleted, false),
			inFacility: exists((s)-[:BELONGS_TO_FACILITY]->(:Facility{code: $facilityCode})),
			lastUpdateTime: s.lastUpdateTime,
			itemUids: [(s)-[:CONTAINS_ITEM]->(i:Item) | i.uid],
			container: ` + containerPurposeCypher("s") + `,
			parentContainer: head([(s)<-[:HAS_SUBSYSTEM]-(:System)<-[cd:HAS_DEFAULT_SYSTEM]-(:Facility) | cd.purpose]),
			hasLiveChildren: exists((s)-[:HAS_SUBSYSTEM]->(:System{deleted: false})),
			containerHolder: coalesce(s.containerHolder, false),
			spareFor: apoc.coll.sortMaps([(s)-[:IS_SPARE_FOR]->(c:System) | ` + systemRefCypher("c") + `], "^uid"),
			responsible: head([(s)-[:HAS_RESPONSIBLE]->(x) | {uid: x.uid, name: ` + employeeNameCypher("x") + `}]),
			location: head([(s)-[:HAS_LOCATION]->(x) | {uid: x.uid, name: x.name, code: x.code}]),
			zone: head([(s)-[:HAS_ZONE]->(x) | {uid: x.uid, name: x.name, code: x.code}])
		} AS system`,
		ReturnAlias: "system",
		Parameters:  map[string]interface{}{"uid": uid, "facilityCode": facilityCode},
	}
}

func containerUIDQuery(purpose, facilityCode string) helpers.DatabaseQuery {
	return helpers.DatabaseQuery{
		Query: `MATCH (:Facility{code: $facilityCode})-[:HAS_DEFAULT_SYSTEM{purpose: $purpose}]->(s:System)
			RETURN {uid: s.uid} AS container LIMIT 1`,
		ReturnAlias: "container",
		Parameters:  map[string]interface{}{"purpose": purpose, "facilityCode": facilityCode},
	}
}

// txPlacementReader reads the planning state inside one transaction.
type txPlacementReader struct {
	tx           neo4j.Transaction
	facilityCode string
	userUID      string
}

func (r *txPlacementReader) item(uid string) (*placementItemState, error) {
	return txSingle[placementItemState](r.tx, placementItemQuery(uid, r.facilityCode))
}

func (r *txPlacementReader) system(uid string) (*placementSystemState, error) {
	return txSingle[placementSystemState](r.tx, placementSystemQuery(uid, r.facilityCode))
}

func (r *txPlacementReader) containerUID(purpose string) (*string, error) {
	ref, err := txSingle[models.UIDRef](r.tx, containerUIDQuery(purpose, r.facilityCode))
	if err != nil || ref == nil {
		return nil, err
	}
	return &ref.UID, nil
}

func (r *txPlacementReader) outside(systemUID string) (bool, error) {
	res, err := txSingle[models.CanEditSystemResult](r.tx, CanEditSystemQuery(systemUID, r.userUID))
	if err != nil || res == nil {
		return false, err
	}
	return !res.Result, nil
}

func (r *txPlacementReader) resolveRef(spec codebookRelSpec, uid string) (*models.CodebookRef, error) {
	q := ResolveRefsQuery(spec, []string{uid}, r.facilityCode)
	return txSingle[models.CodebookRef](r.tx, q)
}

// --- writes ------------------------------------------------------------------------------

// placementLockQuery write-locks the items, then the systems, each in sorted uid order, so two
// placements touching the same nodes queue up instead of interleaving.
func placementLockQuery(itemUIDs, systemUIDs []string) helpers.DatabaseQuery {
	return helpers.DatabaseQuery{
		Query: `UNWIND $items AS iu
		MATCH (i:Item{uid: iu})
		SET i._patchLock = true
		REMOVE i._patchLock
		WITH count(*) AS lockedItems
		UNWIND $systems AS su
		MATCH (s:System{uid: su})
		SET s._patchLock = true
		REMOVE s._patchLock
		RETURN count(*) AS locked`,
		Parameters: map[string]interface{}{"items": itemUIDs, "systems": systemUIDs},
	}
}

func outsideCypher(param string) string {
	return `CASE WHEN $` + param + ` THEN true ELSE null END`
}

// placementCreateSystemQuery creates a planned system under its parent (inherited relations
// in relPlan), flags the parent as tree node and writes the INSERT audit.
func placementCreateSystemQuery(c *plannedSystem, facilityCode, userUID, operationID string, relPlan *patchPlan, insertChanges string) helpers.DatabaseQuery {
	params := map[string]interface{}{
		"userUID": userUID, "facilityCode": facilityCode, "parentUID": c.parent.UID, "newUID": c.uid,
		"name": c.name, "level": c.level, "outside": c.outside, "containerHolder": c.container != nil, "operationId": operationID, "changes": insertChanges,
	}
	query := `MATCH (u:User{uid: $userUID})
		MATCH (f:Facility{code: $facilityCode})
		MATCH (parent:System{uid: $parentUID, deleted: false})-[:BELONGS_TO_FACILITY]->(f)
		CREATE (s:System{uid: $newUID, deleted: false, name: $name, systemLevel: $level,
			containerHolder: CASE WHEN $containerHolder THEN true ELSE null END,
			lastUpdateTime: datetime(), lastUpdatedBy: u.lastName + " " + u.firstName})-[:BELONGS_TO_FACILITY]->(f)
		CREATE (parent)-[:HAS_SUBSYSTEM]->(s)
		` + helpers.MarkTreeNodeCypher("parent", "u", outsideCypher("outside")) + `
		WITH s, u
		` + applyPlanCypher(params, "s", "sys", relPlan, "s, u") + `WITH s, u
		CREATE (s)-[:WAS_UPDATED_BY{at: datetime(), action: "INSERT", changes: $changes,
			outsideResponsibility: ` + outsideCypher("outside") + `, operationId: $operationId}]->(u)
		RETURN {uid: s.uid} AS created`
	return helpers.DatabaseQuery{Query: query, ReturnAlias: "created", Parameters: params}
}

// placementDetachQuery removes every CONTAINS_ITEM of the moving items (live or not).
func placementDetachQuery(itemUIDs []string) helpers.DatabaseQuery {
	return helpers.DatabaseQuery{
		Query: `UNWIND $items AS iu
		MATCH (:System)-[r:CONTAINS_ITEM]->(:Item{uid: iu})
		DELETE r`,
		Parameters: map[string]interface{}{"items": itemUIDs},
	}
}

// placementAttachQuery puts the item into its target (re-checking occupancy in the tx), applies
// its field changes and writes the item move history (today's inverted WAS_MOVED_* semantics:
// WAS_MOVED_FROM points at the NEW holder, WAS_MOVED_TO at the OLD one).
func placementAttachQuery(itemUID string, fromUID *string, toUID, operation, operationID, userUID string, fields *patchPlan) helpers.DatabaseQuery {
	params := map[string]interface{}{
		"itemUID": itemUID, "toUID": toUID, "fromUID": fromUID, "operation": operation,
		"operationId": operationID, "userUID": userUID,
	}
	query := fmt.Sprintf(`MATCH (u:User{uid: $userUID})
		MATCH (itm:Item{uid: $itemUID})
		MATCH (t:System{uid: $toUID, deleted: false})
		CALL apoc.util.validate(exists((t)-[:CONTAINS_ITEM]->(:Item)), '%s', [])
		CREATE (t)-[:CONTAINS_ITEM]->(itm)
		SET itm.lastUpdateTime = datetime(), itm.lastUpdatedBy = u.lastName + " " + u.firstName
		CREATE (itm)-[:WAS_MOVED_FROM{at: datetime(), action: "ITEM_MOVE", userUid: $userUID, movedToUid: $fromUID,
			operation: $operation, operationId: $operationId}]->(t)
		WITH itm, u
		`, placementOccupiedMarker)
	if fromUID != nil {
		query += `MATCH (from:System{uid: $fromUID})
		CREATE (itm)-[:WAS_MOVED_TO{at: datetime(), action: "ITEM_MOVE", userUid: $userUID, movedFromUid: $toUID,
			operation: $operation, operationId: $operationId}]->(from)
		WITH itm, u
		`
	}
	if fields != nil {
		query += applyPlanCypher(params, "itm", "item", fields, "itm, u")
	}
	query += `RETURN count(*) AS n`
	return helpers.DatabaseQuery{Query: query, ReturnAlias: "n", Parameters: params}
}

// placementReleaseSpareQuery removes (spare)-[:IS_SPARE_FOR]->(covered) and recalculates the
// affected coverages in the same transaction (same Cypher as DELETE relationship).
func placementReleaseSpareQuery(spareUID, coveredUID string) helpers.DatabaseQuery {
	return helpers.DatabaseQuery{
		Query: `MATCH (a:System{uid: $spareUID})-[r:IS_SPARE_FOR]->(b:System{uid: $coveredUID})
		WITH a, b, collect(r) AS edges
		FOREACH (e IN edges | DELETE e)
		` + sparesRecalcCypher + `
		RETURN true AS result`,
		Parameters: map[string]interface{}{"spareUID": spareUID, "coveredUID": coveredUID},
	}
}

// placementAuditQuery writes one WAS_UPDATED_BY of the operation; bump also advances the
// system's concurrency token.
func placementAuditQuery(systemUID, userUID, action, changesJSON, operationID string, outside, bump bool) helpers.DatabaseQuery {
	query := `MATCH (u:User{uid: $userUID})
		MATCH (s:System{uid: $uid})
		`
	if bump {
		query += `SET s.lastUpdateTime = datetime(), s.lastUpdatedBy = u.lastName + " " + u.firstName
		`
	}
	query += `CREATE (s)-[:WAS_UPDATED_BY{at: datetime(), action: $action, changes: $changes,
			outsideResponsibility: ` + outsideCypher("outside") + `, operationId: $operationId}]->(u)`
	return helpers.DatabaseQuery{
		Query: query,
		Parameters: map[string]interface{}{
			"uid": systemUID, "userUID": userUID, "action": action, "changes": changesJSON,
			"operationId": operationID, "outside": outside,
		},
	}
}

// placementDeleteQuery soft-deletes an emptied system (re-checking it has no live children).
func placementDeleteQuery(systemUID, userUID, operationID string, outside bool) helpers.DatabaseQuery {
	return helpers.DatabaseQuery{
		Query: fmt.Sprintf(`MATCH (u:User{uid: $userUID})
		MATCH (s:System{uid: $uid, deleted: false})
		CALL apoc.util.validate(exists((s)-[:HAS_SUBSYSTEM]->(:System{deleted: false})), '%s', [])
		SET s.deleted = true, s.lastUpdateTime = datetime(), s.lastUpdatedBy = u.lastName + " " + u.firstName
		CREATE (s)-[:WAS_UPDATED_BY{at: datetime(), action: "DELETE",
			outsideResponsibility: `+outsideCypher("outside")+`, operationId: $operationId}]->(u)
		RETURN count(*) AS n`, placementHasChildrenMarker),
		ReturnAlias: "n",
		Parameters:  map[string]interface{}{"uid": systemUID, "userUID": userUID, "operationId": operationID, "outside": outside},
	}
}
