package publicationsservice

import (
	"encoding/csv"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"panda/apigateway/helpers"
	codebookModels "panda/apigateway/services/codebook-service/models"
	"panda/apigateway/services/publications-service/models"

	"github.com/labstack/echo/v4"
	"github.com/stretchr/testify/assert"
)

// fakeExportService overrides only the list methods used by CSV exports.
type fakeExportService struct {
	IPublicationsService
	publications     []models.Publication
	researchers      []models.Researcher
	grants           []models.Grant
	lastSearch       string
	lastFacilityCode string
	lastPageSize     int
}

func (f *fakeExportService) GetPublications(searchText string, page, pageSize int, sorting *[]helpers.Sorting, filtering *[]helpers.ColumnFilter) ([]models.Publication, int64, error) {
	f.lastSearch = searchText
	f.lastPageSize = pageSize
	return f.publications, int64(len(f.publications)), nil
}

func (f *fakeExportService) GetResearchers(searchText string, page, pageSize int, sorting *[]helpers.Sorting) ([]models.Researcher, int64, error) {
	f.lastSearch = searchText
	f.lastPageSize = pageSize
	return f.researchers, int64(len(f.researchers)), nil
}

func (f *fakeExportService) GetGrants(searchText string, page, pageSize int, facilityCode string) ([]models.Grant, int64, error) {
	f.lastSearch = searchText
	f.lastPageSize = pageSize
	f.lastFacilityCode = facilityCode
	return f.grants, int64(len(f.grants)), nil
}

func serveExport(t *testing.T, handler echo.HandlerFunc, target string) (*httptest.ResponseRecorder, [][]string) {
	t.Helper()
	e := echo.New()
	req := httptest.NewRequest(http.MethodGet, target, nil)
	rec := httptest.NewRecorder()
	c := e.NewContext(req, rec)
	c.Set("facilityCode", "B")

	assert.NoError(t, handler(c))

	assert.True(t, strings.HasPrefix(rec.Body.String(), "\uFEFF"), "CSV must start with UTF-8 BOM for Excel")
	body := strings.TrimPrefix(rec.Body.String(), "\uFEFF")
	rows, err := csv.NewReader(strings.NewReader(body)).ReadAll()
	assert.NoError(t, err)
	return rec, rows
}

func strPtr(s string) *string { return &s }

func TestGetResearchersAsCsv(t *testing.T) {
	svc := &fakeExportService{researchers: []models.Researcher{
		{
			Uid:                  "r-1",
			FirstName:            "Jan",
			LastName:             "Novák",
			IdentificationNumber: strPtr("123"),
			ORCID:                strPtr("0000-0001"),
			Citizenship:          &codebookModels.Codebook{UID: "cz", Name: "Czechia"},
		},
		{Uid: "r-2", FirstName: "Anna", LastName: "Smith"},
	}}
	h := &PublicationsHandlers{PublicationsService: svc}

	rec, rows := serveExport(t, h.GetResearchersAsCsv(), "/v1/researchers/export?search=no")

	assert.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Header().Get(echo.HeaderContentType), "text/csv")
	assert.Contains(t, rec.Header().Get(echo.HeaderContentDisposition), "researchers-")
	assert.Equal(t, "no", svc.lastSearch)
	assert.Equal(t, []string{"Last Name", "First Name", "Identification Number", "ORCID", "Scopus ID", "ResearcherID", "Citizenship", "UID"}, rows[0])
	assert.Equal(t, []string{"Novák", "Jan", "123", "0000-0001", "", "", "Czechia", "r-1"}, rows[1])
	assert.Equal(t, []string{"Smith", "Anna", "", "", "", "", "", "r-2"}, rows[2])
	assert.Len(t, rows, 3)
}

func TestGetGrantsAsCsv(t *testing.T) {
	svc := &fakeExportService{grants: []models.Grant{
		{Uid: "g-1", Code: "GA22-1", Name: "Laser, plasma", GrantGroup: &codebookModels.Codebook{UID: "gg", Name: "GACR", Code: "GA0"}},
		{Uid: "g-2", Code: "X", Name: "No group"},
	}}
	h := &PublicationsHandlers{PublicationsService: svc}

	rec, rows := serveExport(t, h.GetGrantsAsCsv(), "/v1/grants/export?search=la")

	assert.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Header().Get(echo.HeaderContentDisposition), "grants-")
	assert.Equal(t, "la", svc.lastSearch)
	assert.Equal(t, "B", svc.lastFacilityCode)
	assert.Equal(t, []string{"Code", "Name", "Grant Group", "UID"}, rows[0])
	assert.Equal(t, []string{"GA22-1", "Laser, plasma", "GACR", "g-1"}, rows[1])
	assert.Equal(t, []string{"X", "No group", "", "g-2"}, rows[2])
	assert.Len(t, rows, 3)
}

func TestGetPublicationsAsCsv_UsesSharedExcelFriendlyFormat(t *testing.T) {
	svc := &fakeExportService{publications: []models.Publication{
		{Uid: "p-1", Code: "P1", Title: "=HYPERLINK(\"x\")", EliPublication: "YES", WosNumber: strPtr("000123456789012")},
	}}
	h := &PublicationsHandlers{PublicationsService: svc}

	rec, rows := serveExport(t, h.GetPublicationsAsCsv(), "/v1/publications/export?search=abc")

	assert.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Header().Get(echo.HeaderContentDisposition), "publications-")
	assert.Equal(t, "abc", svc.lastSearch)
	assert.Equal(t, "Media Type", rows[0][0])
	assert.Len(t, rows, 2)
	assert.Contains(t, rows[1], "'=HYPERLINK(\"x\")")
	assert.Contains(t, rows[1], "p-1")
	assert.Contains(t, rows[1], `="000123456789012"`, "WoS number keeps Excel text wrapper (leading zeros)")
}
