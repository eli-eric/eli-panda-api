// =====================================================================================
// Item placement integrity — MANUAL script (NOT a migration, never run automatically).
//
// Run PART A (read-only report) on dev / test / prod before enabling the placement v2 UI.
// Review every finding, then run the needed PART B statements one by one (Neo4j Browser).
// PART B writes audit edges as the user in $userUid:
//   :param userUid => '<your User.uid>'
//   :param facilityCode => 'B'
// =====================================================================================


// -------------------------------------------------------------------------------------
// PART A — REPORT (read-only)
// -------------------------------------------------------------------------------------

// A1. Systems holding more than one item (placement allows one item per system).
MATCH (s:System)-[:CONTAINS_ITEM]->(i:Item)
WITH s, collect(i.uid) AS items, collect(i.eun) AS euns
WHERE size(items) > 1
RETURN 'A1 system with >1 item' AS check, s.uid AS systemUid, s.name AS systemName,
       coalesce(s.deleted, false) AS systemDeleted, items, euns
ORDER BY systemName;

// A2. Items with more than one holder.
MATCH (s:System)-[:CONTAINS_ITEM]->(i:Item)
WITH i, collect({uid: s.uid, name: s.name, deleted: coalesce(s.deleted, false)}) AS holders
WHERE size(holders) > 1
RETURN 'A2 item with >1 holder' AS check, i.uid AS itemUid, i.eun AS eun, holders
ORDER BY eun;

// A3. Items whose only holders are deleted systems ("limbo": invisible in the UI).
MATCH (i:Item)<-[:CONTAINS_ITEM]-(:System)
WHERE coalesce(i.deleted, false) = false
  AND NOT exists((i)<-[:CONTAINS_ITEM]-(:System{deleted: false}))
RETURN 'A3 item only in deleted systems' AS check, i.uid AS itemUid, i.eun AS eun,
       [(s:System)-[:CONTAINS_ITEM]->(i) | {uid: s.uid, name: s.name}] AS deletedHolders
ORDER BY eun;

// A4. Items without any holder (legacy order lines without a system).
MATCH (i:Item)
WHERE coalesce(i.deleted, false) = false AND NOT exists((i)<-[:CONTAINS_ITEM]-(:System))
RETURN 'A4 unplaced item' AS check, i.uid AS itemUid, i.eun AS eun,
       head([(o:Order)-[:HAS_ORDER_LINE]->(i) | o.name]) AS orderName,
       head([(o:Order)-[:HAS_ORDER_LINE]->(i) | head([(o)-[:BELONGS_TO_FACILITY]->(f) | f.code])]) AS orderFacility
ORDER BY eun;

// A5. Live systems without a facility.
MATCH (s:System)
WHERE coalesce(s.deleted, false) = false AND NOT exists((s)-[:BELONGS_TO_FACILITY]->(:Facility))
RETURN 'A5 system without facility' AS check, s.uid AS systemUid, s.name AS systemName,
       head([(a:System)-[:HAS_SUBSYSTEM*1..50]->(s) WHERE exists((a)-[:BELONGS_TO_FACILITY]->()) |
             head([(a)-[:BELONGS_TO_FACILITY]->(f) | f.code])]) AS ancestorFacility
ORDER BY systemName;

// A6. Phantom spare coverage: IS_SPARE_FOR from a system that holds no item (or is deleted).
MATCH (spare:System)-[r:IS_SPARE_FOR]->(covered:System)
WHERE coalesce(spare.deleted, false) = true OR NOT exists((spare)-[:CONTAINS_ITEM]->(:Item))
RETURN 'A6 phantom spare link' AS check, spare.uid AS spareUid, spare.name AS spareName,
       coalesce(spare.deleted, false) AS spareDeleted, covered.uid AS coveredUid, covered.name AS coveredName, r.coverage AS coverage
ORDER BY spareName;

