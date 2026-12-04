package systemsService

import (
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"panda/apigateway/helpers"
	"panda/apigateway/services/systems-service/models"
)

// PlacementConflictError is a 409 of the placement command (Code: STALE excluded, see
// ErrStaleSystem): ITEM_MOVED | DESTINATION_OCCUPIED | HAS_CHILDREN | CONTAINER.
type PlacementConflictError struct {
	Code string
	Msg  string
}

func (e *PlacementConflictError) Error() string { return e.Msg }

func placementConflict(code, format string, args ...interface{}) error {
	return &PlacementConflictError{Code: code, Msg: fmt.Sprintf(format, args...)}
}

// ErrContainerNotConfigured: a STOCK/TRASH target was requested but the facility has none (422).
var ErrContainerNotConfigured = errors.New("facility container is not configured")

const (
	conflictItemMoved           = "ITEM_MOVED"
	conflictDestinationOccupied = "DESTINATION_OCCUPIED"
	conflictHasChildren         = "HAS_CHILDREN"
	conflictContainer           = "CONTAINER"

	containerSubsystemLevel = "SUBSYSTEMS_AND_PARTS"
)

// containerChildLevel is the level of a per-item subsystem: SUBSYSTEMS_AND_PARTS in Stock,
// TRASH in Trash. The container's own level must allow it as a child level.
func containerChildLevel(purpose string) string {
	if purpose == models.ContainerTrash {
		return "TRASH"
	}
	return containerSubsystemLevel
}

// placementItemState is an item as read for planning.
type placementItemState struct {
	UID             string              `json:"uid"`
	Name            string              `json:"name"`
	EUN             *string             `json:"eun"`
	SerialNumber    *string             `json:"serialNumber"`
	CatalogueName   *string             `json:"catalogueName"`
	Deleted         bool                `json:"deleted"`
	Holders         []string            `json:"holders"`
	HoldersInFacil  bool                `json:"holdersInFacility"`
	OrderInFacility bool                `json:"orderInFacility"`
	ItemUsage       *models.CodebookRef `json:"itemUsage"`
	ConditionStatus *models.CodebookRef `json:"conditionStatus"`
}

// placementSystemState is a system as read for planning.
type placementSystemState struct {
	UID             string     `json:"uid"`
	Name            string     `json:"name"`
	SystemCode      *string    `json:"systemCode"`
	SystemLevel     *string    `json:"systemLevel"`
	Deleted         bool       `json:"deleted"`
	InFacility      bool       `json:"inFacility"`
	LastUpdateTime  *time.Time `json:"lastUpdateTime"`
	ItemUIDs        []string   `json:"itemUids"`
	Container       *string    `json:"container"`
	ParentContainer *string    `json:"parentContainer"`
	HasLiveChildren bool       `json:"hasLiveChildren"`
	// ContainerHolder marks a per-item container subsystem created by the placement API.
	ContainerHolder bool                `json:"containerHolder"`
	SpareFor        []models.SystemRef  `json:"spareFor"`
	Responsible     *models.CodebookRef `json:"responsible"`
	Location        *models.CodebookRef `json:"location"`
	Zone            *models.CodebookRef `json:"zone"`
}

// placementReader is everything the planner reads; implemented on a transaction (see
// systems-placement-queries.go) and faked in unit tests. Missing nodes come back as nil.
type placementReader interface {
	item(uid string) (*placementItemState, error)
	system(uid string) (*placementSystemState, error)
	containerUID(purpose string) (*string, error)
	outside(systemUID string) (bool, error)
	resolveRef(spec codebookRelSpec, uid string) (*models.CodebookRef, error)
}

// plannedSystem is a system created by the command.
type plannedSystem struct {
	uid         string
	name        string
	level       string
	parent      *placementSystemState
	container   *string // container purpose when the parent is a container
	responsible *models.CodebookRef
	location    *models.CodebookRef
	zone        *models.CodebookRef
	forItem     string
	outside     bool
}

