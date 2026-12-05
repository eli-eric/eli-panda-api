package systemsService

import (
	"sort"
	"strings"

	"panda/apigateway/helpers"
	"panda/apigateway/services/systems-service/models"

	"github.com/google/uuid"
	"github.com/neo4j/neo4j-go-driver/v4/neo4j"
)

// ChangeTypePhysicalItem marks the "physicalItem" ChangeEntry of an item move.
const ChangeTypePhysicalItem helpers.ChangeType = "physicalItem"

// PlacePhysicalItem runs the placement command. dryRun plans in a read transaction and writes
// nothing; otherwise the same plan is rebuilt under write locks and applied in ONE transaction.
func (svc *SystemsService) PlacePhysicalItem(itemUID, facilityCode, userUID string, req *models.PlacementRequest, dryRun bool) (models.PlacementPlan, error) {
	session, _ := helpers.NewNeo4jSession(*svc.neo4jDriver)
	defer session.Close()

	work := func(tx neo4j.Transaction) (interface{}, error) {
		r := &txPlacementReader{tx: tx, facilityCode: facilityCode, userUID: userUID}
		plan, err := buildPlacementPlan(r, uuid.NewString, itemUID, req)
		if err != nil {
			return nil, err
		}
		if dryRun {
			return renderPlacementPlan(plan, nil), nil
		}
		return svc.lockAndApply(tx, r, plan, itemUID, facilityCode, userUID, req)
	}
	var out interface{}
	var err error
	if dryRun {
		out, err = session.ReadTransaction(work)
	} else {
		out, err = session.WriteTransaction(work)
	}
	if err != nil {
		return models.PlacementPlan{}, mapPlacementWriteError(err)
	}
	return out.(models.PlacementPlan), nil
}

// lockAndApply locks every node the first plan touches, re-plans on the now stable state
// (in-tx re-check of holders, occupancy and tokens) and applies it.
func (svc *SystemsService) lockAndApply(tx neo4j.Transaction, r *txPlacementReader, first *placementPlan, itemUID, facilityCode, userUID string, req *models.PlacementRequest) (interface{}, error) {
	if err := txRun(tx, placementLockQuery(first.lockItems, first.lockSystems())); err != nil {
		return nil, err
	}
	plan, err := buildPlacementPlan(r, uuid.NewString, itemUID, req)
	if err != nil {
		return nil, err
	}
	if strings.Join(plan.lockSystems(), ",") != strings.Join(first.lockSystems(), ",") ||
		strings.Join(plan.lockItems, ",") != strings.Join(first.lockItems, ",") {
		return nil, placementConflict(conflictItemMoved, "placement state changed concurrently, reload and retry")
	}
	operationID := uuid.NewString()
	if err := applyPlacementPlan(tx, plan, facilityCode, userUID, operationID); err != nil {
		return nil, err
	}
	return renderPlacementPlan(plan, &operationID), nil
}

func mapPlacementWriteError(err error) error {
	msg := err.Error()
	switch {
	case strings.Contains(msg, placementOccupiedMarker):
		return placementConflict(conflictDestinationOccupied, "destination already holds an item")
	case strings.Contains(msg, placementHasChildrenMarker):
		return placementConflict(conflictHasChildren, "system has subsystems")
	}
	return err
}

// --- audit entries -----------------------------------------------------------------------

func targetCounterpart(t placementTarget) *models.PlacementCounterpart {
	if t.created != nil {
		return &models.PlacementCounterpart{UID: t.created.uid, Name: t.created.name, Container: t.created.container}
	}
	return existingCounterpart(t.existing)
}

func existingCounterpart(s *placementSystemState) *models.PlacementCounterpart {
	if s == nil {
		return nil
	}
	return &models.PlacementCounterpart{UID: s.UID, Name: s.Name, SystemCode: s.SystemCode, Container: systemContainer(s)}
}

func systemContainer(s *placementSystemState) *string {
	if s.Container != nil {
		return s.Container
	}
	return s.ParentContainer
}

func placementEntry(m plannedMove, direction string, counterpart *models.PlacementCounterpart) helpers.ChangeEntry {
	value := &models.PlacementChangeValue{
		UID: m.item.UID, EUN: m.item.EUN, CatalogueName: m.item.CatalogueName,
		Name: nonBlank(m.item.Name), SerialNumber: m.item.SerialNumber,
		Direction: direction, Operation: m.operation, Counterpart: counterpart,
	}
	if direction == "OUT" {
		return helpers.ChangeEntry{Field: "physicalItem", Type: string(ChangeTypePhysicalItem), OldValue: value}
	}
	return helpers.ChangeEntry{Field: "physicalItem", Type: string(ChangeTypePhysicalItem), NewValue: value}
}