// A7. Items held DIRECTLY by a configured Stock/Trash container (must sit in a per-item subsystem).
MATCH (f:Facility)-[d:HAS_DEFAULT_SYSTEM]->(c:System)-[:CONTAINS_ITEM]->(i:Item)
RETURN 'A7 item directly in container' AS check, f.code AS facility, d.purpose AS container,
       c.uid AS containerUid, i.uid AS itemUid, i.eun AS eun
ORDER BY facility, container, eun;

// A8. Legacy System.status values written by the old assign-spare flow.
MATCH (s:System) WHERE s.status IS NOT NULL
RETURN 'A8 legacy status' AS check, s.uid AS systemUid, s.name AS systemName, s.status AS status,
       coalesce(s.deleted, false) AS deleted, exists((s)-[:CONTAINS_ITEM]->(:Item)) AS holdsItem,
       exists((s)-[:HAS_SUBSYSTEM]->(:System{deleted: false})) AS hasLiveChildren
ORDER BY status, systemName;

// A9. Placed items whose order line is not delivered (HAS_ORDER_LINE.isDelivered not true).
// GET /v1/physical-items hides them unless includeUndelivered=true — legacy installed items
// without the flag would disappear from the default picker. Per facility of the live holder.
MATCH (f:Facility)<-[:BELONGS_TO_FACILITY]-(s:System{deleted: false})-[:CONTAINS_ITEM]->(i:Item)<-[ol:HAS_ORDER_LINE]-(:Order)
WHERE coalesce(i.deleted, false) = false AND coalesce(ol.isDelivered, false) = false
RETURN 'A9 placed but not delivered' AS check, f.code AS facility,
       count(DISTINCT i) AS items,
       count(DISTINCT CASE WHEN ol.isDelivered IS NULL THEN i END) AS itemsWithoutFlag,
       count(DISTINCT CASE WHEN ol.isDelivered = false THEN i END) AS itemsFlaggedFalse
ORDER BY facility;

// A10. Summary counts.
CALL { MATCH (s:System)-[:CONTAINS_ITEM]->(i:Item) WITH s, count(i) AS c WHERE c > 1 RETURN count(s) AS a1 }
CALL { MATCH (s:System)-[:CONTAINS_ITEM]->(i:Item) WITH i, count(s) AS c WHERE c > 1 RETURN count(i) AS a2 }
CALL { MATCH (i:Item)<-[:CONTAINS_ITEM]-(:System) WHERE coalesce(i.deleted, false) = false
       AND NOT exists((i)<-[:CONTAINS_ITEM]-(:System{deleted: false})) RETURN count(DISTINCT i) AS a3 }
CALL { MATCH (i:Item) WHERE coalesce(i.deleted, false) = false AND NOT exists((i)<-[:CONTAINS_ITEM]-(:System)) RETURN count(i) AS a4 }
CALL { MATCH (s:System) WHERE coalesce(s.deleted, false) = false AND NOT exists((s)-[:BELONGS_TO_FACILITY]->(:Facility)) RETURN count(s) AS a5 }
CALL { MATCH (spare:System)-[r:IS_SPARE_FOR]->() WHERE coalesce(spare.deleted, false) = true OR NOT exists((spare)-[:CONTAINS_ITEM]->(:Item)) RETURN count(r) AS a6 }
CALL { MATCH (:Facility)-[:HAS_DEFAULT_SYSTEM]->(:System)-[r:CONTAINS_ITEM]->(:Item) RETURN count(r) AS a7 }
CALL { MATCH (s:System) WHERE s.status IS NOT NULL RETURN count(s) AS a8 }
CALL { MATCH (:System{deleted: false})-[:CONTAINS_ITEM]->(i:Item)<-[ol:HAS_ORDER_LINE]-(:Order)
       WHERE coalesce(i.deleted, false) = false AND coalesce(ol.isDelivered, false) = false RETURN count(DISTINCT i) AS a9 }
