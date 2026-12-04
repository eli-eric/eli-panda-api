package systemsService

import (
	"errors"
	"net/http"
	"strconv"
	"strings"

	"panda/apigateway/helpers"
	"panda/apigateway/services/systems-service/models"

	"github.com/labstack/echo/v4"
)

// placementErrorResponse extends the PATCH-family mapping with the placement conflicts.
func placementErrorResponse(c echo.Context, err error) error {
	var conflict *PlacementConflictError
	switch {
	case errors.As(err, &conflict):
		return c.JSON(http.StatusConflict, models.ConflictResponse{Code: conflict.Code, Message: conflict.Msg})
	case errors.Is(err, ErrContainerNotConfigured):
		return c.JSON(http.StatusUnprocessableEntity, models.ConflictResponse{Code: "CONTAINER_NOT_CONFIGURED", Message: err.Error()})
	}
	return patchErrorResponse(c, err, "PlacePhysicalItem")
}

// PlacePhysicalItem godoc
// @Summary Place a physical item (move / replace / add)
// @Description One command for every item placement. Body: source {systemUid, lastUpdateTime?, afterMove: KEEP|DELETE} (null only for an item without a holder); destination: exactly one of {systemUid, lastUpdateTime?} | {newSystem: {parentUid, name?, systemLevel?, location?}} (inherits responsible/location/zone from the parent like POST /v1/systems; default name = catalogue name, default level = first allowed under the parent) | {container: STOCK|TRASH} (creates "<catalogue name> · EUN <eun>" under the facility container: SUBSYSTEMS_AND_PARTS in Stock, TRASH in Trash; marked containerHolder=true); item {itemUsage?, conditionStatus?}; displaced {expectedItemUid, to: SWAP|STOCK|TRASH|SYSTEM, systemUid?, lastUpdateTime?, item?} required iff the destination holds an item. An existing destination is never modified. displaced is only allowed with an existing destination system. An emptied per-item container subsystem (containerHolder) is soft-deleted; a source holding IS_SPARE_FOR loses all its spare links (audited both sides, coverage recalculated). Every touched system gets a WAS_UPDATED_BY entry with a physicalItem ChangeEntry (item + counterpart system) sharing operationId. dryRun=true returns the same plan without writing.
// @Tags Systems
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param uid path string true "Physical item UID"
// @Param dryRun query bool false "Plan only, no writes"
// @Param body body object true "Placement command"
// @Success 200 {object} models.PlacementPlan
// @Failure 400 "Validation error"
// @Failure 404 "Item or system not found (or of another facility)"
// @Failure 409 {object} models.ConflictResponse "STALE | ITEM_MOVED | DESTINATION_OCCUPIED | HAS_CHILDREN | CONTAINER"
// @Failure 422 {object} models.ConflictResponse "CONTAINER_NOT_CONFIGURED (also when the container level does not allow its per-item subsystem level)"
// @Failure 500 "Internal server error"
// @Router /v1/physical-item/{uid}/placement [post]
func (h *SystemsHandlers) PlacePhysicalItem() echo.HandlerFunc {
	return func(c echo.Context) error {
		dryRun := false
		if raw := strings.TrimSpace(c.QueryParam("dryRun")); raw != "" {
			v, err := strconv.ParseBool(raw)
			if err != nil {
				return helpers.BadRequest("invalid dryRun")
			}
			dryRun = v
		}
		raw, err := readRawJSONBody(c)
		if err != nil {
			return helpers.BadRequest(err.Error())
		}
		req, err := parsePlacementPayload(raw)
		if err != nil {
			return helpers.BadRequest(err.Error())
		}
		plan, err := h.systemsService.PlacePhysicalItem(c.Param("uid"), c.Get("facilityCode").(string), c.Get("userUID").(string), req, dryRun)
		if err != nil {
			return placementErrorResponse(c, err)
		}
		return c.JSON(http.StatusOK, plan)
	}
}