// placementTarget is where an item ends up: an existing system or a planned one.
type placementTarget struct {
	existing *placementSystemState
	created  *plannedSystem
}

func (t placementTarget) uid() string {
	if t.created != nil {
		return t.created.uid
	}
	return t.existing.UID
}

type plannedMove struct {
	item      *placementItemState
	from      *placementSystemState
	to        placementTarget
	operation string
	fields    *patchPlan // item field changes (nil = none)
}

type plannedDelete struct {
	system *placementSystemState
	reason string
}

type plannedSpareRelease struct {
	spare   *placementSystemState
	covered models.SystemRef
}

// placementPlan is the full write set of one placement command.
type placementPlan struct {
	moves    []plannedMove
	created  []*plannedSystem
	deletes  []plannedDelete
	releases []plannedSpareRelease
	// existing systems whose token is checked + bumped, by uid
	tokenSystems map[string]*placementSystemState
	// every existing system that is audited or parents a created system, with its outside flag
	touched      map[string]*placementSystemState
	outsideByUID map[string]bool
	lockItems    []string
}

func (p *placementPlan) lockSystems() []string {
	uids := make([]string, 0, len(p.touched))
	for uid := range p.touched {
		uids = append(uids, uid)
	}
	sort.Strings(uids)
	return uids
}

type placementPlanner struct {
	r      placementReader
	newUID func() string
	plan   *placementPlan
}

func checkToken(sys *placementSystemState, tok models.PatchToken) error {
	if tok.Present && !tokensEqual(tok.Value, sys.LastUpdateTime) {
		return ErrStaleSystem
	}
	return nil
}

func (p *placementPlanner) touch(sys *placementSystemState) {
	p.plan.touched[sys.UID] = sys
}

// liveSystem loads uid and 404s when it is missing, deleted or of another facility.
func (p *placementPlanner) liveSystem(uid string) (*placementSystemState, error) {
	sys, err := p.r.system(uid)
	if err != nil {
		return nil, err
	}
	if sys == nil || sys.Deleted || !sys.InFacility {
		return nil, helpers.ERR_NOT_FOUND
	}
	return sys, nil
}

func (p *placementPlanner) loadItem(uid string) (*placementItemState, error) {
	item, err := p.r.item(uid)
	if err != nil {
		return nil, err
	}
	if item == nil || item.Deleted {
		return nil, helpers.ERR_NOT_FOUND
	}
	if len(item.Holders) > 0 && !item.HoldersInFacil {
		return nil, helpers.ERR_NOT_FOUND
	}
	if len(item.Holders) == 0 && !item.OrderInFacility {
		return nil, helpers.ERR_NOT_FOUND
	}
	if len(item.Holders) > 1 {
		return nil, placementConflict(conflictItemMoved, "item %s has %d holders, run the integrity fix", uid, len(item.Holders))
	}
	return item, nil
}

// buildPlacementPlan validates the request against the current state and returns the plan.
func buildPlacementPlan(r placementReader, newUID func() string, itemUID string, req *models.PlacementRequest) (*placementPlan, error) {
	p := &placementPlanner{r: r, newUID: newUID, plan: &placementPlan{
		tokenSystems: map[string]*placementSystemState{},
		touched:      map[string]*placementSystemState{},
		outsideByUID: map[string]bool{},
	}}
	if err := validatePlacementShape(req); err != nil {
		return nil, err
	}
	item, err := p.loadItem(itemUID)
	if err != nil {
		return nil, err
	}
	source, err := p.source(item, req.Source)
	if err != nil {
		return nil, err
	}
	dest, occupant, err := p.destination(item, source, req.Destination)
	if err != nil {
		return nil, err
	}
	if err := p.checkOccupant(occupant, req.Displaced); err != nil {
		return nil, err
	}
	fields, err := p.itemFields(item, req.Item)
	if err != nil {
		return nil, err
	}
	p.plan.moves = append(p.plan.moves, plannedMove{item: item, from: source, to: dest, operation: models.PlacementOperationMove, fields: fields})
	p.plan.lockItems = []string{item.UID}

	swapIntoSource := false
	if occupant != "" {
		if swapIntoSource, err = p.displaced(occupant, source, dest.existing, req.Displaced); err != nil {
			return nil, err
		}
	}
	if source != nil {
		if err := p.sourceAfterwards(source, req.Source, swapIntoSource); err != nil {
			return nil, err
		}
		p.releaseSpares(source)
	}
	if err := p.resolveOutside(); err != nil {
		return nil, err
	}
	sort.Strings(p.plan.lockItems)
	return p.plan, nil
}