RETURN a1 AS systemsWithManyItems, a2 AS itemsWithManyHolders, a3 AS itemsOnlyInDeletedSystems,
       a4 AS unplacedItems, a5 AS systemsWithoutFacility, a6 AS phantomSpareLinks,
       a7 AS itemsDirectlyInContainer, a8 AS legacyStatusSystems, a9 AS placedButUndeliveredItems;


// -------------------------------------------------------------------------------------
// PART B — FIXES (writes; run one statement at a time, after reviewing PART A)
// -------------------------------------------------------------------------------------

// B1 (A7). Re-wrap items held directly by a container into their own subsystem
// "<catalogue name> · EUN <eun>" (same shape the placement API creates): level
// SUBSYSTEMS_AND_PARTS in Stock, TRASH in Trash, marked containerHolder = true so the
// placement API auto-deletes it once emptied. The container level must allow that child level
// (Stock: KEY_SYSTEMS / SUBSYSTEMS_AND_PARTS; Trash: TECHNOLOGY_UNIT / KEY_SYSTEMS / SUBSYSTEMS_AND_PARTS).
MATCH (u:User{uid: $userUid})
MATCH (f:Facility)-[d:HAS_DEFAULT_SYSTEM]->(c:System)-[r:CONTAINS_ITEM]->(i:Item)
WITH u, f, c, r, i, CASE d.purpose WHEN 'TRASH' THEN 'TRASH' ELSE 'SUBSYSTEMS_AND_PARTS' END AS slotLevel,
     coalesce(head([(i)-[:IS_BASED_ON]->(ci:CatalogueItem) | ci.name]), i.name, 'Item') +
     CASE WHEN i.eun IS NULL OR i.eun = '' THEN '' ELSE ' \u00B7 EUN ' + i.eun END AS slotName
CREATE (slot:System{uid: apoc.create.uuid(), name: slotName, systemLevel: slotLevel, deleted: false, containerHolder: true,
                    lastUpdateTime: datetime(), lastUpdatedBy: u.lastName + ' ' + u.firstName})-[:BELONGS_TO_FACILITY]->(f)
CREATE (c)-[:HAS_SUBSYSTEM]->(slot)
DELETE r
CREATE (slot)-[:CONTAINS_ITEM]->(i)
SET c.isTreeNode = true
FOREACH (x IN [(c)-[:HAS_RESPONSIBLE]->(e) | e] | CREATE (slot)-[:HAS_RESPONSIBLE]->(x))
FOREACH (x IN [(c)-[:HAS_LOCATION]->(l) | l] | CREATE (slot)-[:HAS_LOCATION]->(x))
FOREACH (x IN [(c)-[:HAS_ZONE]->(z) | z] | CREATE (slot)-[:HAS_ZONE]->(x))
CREATE (slot)-[:WAS_UPDATED_BY{at: datetime(), action: 'INSERT',
  changes: apoc.convert.toJson([{field: 'name', type: 'string', oldValue: null, newValue: slotName},
                                {field: 'systemLevel', type: 'string', oldValue: null, newValue: slotLevel}])}]->(u)
RETURN c.uid AS containerUid, slot.uid AS slotUid, slotName, slotLevel, i.uid AS itemUid;

// B2 (A6). Remove phantom spare links (spare system empty or deleted) with audit on both sides,
// then recalculate the coverage of the affected systems.
MATCH (u:User{uid: $userUid})
MATCH (a:System)-[r:IS_SPARE_FOR]->(b:System)
WHERE coalesce(a.deleted, false) = true OR NOT exists((a)-[:CONTAINS_ITEM]->(:Item))
WITH u, a, b, collect(r) AS edges
FOREACH (e IN edges | DELETE e)
CREATE (a)-[:WAS_UPDATED_BY{at: datetime(), action: 'UPDATE',
  changes: apoc.convert.toJson([{field: 'IS_SPARE_FOR', type: 'relationship', oldValue: {uid: b.uid, name: b.name, direction: 'outbound'}, newValue: null}])}]->(u)
