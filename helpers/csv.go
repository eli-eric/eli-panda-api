package helpers

import (
	"encoding/csv"
	"net/http"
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
	if err := writer.WriteAll(rows); err != nil {
		return err
	}

	return writer.Error()
}