func itemEntity(item *placementItemState) *helpers.ChangeEntity {
	name := item.Name
	if item.EUN != nil {
		name = *item.EUN
	}
	return &helpers.ChangeEntity{Type: "item", UID: item.UID, Name: name}
}

// systemAuditEntries groups the operation's change entries by system uid (in plan order).
func systemAuditEntries(plan *placementPlan) (map[string][]helpers.ChangeEntry, []string) {
	entries := map[string][]helpers.ChangeEntry{}
	order := []string{}
	add := func(uid string, e helpers.ChangeEntry) {
		if _, ok := entries[uid]; !ok {
			order = append(order, uid)
		}
		entries[uid] = append(entries[uid], e)
	}
	for _, m := range plan.moves {
		if m.from != nil {
			add(m.from.UID, placementEntry(m, "OUT", targetCounterpart(m.to)))
		}
		add(m.to.uid(), placementEntry(m, "IN", existingCounterpart(m.from)))
		if m.fields != nil {
			for _, c := range m.fields.changes {
				c.Entity = itemEntity(m.item)
				add(m.to.uid(), c)
			}
		}
	}
	for _, rel := range plan.releases {
		add(rel.spare.UID, helpers.ChangeEntry{Field: "IS_SPARE_FOR", Type: string(helpers.ChangeTypeRelationship),
			OldValue: &relationshipChangeValue{UID: rel.covered.UID, Name: rel.covered.Name, Direction: "outbound"}})
		add(rel.covered.UID, helpers.ChangeEntry{Field: "IS_SPARE_FOR", Type: string(helpers.ChangeTypeRelationship),
			OldValue: &relationshipChangeValue{UID: rel.spare.UID, Name: rel.spare.Name, Direction: "inbound"}})
	}
	return entries, order
}

func insertEntries(c *plannedSystem) []helpers.ChangeEntry {
	var changes []helpers.ChangeEntry
	changes = helpers.AppendIfChanged(changes, "name", helpers.ChangeTypeString, nil, c.name)
	changes = helpers.AppendIfChanged(changes, "systemLevel", helpers.ChangeTypeString, nil, c.level)
	changes = helpers.AppendIfChanged(changes, "responsible", helpers.ChangeTypeCodebook, nil, c.responsible)
	changes = helpers.AppendIfChanged(changes, "location", helpers.ChangeTypeCodebook, nil, c.location)
	changes = helpers.AppendIfChanged(changes, "zone", helpers.ChangeTypeCodebook, nil, c.zone)
	return changes
}

func createdRelationsPlan(c *plannedSystem) *patchPlan {
	plan := newPatchPlan()
	add := func(spec codebookRelSpec, ref *models.CodebookRef) {
		if ref != nil {
			plan.relations = append(plan.relations, relationPatch{relType: spec.relType, label: spec.label, uids: []string{ref.UID}})
		}
	}
	add(specResponsible, c.responsible)
	add(specLocation, c.location)
	add(specZone, c.zone)
	return plan
}

// applyPlacementPlan writes the plan: created systems, item moves (detach all, then attach),
// spare releases, one audit per touched system (+ token bump), deletes.
func applyPlacementPlan(tx neo4j.Transaction, plan *placementPlan, facilityCode, userUID, operationID string) error {
	for _, c := range plan.created {
		q := placementCreateSystemQuery(c, facilityCode, userUID, operationID, createdRelationsPlan(c), helpers.MarshalChanges(insertEntries(c)))
		if created, err := txSingle[models.UIDRef](tx, q); err != nil || created == nil {
			if err == nil {
				err = helpers.ERR_NOT_FOUND
			}
			return err
		}
	}
	items := make([]string, 0, len(plan.moves))
	for _, m := range plan.moves {
		items = append(items, m.item.UID)
	}
	if err := txRun(tx, placementDetachQuery(items)); err != nil {
		return err
	}
	for _, m := range plan.moves {
		var from *string
		if m.from != nil {
			from = &m.from.UID
		}
		if err := txRunExpectRows(tx, placementAttachQuery(m.item.UID, from, m.to.uid(), m.operation, operationID, userUID, m.fields)); err != nil {
			return err
		}
	}
	for _, rel := range plan.releases {
		if err := txRun(tx, placementReleaseSpareQuery(rel.spare.UID, rel.covered.UID)); err != nil {
			return err
		}
	}
	entries, order := systemAuditEntries(plan)
	for _, uid := range order {
		_, bump := plan.tokenSystems[uid]
		q := placementAuditQuery(uid, userUID, "UPDATE", helpers.MarshalChanges(entries[uid]), operationID, outsideOf(plan, uid), bump)
		if err := txRun(tx, q); err != nil {
			return err
		}
	}
	for _, d := range plan.deletes {
		if err := txRunExpectRows(tx, placementDeleteQuery(d.system.UID, userUID, operationID, plan.outsideByUID[d.system.UID])); err != nil {
			return err
		}
	}
	return nil
}