CREATE (b)-[:WAS_UPDATED_BY{at: datetime(), action: 'UPDATE',
  changes: apoc.convert.toJson([{field: 'IS_SPARE_FOR', type: 'relationship', oldValue: {uid: a.uid, name: a.name, direction: 'inbound'}, newValue: null}])}]->(u)
WITH DISTINCT b
OPTIONAL MATCH (:System)-[sp:IS_SPARE_FOR]->(b)
WITH b, coalesce(sum(sp.coverage), 0) AS coverage
SET b.sparePartsCoverageSum = CASE WHEN coalesce(b.minimalSpareParstCount, 0) > 0 THEN coverage ELSE b.sparePartsCoverageSum END,
    b.sp_coverage = CASE WHEN coalesce(b.minimalSpareParstCount, 0) > 0 THEN toFloat(coverage) / b.minimalSpareParstCount ELSE null END
RETURN count(b) AS recalculatedSystems;

// B2b. Re-normalise IS_SPARE_FOR.coverage (1 / outdegree) of the remaining spare systems.
MATCH (a:System)-[r:IS_SPARE_FOR]->()
WITH a, collect(r) AS edges
FOREACH (e IN edges | SET e.coverage = 1.0 / size(edges))
RETURN count(a) AS spareSystems;

// B3 (A5). Attach live systems without a facility to their nearest ancestor's facility.
MATCH (s:System)
WHERE coalesce(s.deleted, false) = false AND NOT exists((s)-[:BELONGS_TO_FACILITY]->(:Facility))
MATCH p = (a:System)-[:HAS_SUBSYSTEM*1..50]->(s)
WHERE exists((a)-[:BELONGS_TO_FACILITY]->(:Facility))
WITH s, a ORDER BY length(p)
WITH s, head(collect(a)) AS ancestor
MATCH (ancestor)-[:BELONGS_TO_FACILITY]->(f:Facility)
MERGE (s)-[:BELONGS_TO_FACILITY]->(f)
RETURN s.uid AS systemUid, f.code AS facility;

// B4 (A8). Soft-delete empty leftovers of the old assign-spare flow (status 'deleted', no item,
// no live children) and drop the legacy status property everywhere.
MATCH (u:User{uid: $userUid})
MATCH (s:System{status: 'deleted'})
WHERE coalesce(s.deleted, false) = false
  AND NOT exists((s)-[:CONTAINS_ITEM]->(:Item))
  AND NOT exists((s)-[:HAS_SUBSYSTEM]->(:System{deleted: false}))
SET s.deleted = true, s.lastUpdateTime = datetime()
CREATE (s)-[:WAS_UPDATED_BY{at: datetime(), action: 'DELETE'}]->(u)
RETURN s.uid AS deletedSystemUid;

MATCH (s:System) WHERE s.status IS NOT NULL
REMOVE s.status
RETURN count(s) AS cleared;

// B5 (A1 / A2 / A3). Double holders and limbo items need a human decision. Detach one
// specific holder edge (then place the item properly via the placement API / UI):
//   :param systemUid => '<holder to detach>'
//   :param itemUid => '<item>'
MATCH (u:User{uid: $userUid})
MATCH (s:System{uid: $systemUid})-[r:CONTAINS_ITEM]->(i:Item{uid: $itemUid})
DELETE r
CREATE (s)-[:WAS_UPDATED_BY{at: datetime(), action: 'UPDATE',
  changes: apoc.convert.toJson([{field: 'physicalItem', type: 'physicalItem',
    oldValue: {uid: i.uid, eun: i.eun, catalogueName: head([(i)-[:IS_BASED_ON]->(ci) | ci.name]), direction: 'OUT', operation: 'INTEGRITY_FIX', counterpart: null},
    newValue: null}])}]->(u)
RETURN s.uid AS detachedFrom, i.uid AS itemUid;
