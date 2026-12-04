package systemsService

import (
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"panda/apigateway/helpers"
	"panda/apigateway/services/systems-service/models"

	"github.com/labstack/echo/v4"
)

const (
	physicalItemsDefaultPageSize = 50
	physicalItemsMaxPageSize     = 500
)

func parsePositiveInt(q url.Values, key string, fallback int) (int, error) {
	raw := strings.TrimSpace(q.Get(key))
	if raw == "" {
		return fallback, nil
	}
	v, err := strconv.Atoi(raw)
	if err != nil || v < 1 {
		return 0, fmt.Errorf("invalid %s", key)
	}
	return v, nil
}

func optionalParam(q url.Values, key string) *string {
	v := strings.TrimSpace(q.Get(key))
	if v == "" {
		return nil
	}
	return &v
}

// parsePhysicalItemsQuery parses GET /v1/physical-items query params.
func parsePhysicalItemsQuery(q url.Values) (models.PhysicalItemSearch, *helpers.Pagination, error) {
	filter := models.PhysicalItemSearch{
		Search:    strings.TrimSpace(q.Get("search")),
		SpareFor:  optionalParam(q, "spareFor"),
		Container: optionalParam(q, "container"),
	}
	if c := filter.Container; c != nil && *c != models.ContainerStock && *c != models.ContainerTrash {
		return filter, nil, fmt.Errorf("invalid container: %s", *c)
	}
	if raw := strings.TrimSpace(q.Get("includeUndelivered")); raw != "" {
		v, err := strconv.ParseBool(raw)
		if err != nil {
			return filter, nil, fmt.Errorf("invalid includeUndelivered")
		}
		filter.IncludeUndelivered = v
	}
	pageNo, err := parsePositiveInt(q, "page", 1)
	if err != nil {
		return filter, nil, err
	}
	pageSize, err := parsePositiveInt(q, "pageSize", physicalItemsDefaultPageSize)
	if err != nil {
		return filter, nil, err
	}
	if pageSize > physicalItemsMaxPageSize {
		pageSize = physicalItemsMaxPageSize
	}
	return filter, &helpers.Pagination{Page: pageNo, PageSize: pageSize}, nil
}

// SearchPhysicalItems godoc
// @Summary Search physical items
// @Description Facility-scoped item picker search, sorted by EUN. Items whose order line is not delivered are hidden unless includeUndelivered=true.
// @Tags Systems
// @Produce json
// @Security BearerAuth
// @Param search query string false "EUN, serial number, catalogue number, catalogue or item name (case-insensitive contains)"
// @Param spareFor query string false "Only items whose holder IS_SPARE_FOR this system uid"
// @Param container query string false "Only items in the facility container" Enums(STOCK, TRASH)
// @Param includeUndelivered query bool false "Include undelivered order-line items (default false)"
// @Param page query int false "Page (default 1)"
// @Param pageSize query int false "Page size (default 50, max 500)"
// @Success 200 {object} helpers.PaginationResult[models.PhysicalItemSearchRow]
// @Failure 400 "Bad request"
// @Failure 500 "Internal server error"
// @Router /v1/physical-items [get]
func (h *SystemsHandlers) SearchPhysicalItems() echo.HandlerFunc {
	return func(c echo.Context) error {
		filter, pagination, err := parsePhysicalItemsQuery(c.QueryParams())
		if err != nil {
			return helpers.BadRequest(err.Error())
		}
		result, err := h.systemsService.SearchPhysicalItems(c.Get("facilityCode").(string), filter, pagination)
		if err != nil {
			return patchErrorResponse(c, err, "SearchPhysicalItems")
		}
		return c.JSON(http.StatusOK, result)
	}
}