func validatePlacementShape(req *models.PlacementRequest) error {
	d := req.Destination
	set := 0
	for _, present := range []bool{d.SystemUID != nil, d.NewSystem != nil, d.Container != nil} {
		if present {
			set++
		}
	}
	if set != 1 {
		return validationErr("destination needs exactly one of systemUid, newSystem, container")
	}
	if d.Container != nil && *d.Container != models.ContainerStock && *d.Container != models.ContainerTrash {
		return validationErr("invalid destination.container: %s", *d.Container)
	}
	if d.NewSystem != nil && strings.TrimSpace(d.NewSystem.ParentUID) == "" {
		return validationErr("destination.newSystem.parentUid is required")
	}
	if s := req.Source; s != nil {
		if s.SystemUID == "" {
			return validationErr("source.systemUid is required")
		}
		if s.AfterMove != models.AfterMoveKeep && s.AfterMove != models.AfterMoveDelete {
			return validationErr("invalid source.afterMove: %s", s.AfterMove)
		}
	}
	if x := req.Displaced; x != nil {
		if d.SystemUID == nil {
			return validationErr("displaced only applies to an existing destination system")
		}
		switch x.To {
		case models.DisplacedSwap, models.DisplacedStock, models.DisplacedTrash:
		case models.DisplacedSystem:
			if x.SystemUID == nil || *x.SystemUID == "" {
				return validationErr("displaced.systemUid is required for SYSTEM")
			}
		default:
			return validationErr("invalid displaced.to: %s", x.To)
		}
		if x.ExpectedItemUID == "" {
			return validationErr("displaced.expectedItemUid is required")
		}
		if x.To != models.DisplacedSystem && (x.SystemUID != nil || x.Token.Present) {
			return validationErr("displaced.systemUid/lastUpdateTime only apply to SYSTEM")
		}
	}
	return nil
}

// source checks the client's expected holder against the item's live holder.
func (p *placementPlanner) source(item *placementItemState, req *models.PlacementSource) (*placementSystemState, error) {
	if len(item.Holders) == 0 {
		if req != nil {
			return nil, placementConflict(conflictItemMoved, "item %s is not in system %s", item.UID, req.SystemUID)
		}
		return nil, nil
	}
	if req == nil || req.SystemUID != item.Holders[0] {
		return nil, placementConflict(conflictItemMoved, "item %s was moved", item.UID)
	}
	sys, err := p.liveSystem(req.SystemUID)
	if err != nil {
		return nil, err
	}
	if err := checkToken(sys, req.Token); err != nil {
		return nil, err
	}
	p.plan.tokenSystems[sys.UID] = sys
	p.touch(sys)
	return sys, nil
}

