package middlewares

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/labstack/echo/v4"
	"github.com/stretchr/testify/assert"
)

func TestRequireServiceSecret(t *testing.T) {
	const secret = "0123456789abcdef0123456789abcdef"

	for name, tc := range map[string]struct {
		authorization string
		want          int
	}{
		"correct secret":        {"Bearer " + secret, http.StatusOK},
		"no header":             {"", http.StatusUnauthorized},
		"empty bearer":          {"Bearer ", http.StatusUnauthorized},
		"wrong secret":          {"Bearer wrong", http.StatusUnauthorized},
		"secret with extra":     {"Bearer " + secret + "x", http.StatusUnauthorized},
		"basic scheme":          {"Basic " + secret, http.StatusUnauthorized},
		"lower-case bearer":     {"bearer " + secret, http.StatusUnauthorized},
		"secret without scheme": {secret, http.StatusUnauthorized},
	} {
		t.Run(name, func(t *testing.T) {
			e := echo.New()
			e.POST("/internal", func(c echo.Context) error {
				return c.NoContent(http.StatusOK)
			}, RequireServiceSecret(secret))

			req := httptest.NewRequest(http.MethodPost, "/internal", nil)
			if tc.authorization != "" {
				req.Header.Set(echo.HeaderAuthorization, tc.authorization)
			}
			rec := httptest.NewRecorder()
			e.ServeHTTP(rec, req)

			assert.Equal(t, tc.want, rec.Code)
		})
	}
}
