package systemsService

import (
	"encoding/json"
	"net/http"

	"panda/apigateway/helpers"
	"panda/apigateway/services/systems-service/models"

	"github.com/labstack/echo/v4"
)

var setDefaultSystemsAllowedKeys = map[string]struct{}{"stock": {}, "trash": {}}

func parseSetDefaultSystemsPayload(raw map[string]json.RawMessage) (*models.SetDefaultSystemsRequest, error) {
	if err := rejectUnknownKeys(raw, setDefaultSystemsAllowedKeys); err != nil {
		return nil, err
	}
	req := &models.SetDefaultSystemsRequest{}
	var err error
	if req.Stock, err = parseOptionalRef(raw, "stock"); err != nil {
		return nil, err
	}
	if req.Trash, err = parseOptionalRef(raw, "trash"); err != nil {
		return nil, err
	}
	return req, nil
}

// GetFacilityDefaultSystems godoc
// @Summary Get the facility's Stock/Trash containers
// @Description The systems configured as the caller facility's Stock and Trash containers (null = not configured).
// @Tags Systems
// @Produce json
// @Security BearerAuth
// @Success 200 {object} models.FacilityDefaultSystems
// @Failure 500 "Internal server error"
// @Router /v1/facility/default-systems [get]
func (h *SystemsHandlers) GetFacilityDefaultSystems() echo.HandlerFunc {
	return func(c echo.Context) error {
		result, err := h.systemsService.GetFacilityDefaultSystems(c.Get("facilityCode").(string))
		if err != nil {
			return patchErrorResponse(c, err, "GetFacilityDefaultSystems")
		}
		return c.JSON(http.StatusOK, result)
	}
}

// SetFacilityDefaultSystems godoc
// @Summary Set the facility's Stock/Trash containers
// @Description Body {stock: {uid}|null, trash: {uid}|null}; absent key = unchanged, null = clear. A container must belong to the caller's facility, not be deleted, not hold an item directly, and stock != trash (400). The container level must allow its per-item subsystems as children: Stock -> SUBSYSTEMS_AND_PARTS (KEY_SYSTEMS or SUBSYSTEMS_AND_PARTS), Trash -> TRASH (TECHNOLOGY_UNIT, KEY_SYSTEMS or SUBSYSTEMS_AND_PARTS); 400 otherwise. Audited on the Facility.
// @Tags Systems
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param body body object true "{stock, trash}"
// @Success 200 {object} models.FacilityDefaultSystems
// @Failure 400 "Bad request"
// @Failure 500 "Internal server error"
// @Router /v1/facility/default-systems [put]
func (h *SystemsHandlers) SetFacilityDefaultSystems() echo.HandlerFunc {
	return func(c echo.Context) error {
		raw, err := readRawJSONBody(c)
		if err != nil {
			return helpers.BadRequest(err.Error())
		}
		req, err := parseSetDefaultSystemsPayload(raw)
		if err != nil {
			return helpers.BadRequest(err.Error())
		}
		result, err := h.systemsService.SetFacilityDefaultSystems(c.Get("facilityCode").(string), c.Get("userUID").(string), req)
		if err != nil {
			return patchErrorResponse(c, err, "SetFacilityDefaultSystems")
		}
		return c.JSON(http.StatusOK, result)
	}
}
