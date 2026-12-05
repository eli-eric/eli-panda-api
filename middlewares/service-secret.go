package middlewares

import (
	"crypto/sha256"
	"crypto/subtle"
	"strings"

	"github.com/labstack/echo/v4"
)

// ServiceSecretMinLength is the shortest service secret the API accepts.
const ServiceSecretMinLength = 32

// RequireServiceSecret lets a request through only if it carries the shared
// service secret as a bearer token (Authorization: Bearer <secret>). It guards
// service-to-service endpoints, which must not accept user tokens.
//
// Both values are hashed before comparing, so the comparison takes the same
// time whatever the input and leaks neither the secret nor its length.
func RequireServiceSecret(secret string) echo.MiddlewareFunc {
	expected := sha256.Sum256([]byte(secret))

	return func(next echo.HandlerFunc) echo.HandlerFunc {
		return func(c echo.Context) error {
			provided, ok := strings.CutPrefix(c.Request().Header.Get(echo.HeaderAuthorization), "Bearer ")
			actual := sha256.Sum256([]byte(provided))

			if !ok || provided == "" || subtle.ConstantTimeCompare(actual[:], expected[:]) != 1 {
				return echo.ErrUnauthorized
			}
			return next(c)
		}
	}
}
