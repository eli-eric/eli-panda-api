package models

import "panda/apigateway/helpers"

// Placement command enums (POST /v1/physical-item/{uid}/placement).
const (
	AfterMoveKeep   = "KEEP"
	AfterMoveDelete = "DELETE"

	DisplacedSwap   = "SWAP"
	DisplacedStock  = "STOCK"
	DisplacedTrash  = "TRASH"
	DisplacedSystem = "SYSTEM"

	PlacementOperationMove      = "MOVE"
	PlacementOperationDisplaced = "DISPLACED"

	PlacementDeleteAfterMove        = "AFTER_MOVE"
	PlacementDeleteContainerEmptied = "CONTAINER_EMPTIED"
)

// PlacementItemFields are optional item field changes applied with the move.
type PlacementItemFields struct {
	ItemUsage       *Optional[UIDRef]
	ConditionStatus *Optional[UIDRef]
}

// PlacementSource is the expected current holder of the item.
type PlacementSource struct {
	SystemUID string
	Token     PatchToken
	AfterMove string
}

// PlacementNewSystem creates the destination under ParentUID (inherits like POST /v1/systems).
type PlacementNewSystem struct {
	ParentUID   string
	Name        *string
	SystemLevel *string
	Location    *Optional[UIDRef]
}

// PlacementDestination: exactly one of SystemUID, NewSystem, Container.
type PlacementDestination struct {
	SystemUID *string
	Token     PatchToken
	NewSystem *PlacementNewSystem
	Container *string
}

// PlacementDisplaced says where the item currently in the destination goes.
type PlacementDisplaced struct {
	ExpectedItemUID string
	To              string
	SystemUID       *string
	Token           PatchToken
	Item            *PlacementItemFields
}

// PlacementRequest is the parsed placement body. Source nil = the item has no live holder
// (legacy unplaced item).
type PlacementRequest struct {
	Source      *PlacementSource
	Destination PlacementDestination
	Item        *PlacementItemFields
	Displaced   *PlacementDisplaced
}

// PlacementSystemRef references an existing or planned system. UID is null for a system
// that a dry run would create (IsNew). Container is STOCK | TRASH when the system is a
// facility container or sits directly in one.
type PlacementSystemRef struct {
	UID        *string `json:"uid"`
	Name       string  `json:"name"`
	SystemCode *string `json:"systemCode"`
	Container  *string `json:"container"`
	IsNew      bool    `json:"isNew"`
}

type PlacementItemRef struct {
	UID           string  `json:"uid"`
	EUN           *string `json:"eun"`
	CatalogueName *string `json:"catalogueName"`
	// Name / SerialNumber let clients label items that have no EUN or catalogue item.
	Name         *string `json:"name"`
	SerialNumber *string `json:"serialNumber"`
}

type PlacementMove struct {
	Item      PlacementItemRef    `json:"item"`
	From      *PlacementSystemRef `json:"from"`
	To        PlacementSystemRef  `json:"to"`
	Operation string              `json:"operation"`
}

type PlacementCreatedSystem struct {
	System      PlacementSystemRef `json:"system"`
	Parent      PlacementSystemRef `json:"parent"`
	SystemLevel string             `json:"systemLevel"`
	Responsible *CodebookRef       `json:"responsible"`
	Location    *CodebookRef       `json:"location"`
	Zone        *CodebookRef       `json:"zone"`
	ForItemUID  string             `json:"forItemUid"`
}

type PlacementDeletedSystem struct {
	System PlacementSystemRef `json:"system"`
	Reason string             `json:"reason"`
}

type PlacementSpareLink struct {
	SpareSystem   PlacementSystemRef `json:"spareSystem"`
	CoveredSystem PlacementSystemRef `json:"coveredSystem"`
}

type PlacementItemChange struct {
	Item    PlacementItemRef      `json:"item"`
	Changes []helpers.ChangeEntry `json:"changes"`
}

type PlacementTouchedSystem struct {
	PlacementSystemRef
	OutsideResponsibility bool `json:"outsideResponsibility"`
}

// PlacementPlan is the response of the placement command; a dry run returns the same plan
// without writing (created systems then have uid null).
type PlacementPlan struct {
	DryRun                bool                     `json:"dryRun"`
	OperationID           *string                  `json:"operationId"`
	Moves                 []PlacementMove          `json:"moves"`
	CreatedSystems        []PlacementCreatedSystem `json:"createdSystems"`
	DeletedSystems        []PlacementDeletedSystem `json:"deletedSystems"`
	ReleasedSpareLinks    []PlacementSpareLink     `json:"releasedSpareLinks"`
	ItemChanges           []PlacementItemChange    `json:"itemChanges"`
	TouchedSystems        []PlacementTouchedSystem `json:"touchedSystems"`
	OutsideResponsibility []PlacementSystemRef     `json:"outsideResponsibility"`
}

// PlacementCounterpart is the other end of an item move recorded in system history.
type PlacementCounterpart struct {
	UID        string  `json:"uid"`
	Name       string  `json:"name"`
	SystemCode *string `json:"systemCode"`
	Container  *string `json:"container"`
}

// PlacementChangeValue is the oldValue (OUT) / newValue (IN) of a "physicalItem" ChangeEntry.
type PlacementChangeValue struct {
	UID           string                `json:"uid"`
	EUN           *string               `json:"eun"`
	CatalogueName *string               `json:"catalogueName"`
	Name          *string               `json:"name"`
	SerialNumber  *string               `json:"serialNumber"`
	Direction     string                `json:"direction"`
	Operation     string                `json:"operation"`
	Counterpart   *PlacementCounterpart `json:"counterpart"`
}
