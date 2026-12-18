package helpers

import (
	"encoding/csv"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/labstack/echo/v4"
	"github.com/stretchr/testify/assert"
)

func TestWriteCsvAttachment_NeutralizesSpreadsheetFormulas(t *testing.T) {
	e := echo.New()
	rec := httptest.NewRecorder()
	c := e.NewContext(httptest.NewRequest("GET", "/", nil), rec)

	err := WriteCsvAttachment(c, "test", []string{"Name"}, [][]string{
		{"=HYPERLINK(\"http://x\")"}, {"+1"}, {"-2"}, {"@SUM(A1)"}, {"plain"},
	})
	assert.NoError(t, err)

	rows, err := csv.NewReader(strings.NewReader(strings.TrimPrefix(rec.Body.String(), utf8BOM))).ReadAll()
	assert.NoError(t, err)
	assert.Equal(t, [][]string{
		{"Name"}, {"'=HYPERLINK(\"http://x\")"}, {"'+1"}, {"'-2"}, {"'@SUM(A1)"}, {"plain"},
	}, rows)
}
