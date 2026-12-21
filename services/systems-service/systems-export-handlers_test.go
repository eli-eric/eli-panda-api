package systemsService

import (
	"encoding/csv"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"panda/apigateway/helpers"
	"panda/apigateway/services/systems-service/models"

	"github.com/labstack/echo/v4"
	"github.com/stretchr/testify/assert"
)

// fakeSystemsExportService overrides only the list method used by the CSV export.
type fakeSystemsExportService struct {
	ISystemsService
	systems    []models.System
	lastSearch string
}

func (f *fakeSystemsExportService) GetSystemsWithSearchAndPagination(search string, facilityCode string, pagination *helpers.Pagination, sorting *[]helpers.Sorting, filering *[]helpers.ColumnFilter) (helpers.PaginationResult[models.System], error) {
	f.lastSearch = search
	return helpers.PaginationResult[models.System]{Data: f.systems, TotalCount: int64(len(f.systems))}, nil
}

func TestGetSystemAsCsv_UsesSharedExcelFriendlyFormat(t *testing.T) {
	svc := &fakeSystemsExportService{systems: []models.System{{UID: "s-1", Name: "=cmd|calc"}}}
	h := &SystemsHandlers{systemsService: svc}

	e := echo.New()
	rec := httptest.NewRecorder()
	c := e.NewContext(httptest.NewRequest(http.MethodGet, "/v1/systems/export-to-csv?search=laser", nil), rec)
	c.Set("facilityCode", "B")

	assert.NoError(t, h.GetSystemAsCsv()(c))

	assert.Equal(t, http.StatusOK, rec.Code)
	assert.Equal(t, "laser", svc.lastSearch)
	assert.Contains(t, rec.Header().Get(echo.HeaderContentDisposition), "systems-")
	assert.True(t, strings.HasPrefix(rec.Body.String(), "\uFEFF"), "CSV must start with UTF-8 BOM for Excel")

	rows, err := csv.NewReader(strings.NewReader(strings.TrimPrefix(rec.Body.String(), "\uFEFF"))).ReadAll()
	assert.NoError(t, err)
	assert.Equal(t, "Name", rows[0][0])
	assert.Len(t, rows, 2)
	assert.Equal(t, "'=cmd|calc", rows[1][0])
	assert.Equal(t, "s-1", rows[1][len(rows[1])-1])
}
