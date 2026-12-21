package catalogueService

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/labstack/echo/v4"
	"github.com/stretchr/testify/assert"
)

// The category tree is frozen: both entry points that would add a category must refuse
// without touching the service (nil here — any call would panic).
func TestCategoryCreationDisabled(t *testing.T) {
	h := NewCatalogueHandlers(nil)
	cases := map[string]struct {
		handler echo.HandlerFunc
		path    string
	}{
		"create": {h.CreateCatalogueCategory(), "/v1/catalogue/category"},
		"copy":   {h.CopyCatalogueCategoryRecursive(), "/v1/catalogue/category/cat-1/copy"},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, tc.path, strings.NewReader(`{"name":"x"}`))
			req.Header.Set(echo.HeaderContentType, echo.MIMEApplicationJSON)
			c := echo.New().NewContext(req, httptest.NewRecorder())

			err := tc.handler(c)

			httpErr, ok := err.(*echo.HTTPError)
			if assert.True(t, ok) {
				assert.Equal(t, http.StatusForbidden, httpErr.Code)
				assert.Equal(t, ErrCategoryCreationDisabled, httpErr.Message)
			}
		})
	}
}