// destination resolves the target of the moved item and returns the item it currently holds.
func (p *placementPlanner) destination(item *placementItemState, source *placementSystemState, d models.PlacementDestination) (placementTarget, string, error) {
	switch {
	case d.Container != nil:
		if source != nil && source.ParentContainer != nil && *source.ParentContainer == *d.Container {
			return placementTarget{}, "", validationErr("item is already in %s", *d.Container)
		}
		created, err := p.containerSubsystem(item, *d.Container)
		return placementTarget{created: created}, "", err
	case d.NewSystem != nil:
		created, err := p.newSystem(item, d.NewSystem)
		return placementTarget{created: created}, "", err
	}
	sys, err := p.liveSystem(*d.SystemUID)
	if err != nil {
		return placementTarget{}, "", err
	}
	if source != nil && sys.UID == source.UID {
		return placementTarget{}, "", validationErr("destination is the item's current system")
	}
	if sys.Container != nil {
		return placementTarget{}, "", placementConflict(conflictContainer, "system %s is the %s container and cannot hold an item directly", sys.UID, *sys.Container)
	}
	if err := checkToken(sys, d.Token); err != nil {
		return placementTarget{}, "", err
	}
	if len(sys.ItemUIDs) > 1 {
		return placementTarget{}, "", placementConflict(conflictDestinationOccupied, "system %s holds %d items", sys.UID, len(sys.ItemUIDs))
	}
	p.plan.tokenSystems[sys.UID] = sys
	p.touch(sys)
	occupant := ""
	if len(sys.ItemUIDs) == 1 {
		occupant = sys.ItemUIDs[0]
	}
	return placementTarget{existing: sys}, occupant, nil
}

func (p *placementPlanner) checkOccupant(occupant string, displaced *models.PlacementDisplaced) error {
	if occupant == "" {
		if displaced != nil {
			return placementConflict(conflictItemMoved, "item %s is no longer in the destination", displaced.ExpectedItemUID)
		}
		return nil
	}
	if displaced == nil || displaced.ExpectedItemUID != occupant {
		return placementConflict(conflictDestinationOccupied, "destination holds item %s", occupant)
	}
	return nil
}

func itemDisplayName(item *placementItemState) string {
	if item.CatalogueName != nil && strings.TrimSpace(*item.CatalogueName) != "" {
		return *item.CatalogueName
	}
	if strings.TrimSpace(item.Name) != "" {
		return item.Name
	}
	return "Item"
}

// containerSubsystemName is "<catalogue name> · EUN <eun>".
func containerSubsystemName(item *placementItemState) string {
	name := itemDisplayName(item)
	if item.EUN != nil && *item.EUN != "" {
		return name + " · EUN " + *item.EUN
	}
	return name
}

func (p *placementPlanner) containerSubsystem(item *placementItemState, purpose string) (*plannedSystem, error) {
	uid, err := p.r.containerUID(purpose)
	if err != nil {
		return nil, err
	}
	if uid == nil {
		return nil, ErrContainerNotConfigured
	}
	container, err := p.liveSystem(*uid)
	if err != nil {
		if errors.Is(err, helpers.ERR_NOT_FOUND) {
			return nil, ErrContainerNotConfigured
		}
		return nil, err
	}
	level := containerChildLevel(purpose)
	if !isAllowedChildLevel(container.SystemLevel, level) {
		return nil, fmt.Errorf("%w: the %s container level does not allow %s subsystems", ErrContainerNotConfigured, purpose, level)
	}
	purposeCopy := purpose
	created := &plannedSystem{
		uid: p.newUID(), name: containerSubsystemName(item), level: level, parent: container,
		container: &purposeCopy, responsible: container.Responsible, location: container.Location, zone: container.Zone,
		forItem: item.UID,
	}
	p.addCreated(created)
	return created, nil
}

// firstAllowedChildLevel is the default level of a new system under parentLevel.
func firstAllowedChildLevel(parentLevel *string) (string, error) {
	if parentLevel == nil {
		return containerSubsystemLevel, nil
	}
	allowed, known := allowedChildLevels[*parentLevel]
	if !known {
		return containerSubsystemLevel, nil
	}
	if len(allowed) == 0 {
		return "", validationErr("no system can be created under a %s system", *parentLevel)
	}
	return allowed[0], nil
}

