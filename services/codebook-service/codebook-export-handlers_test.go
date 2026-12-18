package codebookService

import (
	"encoding/csv"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"panda/apigateway/helpers"
	"panda/apigateway/services/codebook-service/models"

	"github.com/labstack/echo/v4"
	"github.com/stretchr/testify/assert"
)

// fakeCodebookService overrides only GetCodebook used by the CSV export.
type fakeCodebookService struct {
	ICodebookService
	response     models.CodebookResponse
	err          error
	lastCode     string
	lastSearch   string
	lastLimit    int
	lastFacility string
}

func (f *fakeCodebookService) GetCodebook(codebookCode string, searchString string, parentUID string, limit int, facilityCode string, filter *[]helpers.Filter, userUID string, userRoles []string) (models.CodebookResponse, error) {
	f.lastCode = codebookCode
	f.lastSearch = searchString
	f.lastLimit = limit
	f.lastFacility = facilityCode
	return f.response, f.err
}

func serveCodebookExport(t *testing.T, svc ICodebookService, codebookCode string) *httptest.ResponseRecorder {
	t.Helper()
	e := echo.New()
	req := httptest.NewRequest(http.MethodGet, "/v1/codebook/"+codebookCode+"/export", nil)
	rec := httptest.NewRecorder()
	c := e.NewContext(req, rec)
	c.SetParamNames("codebookCode")
	c.SetParamValues(codebookCode)
	c.Set("facilityCode", "B")
	c.Set("userUID", "u-1")
	c.Set("userRoles", []string{"publications-view"})

	err := NewCodebookHandlers(svc).GetCodebookAsCsv()(c)
	if httpErr, ok := err.(*echo.HTTPError); ok {
		rec.Code = httpErr.Code
	} else {
		assert.NoError(t, err)
	}
	return rec
}

func TestGetCodebookAsCsv_ExportsAllValues(t *testing.T) {
	svc := &fakeCodebookService{response: models.CodebookResponse{
		Metadata: models.USER_EXPERIMENT_CODEBOOK,
		Data: []models.Codebook{
			{UID: "ue-1", Name: "Experiment, Á", Code: "UE1"},
			{UID: "ue-2", Name: "Without code"},
		},
	}}

	rec := serveCodebookExport(t, svc, "USER_EXPERIMENT")

	assert.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Header().Get(echo.HeaderContentDisposition), "user_experiment-")
	assert.Equal(t, "USER_EXPERIMENT", svc.lastCode)
	assert.Equal(t, "", svc.lastSearch)
	assert.Greater(t, svc.lastLimit, autocompleteMaxLimit, "export must not be capped by autocomplete limit")
	assert.Equal(t, "B", svc.lastFacility)

	rows, err := csv.NewReader(strings.NewReader(strings.TrimPrefix(rec.Body.String(), "\uFEFF"))).ReadAll()
	assert.NoError(t, err)
	assert.Equal(t, [][]string{
		{"Name", "Code", "UID"},
		{"Experiment, Á", "UE1", "ue-1"},
		{"Without code", "", "ue-2"},
	}, rows)
}

func TestGetCodebookAsCsv_UnknownCodebookReturnsNotFound(t *testing.T) {
	svc := &fakeCodebookService{err: helpers.ERR_NOT_FOUND}

	rec := serveCodebookExport(t, svc, "NOPE")

	assert.Equal(t, http.StatusNotFound, rec.Code)
}

func TestGetCodebookAsCsv_UnauthorizedReturnsUnauthorized(t *testing.T) {
	svc := &fakeCodebookService{err: helpers.ERR_UNAUTHORIZED}

	rec := serveCodebookExport(t, svc, "UNIT")

	assert.Equal(t, http.StatusUnauthorized, rec.Code)
}
