package models

// Container purposes of (:Facility)-[:HAS_DEFAULT_SYSTEM {purpose}]->(:System).
const (
	ContainerStock = "STOCK"
	ContainerTrash = "TRASH"
)

// SystemRef is a compact system reference.
type SystemRef struct {
	UID        string  `json:"uid"`
	Name       string  `json:"name"`
	SystemCode *string `json:"systemCode"`
}

// FacilityDefaultSystems is the body of GET/PUT /v1/facility/default-systems.
type FacilityDefaultSystems struct {
	Stock *SystemRef `json:"stock"`
	Trash *SystemRef `json:"trash"`
}

// SetDefaultSystemsRequest is the parsed PUT body: nil = key absent (unchanged),
// Value nil = explicit null (clear).
type SetDefaultSystemsRequest struct {
	Stock *Optional[UIDRef]
	Trash *Optional[UIDRef]
}

// PhysicalItemSearch are the filters of GET /v1/physical-items.
type PhysicalItemSearch struct {
	// Search matches EUN, serial number, catalogue number, catalogue name or item name (case-insensitive).
	Search string
	// SpareFor keeps items whose holder IS_SPARE_FOR this system.
	SpareFor *string
	// Container keeps items in the facility's STOCK | TRASH container.
	Container *string
	// IncludeUndelivered also returns items whose order line is not delivered.
	IncludeUndelivered bool
}

type PhysicalItemCatalogueRef struct {
	UID             string  `json:"uid"`
	Name            string  `json:"name"`
	CatalogueNumber *string `json:"catalogueNumber"`
}

type PhysicalItemHolder struct {
	UID        string                 `json:"uid"`
	Name       string                 `json:"name"`
	SystemCode *string                `json:"systemCode"`
	ParentPath []SystemSimpleResponse `json:"parentPath"`
}

// PhysicalItemSearchRow is one row of GET /v1/physical-items.
type PhysicalItemSearchRow struct {
	UID             string                    `json:"uid"`
	Name            string                    `json:"name"`
	EUN             *string                   `json:"eun"`
	SerialNumber    *string                   `json:"serialNumber"`
	CatalogueItem   *PhysicalItemCatalogueRef `json:"catalogueItem"`
	ItemUsage       *CodebookRef              `json:"itemUsage"`
	ConditionStatus *CodebookRef              `json:"conditionStatus"`
	IsDelivered     bool                      `json:"isDelivered"`
	// Holder is the live system holding the item (null for a legacy unplaced item).
	Holder *PhysicalItemHolder `json:"holder"`
	// InContainer is STOCK | TRASH when the holder is (in) a facility container.
	InContainer *string `json:"inContainer"`
}
