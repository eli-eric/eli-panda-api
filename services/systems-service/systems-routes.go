package systemsService

import (
	"github.com/labstack/echo/v4"

	m "panda/apigateway/middlewares"
	"panda/apigateway/shared"
)

func MapSystemsRoutes(e *echo.Echo, h ISystemsHandlers, jwtMiddleware echo.MiddlewareFunc) {

	// get systems with search and pagination
	e.GET("/v1/systems", m.Authorization(h.GetSystemsWithSearchAndPagination(), shared.ROLE_SYSTEMS_VIEW), jwtMiddleware)

	// systems hierarchy explorer
	// hierarchy tree contains only systems that have subsystems
	e.GET("/v1/systems/hierarchy", m.Authorization(h.GetSystemsHierarchy(), shared.ROLE_SYSTEMS_VIEW), jwtMiddleware)
	// leaf systems (systems without subsystems) recursively under the given parent
	e.GET("/v1/system/:uid/leaves", m.Authorization(h.GetSystemLeavesByParentUID(), shared.ROLE_SYSTEMS_VIEW), jwtMiddleware)
	e.GET("/v1/system/:uid/leaves/count", m.Authorization(h.GetSystemLeavesByParentUIDCount(), shared.ROLE_SYSTEMS_VIEW), jwtMiddleware)

	// control systems - simplified systems view (only systems with systemCode)
	e.GET("/v1/systems/system-codes", m.Authorization(h.GetSystemsForControlsSystems(), shared.ROLE_CONTROL_SYSTEMS_VIEW), jwtMiddleware)
	e.GET("/v1/systems/system-codes/preview", m.Authorization(h.GetNewSystemCodesPreview(), shared.ROLE_CONTROL_SYSTEMS_VIEW), jwtMiddleware)
	e.POST("/v1/systems/system-codes", m.Authorization(h.SaveNewSystemCodes(), shared.ROLE_CONTROL_SYSTEMS_EDIT), jwtMiddleware)
	// get all subsystems for given parent system spec. by parentUID
	// if no parentUID is presented then get all root systems
	e.GET("/v1/system/:parentUID/subsystems", m.Authorization(h.GetSubSystemsByParentUID(), shared.ROLE_SYSTEMS_VIEW), jwtMiddleware)

	//get system image - base64string
	e.GET("/v1/system/:uid/image", m.Authorization(h.GetSystemImageByUid(), shared.ROLE_SYSTEMS_VIEW), jwtMiddleware)

	// create system (root, or child via parentUid) - audited
	e.POST("/v1/systems", m.Authorization(h.CreateSystem(), shared.ROLE_SYSTEMS_EDIT, shared.ROLE_ADMIN), jwtMiddleware)
	// Deprecated: legacy create, use POST /v1/systems
	e.POST("/v1/system", m.Authorization(h.CreateNewSystem(), shared.ROLE_SYSTEMS_EDIT, shared.ROLE_ADMIN), jwtMiddleware)
	e.POST("/v1/system/jira-import", m.Authorization(h.CreateNewSystemFromJira(), shared.ROLE_SYSTEMS_EDIT, shared.ROLE_ADMIN), jwtMiddleware)
	// get system detail by uid
	e.GET("/v1/system/:uid", m.Authorization(h.GetSystemDetail(), shared.ROLE_SYSTEMS_VIEW), jwtMiddleware)
	// get system spare parts detail by uid
	e.GET("/v1/system/:uid/spare-parts-detail", m.Authorization(h.GetSystemSparePartsDetail(), shared.ROLE_SYSTEMS_VIEW), jwtMiddleware)
	// can the current user edit this system (responsibility bubbles up HAS_SUBSYSTEM) - view-gated so viewers can pre-check
	e.GET("/v1/system/:uid/can-edit", m.Authorization(h.CanEditSystem(), shared.ROLE_SYSTEMS_VIEW, shared.ROLE_SYSTEMS_EDIT, shared.ROLE_ADMIN), jwtMiddleware)
	// partial update of a system / its physical item (audited, optimistic-concurrency token)
	e.PATCH("/v1/system/:uid", m.Authorization(h.PatchSystem(), shared.ROLE_SYSTEMS_EDIT, shared.ROLE_ADMIN), jwtMiddleware)
	e.PATCH("/v1/system/:uid/physical-item", m.Authorization(h.PatchSystemPhysicalItem(), shared.ROLE_SYSTEMS_EDIT, shared.ROLE_ADMIN), jwtMiddleware)
	// create a child system (inherits responsible/location/zone from the parent)
	e.POST("/v1/system/:uid/subsystems", m.Authorization(h.CreateSubsystem(), shared.ROLE_SYSTEMS_EDIT, shared.ROLE_ADMIN), jwtMiddleware)
	// generate + save system code atomically
	e.POST("/v1/system/:uid/system-code", m.Authorization(h.GenerateSystemCode(), shared.ROLE_SYSTEMS_EDIT, shared.ROLE_ADMIN), jwtMiddleware)
	// spare parts of a system (both directions, with coverage)
	e.GET("/v1/system/:uid/spare-parts", m.Authorization(h.GetSystemSpareParts(), shared.ROLE_SYSTEMS_VIEW), jwtMiddleware)
	e.DELETE("/v1/system/:uid", m.Authorization(h.DeleteSystemRecursive(), shared.ROLE_SYSTEMS_EDIT, shared.ROLE_ADMIN), jwtMiddleware)
	// Deprecated: legacy create alias (old UI bug), use POST /v1/systems
	e.POST("/v1/system/:xxx", m.Authorization(h.CreateNewSystem(), shared.ROLE_SYSTEMS_EDIT, shared.ROLE_ADMIN), jwtMiddleware)

	// get systems for relationship
	e.GET("/v1/systems/for-relationship", m.Authorization(h.GetSystemsForRelationship(), shared.ROLE_SYSTEMS_VIEW), jwtMiddleware)

	e.GET("/v1/system/:parentUID/subsystems/for-relationship", m.Authorization(h.GetSubSystemsByParentUID(), shared.ROLE_SYSTEMS_VIEW), jwtMiddleware)

	// get system relationships
	e.GET("/v1/system/:uid/graph", m.Authorization(h.GetSystemGraphByUid(), shared.ROLE_SYSTEMS_VIEW), jwtMiddleware)
	e.GET("/v1/system/:uid/relationships", m.Authorization(h.GetSystemRelationships(), shared.ROLE_SYSTEMS_VIEW), jwtMiddleware)

	// delete system relationship (uid)-[type]->(otherUid)
	e.DELETE("/v1/system/:uid/relationships/:type/:otherUid", m.Authorization(h.DeleteRelationship(), shared.ROLE_SYSTEMS_EDIT, shared.ROLE_ADMIN), jwtMiddleware)

	// create new system relationship (guarded only when creating a HAS_SUBSYSTEM edge)
	e.POST("/v1/system/relationship/:uid", m.Authorization(h.CreateNewSystemRelationship(), shared.ROLE_SYSTEMS_EDIT, shared.ROLE_ADMIN), jwtMiddleware)

	// batch create system relationships
	e.POST("/v1/system/relationships/batch", m.Authorization(h.CreateBatchRelationships(), shared.ROLE_SYSTEMS_EDIT), jwtMiddleware)

	e.GET("/v1/system/systemCode", m.Authorization(h.GetSystemCode(), shared.ROLE_SYSTEMS_VIEW), jwtMiddleware)

	e.GET("/v1/physical-item/:uid/properties", m.Authorization(h.GetPhysicalItemProperties(), shared.ROLE_SYSTEMS_VIEW, shared.ROLE_CATALOGUE_VIEW, shared.ROLE_ORDERS_VIEW), jwtMiddleware)

	e.GET("/v1/physical-item/:uid/catalogue-properties", m.Authorization(h.GetPhysicalItemCatalogueProperties(), shared.ROLE_SYSTEMS_VIEW, shared.ROLE_CATALOGUE_VIEW, shared.ROLE_ORDERS_VIEW), jwtMiddleware)

	e.GET("/v1/physical-item/:uid/orders", m.Authorization(h.GetPhysicalItemOrders(), shared.ROLE_SYSTEMS_VIEW, shared.ROLE_ORDERS_VIEW), jwtMiddleware)

	e.PUT("/v1/physical-item/:uid/properties", m.Authorization(h.UpdatePhysicalItemProperties(), shared.ROLE_SYSTEMS_EDIT, shared.ROLE_ADMIN), jwtMiddleware)

	e.GET("/v1/system/:uid/history", m.Authorization(h.GetSystemHistory(), shared.ROLE_SYSTEMS_VIEW), jwtMiddleware)

	e.GET("/v1/system/system-type-groups/tree", m.Authorization(h.GetSystemTypeGroupsTree(), shared.ROLE_SYSTEMS_VIEW), jwtMiddleware)

	e.GET("/v1/system/system-type-groups", m.Authorization(h.GetSystemTypeGroups(), shared.ROLE_SYSTEMS_VIEW), jwtMiddleware)

	e.POST("/v1/system/system-type-group", m.Authorization(h.CreateSystemTypeGroup(), shared.ROLE_SYSTEM_TYPES_EDIT), jwtMiddleware)

	e.PUT("/v1/system/system-type-group/:uid", m.Authorization(h.UpdateSystemTypeGroup(), shared.ROLE_SYSTEM_TYPES_EDIT), jwtMiddleware)

	e.DELETE("/v1/system/system-type-group/:uid", m.Authorization(h.DeleteSystemTypeGroup(), shared.ROLE_SYSTEM_TYPES_EDIT), jwtMiddleware)

	e.GET("/v1/system/system-type-group/:uid/system-types", m.Authorization(h.GetSystemTypesBySystemTypeGroup(), shared.ROLE_SYSTEMS_VIEW), jwtMiddleware)

	e.POST("/v1/system/system-type-group/:uid/system-type", m.Authorization(h.CreateSystemType(), shared.ROLE_SYSTEM_TYPES_EDIT), jwtMiddleware)

	e.PUT("/v1/system/system-type-group/:grpUid/system-type/:uid", m.Authorization(h.UpdateSystemType(), shared.ROLE_SYSTEM_TYPES_EDIT), jwtMiddleware)

	e.DELETE("/v1/system/system-type/:uid", m.Authorization(h.DeleteSystemType(), shared.ROLE_SYSTEM_TYPES_EDIT), jwtMiddleware)

	e.GET("/v1/system/by-eun/:eun", m.Authorization(h.GetSystemByEun(), shared.ROLE_SYSTEMS_VIEW), jwtMiddleware)

	e.GET("/v1/systems/export-to-csv", m.Authorization(h.GetSystemAsCsv(), shared.ROLE_SYSTEMS_VIEW), jwtMiddleware)

	// item-centric picker search (placement)
	e.GET("/v1/physical-items", m.Authorization(h.SearchPhysicalItems(), shared.ROLE_SYSTEMS_VIEW), jwtMiddleware)

	e.GET("/v1/physical-items/euns", m.Authorization(h.GetEuns(), shared.ROLE_SYSTEMS_VIEW), jwtMiddleware)

	// sync systems locations by eun
	e.POST("/v1/systems/sync-locations-by-eun", m.Authorization(h.SyncSystemLocationByEUNs(), shared.ROLE_SYSTEMS_EDIT), jwtMiddleware)

	// get all locations flat list
	e.GET("/v1/systems/locations-flat", m.Authorization(h.GetAllLocationsFlat(), shared.ROLE_SYSTEMS_VIEW), jwtMiddleware)

	// get all system types
	e.GET("/v1/systems/system-types", m.Authorization(h.GetAllSystemTypes(), shared.ROLE_SYSTEMS_VIEW), jwtMiddleware)

	// get all zones
	e.GET("/v1/systems/zones", m.Authorization(h.GetAllZones(), shared.ROLE_SYSTEMS_VIEW), jwtMiddleware)

	// create new system with system code
	e.POST("/v1/system/system-code", m.Authorization(h.CreateNewSystemCode(), shared.ROLE_SYSTEMS_EDIT), jwtMiddleware)

	// recalculate spare parts for system
	e.POST("/v1/systems/recalculate-spare-parts", m.Authorization(h.RecalculateSpareParts(), shared.ROLE_SYSTEMS_EDIT), jwtMiddleware)

	e.POST("/v1/systems/reload", m.Authorization(h.GetSystemsTreeByUids(), shared.ROLE_SYSTEMS_VIEW), jwtMiddleware)

	// single placement command (move / replace / add); ?dryRun=true plans without writing
	e.POST("/v1/physical-item/:uid/placement", m.Authorization(h.PlacePhysicalItem(), shared.ROLE_SYSTEMS_EDIT, shared.ROLE_ADMIN), jwtMiddleware)

	e.POST("/v1/physical-item/move", m.Authorization(h.MovePhysicalItem(), shared.ROLE_SYSTEMS_EDIT, shared.ROLE_ADMIN), jwtMiddleware)

	e.POST("/v1/physical-item/replace", m.Authorization(h.ReplacePhysicalItems(), shared.ROLE_SYSTEMS_EDIT, shared.ROLE_ADMIN), jwtMiddleware)

	e.POST("/v1/systems/move", m.Authorization(h.MoveSystems(), shared.ROLE_SYSTEMS_EDIT, shared.ROLE_ADMIN), jwtMiddleware)

	// copy system(s) under an existing destination parent system
	e.PUT("/v1/systems/copy", m.Authorization(h.CopySystem(), shared.ROLE_SYSTEMS_EDIT), jwtMiddleware)

	// per-facility Stock/Trash containers
	e.GET("/v1/facility/default-systems", m.Authorization(h.GetFacilityDefaultSystems(), shared.ROLE_SYSTEMS_VIEW), jwtMiddleware)
	e.PUT("/v1/facility/default-systems", m.Authorization(h.SetFacilityDefaultSystems(), shared.ROLE_ADMIN), jwtMiddleware)

	e.POST("/v1/system/:systemUid/assign-spare", m.Authorization(h.AssignSpareItem(), shared.ROLE_SYSTEMS_EDIT, shared.ROLE_ADMIN), jwtMiddleware)
}