// outsideOf is the soft-lock flag of an existing system, or of a created system's parent.
func outsideOf(plan *placementPlan, uid string) bool {
	if v, ok := plan.outsideByUID[uid]; ok {
		return v
	}
	for _, c := range plan.created {
		if c.uid == uid {
			return c.outside
		}
	}
	return false
}

// --- response ----------------------------------------------------------------------------

func existingRef(s *placementSystemState) models.PlacementSystemRef {
	uid := s.UID
	return models.PlacementSystemRef{UID: &uid, Name: s.Name, SystemCode: s.SystemCode, Container: systemContainer(s)}
}

func targetRef(t placementTarget, dryRun bool) models.PlacementSystemRef {
	if t.created == nil {
		return existingRef(t.existing)
	}
	ref := models.PlacementSystemRef{Name: t.created.name, Container: t.created.container, IsNew: true}
	if !dryRun {
		uid := t.created.uid
		ref.UID = &uid
	}
	return ref
}

func itemRef(item *placementItemState) models.PlacementItemRef {
	return models.PlacementItemRef{
		UID: item.UID, EUN: item.EUN, CatalogueName: item.CatalogueName,
		Name: nonBlank(item.Name), SerialNumber: item.SerialNumber,
	}
}

// nonBlank maps "" (the item query coalesces a missing name to "") to nil.
func nonBlank(value string) *string {
	if strings.TrimSpace(value) == "" {
		return nil
	}
	return &value
}

// renderPlacementPlan is the API view of a plan; operationID nil = dry run.
func renderPlacementPlan(plan *placementPlan, operationID *string) models.PlacementPlan {
	dryRun := operationID == nil
	out := models.PlacementPlan{
		DryRun: dryRun, OperationID: operationID,
		Moves: []models.PlacementMove{}, CreatedSystems: []models.PlacementCreatedSystem{},
		DeletedSystems: []models.PlacementDeletedSystem{}, ReleasedSpareLinks: []models.PlacementSpareLink{},
		ItemChanges: []models.PlacementItemChange{}, TouchedSystems: []models.PlacementTouchedSystem{},
		OutsideResponsibility: []models.PlacementSystemRef{},
	}
	for _, m := range plan.moves {
		move := models.PlacementMove{Item: itemRef(m.item), To: targetRef(m.to, dryRun), Operation: m.operation}
		if m.from != nil {
			from := existingRef(m.from)
			move.From = &from
		}
		out.Moves = append(out.Moves, move)
		if m.fields != nil {
			out.ItemChanges = append(out.ItemChanges, models.PlacementItemChange{Item: itemRef(m.item), Changes: m.fields.changes})
		}
	}
	for _, c := range plan.created {
		out.CreatedSystems = append(out.CreatedSystems, models.PlacementCreatedSystem{
			System: targetRef(placementTarget{created: c}, dryRun), Parent: existingRef(c.parent), SystemLevel: c.level,
			Responsible: c.responsible, Location: c.location, Zone: c.zone, ForItemUID: c.forItem,
		})
	}
	for _, d := range plan.deletes {
		out.DeletedSystems = append(out.DeletedSystems, models.PlacementDeletedSystem{System: existingRef(d.system), Reason: d.reason})
	}
	for _, rel := range plan.releases {
		covered := rel.covered
		out.ReleasedSpareLinks = append(out.ReleasedSpareLinks, models.PlacementSpareLink{
			SpareSystem:   existingRef(rel.spare),
			CoveredSystem: models.PlacementSystemRef{UID: &covered.UID, Name: covered.Name, SystemCode: covered.SystemCode},
		})
	}
	for _, uid := range plan.lockSystems() {
		ref := existingRef(plan.touched[uid])
		outside := plan.outsideByUID[uid]
		out.TouchedSystems = append(out.TouchedSystems, models.PlacementTouchedSystem{PlacementSystemRef: ref, OutsideResponsibility: outside})
		if outside {
			out.OutsideResponsibility = append(out.OutsideResponsibility, ref)
		}
	}
	sort.SliceStable(out.TouchedSystems, func(i, j int) bool { return out.TouchedSystems[i].Name < out.TouchedSystems[j].Name })
	sort.SliceStable(out.OutsideResponsibility, func(i, j int) bool { return out.OutsideResponsibility[i].Name < out.OutsideResponsibility[j].Name })
	return out
}
