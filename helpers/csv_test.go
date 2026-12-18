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
		{"=HYPERLINK(\"http://x\")"}, {"+A1+B1"}, {"-2+3"}, {"@SUM(A1)"}, {"plain"},
	})
	assert.NoError(t, err)

	rows, err := csv.NewReader(strings.NewReader(strings.TrimPrefix(rec.Body.String(), utf8BOM))).ReadAll()
	assert.NoError(t, err)
	assert.Equal(t, [][]string{
		{"Name"}, {"'=HYPERLINK(\"http://x\")"}, {"'+A1+B1"}, {"'-2+3"}, {"'@SUM(A1)"}, {"plain"},
	}, rows)
}

func TestWriteCsvAttachment_KeepsForcedTextCellsAndPlainNumbers(t *testing.T) {
	e := echo.New()
	rec := httptest.NewRecorder()
	c := e.NewContext(httptest.NewRequest("GET", "/", nil), rec)

	err := WriteCsvAttachment(c, "test", []string{"Value"}, [][]string{
		{CsvText("000123456789012")}, {CsvText(`a"&HYPERLINK("x")&"`)}, {"-1.5"}, {"-"},
	})
	assert.NoError(t, err)

	rows, err := csv.NewReader(strings.NewReader(strings.TrimPrefix(rec.Body.String(), utf8BOM))).ReadAll()
	assert.NoError(t, err)
	assert.Equal(t, [][]string{
		{"Value"},
		{`="000123456789012"`},
		{`="a""&HYPERLINK(""x"")&"""`},
		{"-1.5"},
		{"-"},
	}, rows)
}