func (p *placementPlanner) newSystem(item *placementItemState, ns *models.PlacementNewSystem) (*plannedSystem, error) {
	parent, err := p.liveSystem(ns.ParentUID)
	if err != nil {
		return nil, err
	}
	if parent.Container != nil {
		return nil, placementConflict(conflictContainer, "use destination.container to put an item into %s", *parent.Container)
	}
	level, err := firstAllowedChildLevel(parent.SystemLevel)
	if err != nil {
		return nil, err
	}
	if ns.SystemLevel != nil {
		level = *ns.SystemLevel
		if _, ok := systemLevels[level]; !ok {
			return nil, validationErr("invalid systemLevel: %s", level)
		}
		if !isAllowedChildLevel(parent.SystemLevel, level) {
			return nil, validationErr("systemLevel %s is not allowed under %s", level, *parent.SystemLevel)
		}
	}
	name := itemDisplayName(item)
	if ns.Name != nil && strings.TrimSpace(*ns.Name) != "" {
		name = strings.TrimSpace(*ns.Name)
	}
	location := parent.Location
	if ns.Location != nil {
		location = nil
		if ns.Location.Value != nil {
			if location, err = p.ref(specLocation, ns.Location.Value.UID); err != nil {
				return nil, err
			}
		}
	}
	created := &plannedSystem{
		uid: p.newUID(), name: name, level: level, parent: parent,
		responsible: parent.Responsible, location: location, zone: parent.Zone, forItem: item.UID,
	}
	p.addCreated(created)
	return created, nil
}

func (p *placementPlanner) addCreated(created *plannedSystem) {
	p.plan.created = append(p.plan.created, created)
	p.touch(created.parent)
}

func (p *placementPlanner) ref(spec codebookRelSpec, uid string) (*models.CodebookRef, error) {
	ref, err := p.r.resolveRef(spec, uid)
	if err != nil {
		return nil, err
	}
	if ref == nil {
		return nil, validationErr("unknown %s uid: %s", spec.field, uid)
	}
	return ref, nil
}

// itemFields diffs the optional usage/condition change into an item plan (nil when unchanged).
func (p *placementPlanner) itemFields(item *placementItemState, f *models.PlacementItemFields) (*patchPlan, error) {
	if f == nil {
		return nil, nil
	}
	plan := newPatchPlan()
	diff := func(spec codebookRelSpec, patch *models.Optional[models.UIDRef], current *models.CodebookRef) error {
		if patch == nil {
			return nil
		}
		var next *models.CodebookRef
		uids := []string{}
		if patch.Value != nil {
			ref, err := p.ref(spec, patch.Value.UID)
			if err != nil {
				return err
			}
			next, uids = ref, []string{ref.UID}
		}
		before := len(plan.changes)
		plan.changes = helpers.AppendIfChanged(plan.changes, spec.field, helpers.ChangeTypeCodebook, current, next)
		if len(plan.changes) > before {
			plan.relations = append(plan.relations, relationPatch{relType: spec.relType, label: spec.label, uids: uids})
		}
		return nil
	}
	if err := diff(specItemUsage, f.ItemUsage, item.ItemUsage); err != nil {
		return nil, err
	}
	if err := diff(specConditionStatus, f.ConditionStatus, item.ConditionStatus); err != nil {
		return nil, err
	}
	if plan.isEmpty() {
		return nil, nil
	}
	return plan, nil
}

// displaced plans where the destination's current item goes; reports whether it goes back
// into the moved item's source (which then does not become empty).
func (p *placementPlanner) displaced(occupant string, source, dest *placementSystemState, req *models.PlacementDisplaced) (bool, error) {
	item, err := p.loadItem(occupant)
	if err != nil {
		return false, err
	}
	var target placementTarget
	intoSource := false
	switch req.To {
	case models.DisplacedSwap:
		if source == nil {
			return false, validationErr("SWAP needs a source system")
		}
		if source.Container != nil {
			return false, errContainerHoldsItem(source)
		}
		target, intoSource = placementTarget{existing: source}, true
	case models.DisplacedStock, models.DisplacedTrash:
		created, err := p.containerSubsystem(item, req.To)
		if err != nil {
			return false, err
		}
		target = placementTarget{created: created}
	case models.DisplacedSystem:
		if target, intoSource, err = p.displacedSystem(*req.SystemUID, source, dest, req.Token); err != nil {
			return false, err
		}
	}
	fields, err := p.itemFields(item, req.Item)
	if err != nil {
		return false, err
	}
	p.plan.moves = append(p.plan.moves, plannedMove{item: item, from: dest, to: target, operation: models.PlacementOperationDisplaced, fields: fields})
	p.plan.lockItems = append(p.plan.lockItems, item.UID)
	return intoSource, nil
}

