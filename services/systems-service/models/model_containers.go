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
