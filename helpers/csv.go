package helpers

import (
	"encoding/csv"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/labstack/echo/v4"
)

// utf8BOM makes Excel detect UTF-8 so diacritics render correctly.
const utf8BOM = "\uFEFF"

// WriteCsvAttachment writes header + rows as a downloadable CSV file named
// <filePrefix>-yyyy-mm-dd-hh-mm-ss.csv.
func WriteCsvAttachment(c echo.Context, filePrefix string, header []string, rows [][]string) error {
	fileName := filePrefix + "-" + time.Now().Format("2006-01-02-15-04-05") + ".csv"

	res := c.Response()
	res.Header().Set(echo.HeaderContentType, "text/csv; charset=utf-8")
	res.Header().Set(echo.HeaderContentDisposition, "attachment; filename="+fileName)
	res.WriteHeader(http.StatusOK)

	if _, err := res.Write([]byte(utf8BOM)); err != nil {
		return err
	}

	writer := csv.NewWriter(res)
	writer.UseCRLF = true

	if err := writer.Write(header); err != nil {
		return err
	}
	for _, row := range rows {
		if err := writer.Write(neutralizeFormulas(row)); err != nil {
			return err
		}
	}
	writer.Flush()

	return writer.Error()
}

// CsvText wraps a value as an Excel text formula (="...") so Excel keeps it
// verbatim, e.g. identifiers with leading zeros or long digit strings.
func CsvText(value string) string {
	return `="` + strings.ReplaceAll(value, `"`, `""`) + `"`
}

// forcedTextRe matches only cells produced by CsvText: a single string literal.
var forcedTextRe = regexp.MustCompile(`^="(?:[^"]|"")*"$`)

// neutralizeFormulas prefixes cells Excel would evaluate as formulas (CSV injection).
// Forced-text cells (CsvText), plain numbers and a lone "-" are kept as they are.
func neutralizeFormulas(row []string) []string {
	safe := make([]string, len(row))
	for i, cell := range row {
		if isFormulaLike(cell) {
			cell = "'" + cell
		}
		safe[i] = cell
	}
	return safe
}

func isFormulaLike(cell string) bool {
	if cell == "" || cell == "-" || !strings.ContainsRune("=+-@\t\r", rune(cell[0])) {
		return false
	}
	if forcedTextRe.MatchString(cell) {
		return false
	}
	if _, err := strconv.ParseFloat(cell, 64); err == nil {
		return false
	}
	return true
}