func (p *placementPlanner) displacedSystem(uid string, source, dest *placementSystemState, tok models.PatchToken) (placementTarget, bool, error) {
	if uid == dest.UID {
		return placementTarget{}, false, validationErr("displaced.systemUid is the destination")
	}
	if source != nil && uid == source.UID {
		if source.Container != nil {
			return placementTarget{}, false, errContainerHoldsItem(source)
		}
		if err := checkToken(source, tok); err != nil {
			return placementTarget{}, false, err
		}
		return placementTarget{existing: source}, true, nil
	}
	sys, err := p.liveSystem(uid)
	if err != nil {
		return placementTarget{}, false, err
	}
	if sys.Container != nil {
		return placementTarget{}, false, placementConflict(conflictContainer, "system %s is the %s container and cannot hold an item directly", sys.UID, *sys.Container)
	}
	if err := checkToken(sys, tok); err != nil {
		return placementTarget{}, false, err
	}
	if len(sys.ItemUIDs) > 0 {
		return placementTarget{}, false, placementConflict(conflictDestinationOccupied, "system %s already holds an item", sys.UID)
	}
	p.plan.tokenSystems[sys.UID] = sys
	p.touch(sys)
	return placementTarget{existing: sys}, false, nil
}

func errContainerHoldsItem(sys *placementSystemState) error {
	return placementConflict(conflictContainer, "system %s is the %s container and cannot hold an item directly", sys.UID, *sys.Container)
}

// sourceHasChildren counts live children plus systems this plan creates under the source.
func (p *placementPlanner) sourceHasChildren(source *placementSystemState) bool {
	if source.HasLiveChildren {
		return true
	}
	for _, c := range p.plan.created {
		if c.parent.UID == source.UID {
			return true
		}
	}
	return false
}

// sourceAfterwards plans the optional delete of the emptied source; an emptied per-item
// container subsystem created by the placement API (containerHolder) is always deleted.
func (p *placementPlanner) sourceAfterwards(source *placementSystemState, req *models.PlacementSource, refilled bool) error {
	if req.AfterMove == models.AfterMoveDelete {
		if refilled {
			return validationErr("the source receives the displaced item and cannot be deleted")
		}
		if source.Container != nil {
			return placementConflict(conflictContainer, "system %s is the %s container", source.UID, *source.Container)
		}
		if p.sourceHasChildren(source) {
			return placementConflict(conflictHasChildren, "system %s has subsystems", source.UID)
		}
		p.plan.deletes = append(p.plan.deletes, plannedDelete{system: source, reason: models.PlacementDeleteAfterMove})
		return nil
	}
	if !refilled && source.ParentContainer != nil && source.ContainerHolder && !p.sourceHasChildren(source) {
		p.plan.deletes = append(p.plan.deletes, plannedDelete{system: source, reason: models.PlacementDeleteContainerEmptied})
	}
	return nil
}

// releaseSpares drops every IS_SPARE_FOR of the system the moved item leaves.
func (p *placementPlanner) releaseSpares(source *placementSystemState) {
	for _, covered := range source.SpareFor {
		p.plan.releases = append(p.plan.releases, plannedSpareRelease{spare: source, covered: covered})
		if _, known := p.plan.touched[covered.UID]; !known {
			p.touch(&placementSystemState{UID: covered.UID, Name: covered.Name, SystemCode: covered.SystemCode})
		}
	}
}

func (p *placementPlanner) resolveOutside() error {
	for uid := range p.plan.touched {
		outside, err := p.r.outside(uid)
		if err != nil {
			return err
		}
		p.plan.outsideByUID[uid] = outside
	}
	for _, c := range p.plan.created {
		c.outside = p.plan.outsideByUID[c.parent.UID]
	}
	return nil
}
