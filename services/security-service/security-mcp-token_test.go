package securityService

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"panda/apigateway/services/security-service/models"

	"github.com/golang-jwt/jwt"
	"github.com/labstack/echo/v4"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const testJWTSecret = "test-jwt-secret"
const testServiceSecret = "0123456789abcdef0123456789abcdef"

func parseTestToken(t *testing.T, token string) *models.JwtCustomClaims {
	t.Helper()
	claims := &models.JwtCustomClaims{}
	_, err := jwt.ParseWithClaims(token, claims, func(*jwt.Token) (interface{}, error) {
		return []byte(testJWTSecret), nil
	})
	require.NoError(t, err)
	return claims
}

func TestNewMCPAccessToken_Claims(t *testing.T) {
	now := time.Now()
	user := models.UserAuthInfo{
		Uid:          "user-uid",
		Username:     "jane.doe@eli-laser.eu",
		Email:        "Jane.Doe@eli-laser.eu",
		Facility:     "ELI Beamlines",
		FacilityCode: "B",
		Roles:        []string{"basics", "systems-view"},
	}

	result, err := newMCPAccessToken(user, "claude", now, testJWTSecret)
	require.NoError(t, err)

	claims := parseTestToken(t, result.AccessToken)
	assert.Equal(t, "user-uid", claims.Subject)
	assert.Equal(t, "jane.doe@eli-laser.eu", claims.Id, "jti carries the username, like a normal login")
	assert.Equal(t, []string{"basics", "systems-view"}, claims.Roles)
	assert.Equal(t, "ELI Beamlines", claims.FacilityName)
	assert.Equal(t, "B", claims.FacilityCode)
	assert.Equal(t, models.TokenViaMCP, claims.Via)
	assert.Equal(t, "claude", claims.Client)
	assert.Equal(t, now.Unix(), claims.IssuedAt)
	assert.Equal(t, now.Add(15*time.Minute).Unix(), claims.ExpiresAt, "MCP tokens live 15 minutes")

	assert.Equal(t, "user-uid", result.Uid)
	assert.Equal(t, "B", result.FacilityCode)
	assert.Equal(t, []string{"basics", "systems-view"}, result.Roles)
	assert.Equal(t, time.Unix(claims.ExpiresAt, 0).UTC(), result.ExpiresAt)
}

func TestNewMCPAccessToken_UsernameFallsBackToEmail(t *testing.T) {
	user := models.UserAuthInfo{Uid: "u", Email: "jane.doe@eli-laser.eu", Roles: []string{"basics"}}

	result, err := newMCPAccessToken(user, "chatgpt", time.Now(), testJWTSecret)
	require.NoError(t, err)

	assert.Equal(t, "jane.doe@eli-laser.eu", parseTestToken(t, result.AccessToken).Id)
}

func TestNewMCPAccessToken_ExpiredTokenIsRejected(t *testing.T) {
	user := models.UserAuthInfo{Uid: "u", Username: "u", Roles: []string{"basics"}}

	result, err := newMCPAccessToken(user, "claude", time.Now().Add(-16*time.Minute), testJWTSecret)
	require.NoError(t, err)

	_, err = jwt.ParseWithClaims(result.AccessToken, &models.JwtCustomClaims{}, func(*jwt.Token) (interface{}, error) {
		return []byte(testJWTSecret), nil
	})
	assert.Error(t, err, "a token issued 16 minutes ago has expired")
}

func TestSelectMCPUser(t *testing.T) {
	enabled := models.UserAuthInfo{Uid: "a", IsEnabled: true, Roles: []string{"basics"}}

	for name, tc := range map[string]struct {
		users   []models.UserAuthInfo
		wantErr error
	}{
		"no user":        {nil, ErrMCPUserNotFound},
		"two accounts":   {[]models.UserAuthInfo{enabled, {Uid: "b", IsEnabled: true, Roles: []string{"basics"}}}, ErrMCPUserAmbiguous},
		"disabled":       {[]models.UserAuthInfo{{Uid: "a", Roles: []string{"basics"}}}, ErrMCPUserDisabled},
		"no roles":       {[]models.UserAuthInfo{{Uid: "a", IsEnabled: true}}, ErrMCPUserNoRoles},
		"one valid user": {[]models.UserAuthInfo{enabled}, nil},
	} {
		t.Run(name, func(t *testing.T) {
			user, err := selectMCPUser(tc.users)
			if tc.wantErr != nil {
				assert.ErrorIs(t, err, tc.wantErr)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, "a", user.Uid)
		})
	}
}

func TestUserForMCPTokenQuery_NormalizesEmail(t *testing.T) {
	query := UserForMCPTokenQuery("  Jane.Doe@ELI-Laser.eu ")

	assert.Equal(t, "jane.doe@eli-laser.eu", query.Parameters["email"])
	assert.Equal(t, "user", query.ReturnAlias)
	assert.Contains(t, query.Query, "toLower(u.email) = $email")
}

func postMCPToken(t *testing.T, h ISecurityHandlers, body string) (*httptest.ResponseRecorder, error) {
	t.Helper()
	e := echo.New()
	req := httptest.NewRequest(http.MethodPost, "/v1/auth/mcp/token", strings.NewReader(body))
	req.Header.Set(echo.HeaderContentType, echo.MIMEApplicationJSON)
	rec := httptest.NewRecorder()
	return rec, h.IssueMCPToken()(e.NewContext(req, rec))
}

func TestIssueMCPToken_Success(t *testing.T) {
	var gotEmail, gotClient string
	h := NewSecurityHandlers(&securityServiceMock{
		issueMCPAccessTokenFn: func(email, client string) (models.MCPTokenResponse, error) {
			gotEmail, gotClient = email, client
			return models.MCPTokenResponse{
				AccessToken:  "token",
				ExpiresAt:    time.Date(2026, 12, 1, 12, 15, 0, 0, time.UTC),
				Uid:          "user-uid",
				FacilityCode: "B",
				Roles:        []string{"basics"},
			}, nil
		},
	}, &userStatusValidatorMock{})

	rec, err := postMCPToken(t, h, `{"email":"  jane.doe@eli-laser.eu ","client":"claude"}`)

	require.NoError(t, err)
	assert.Equal(t, http.StatusOK, rec.Code)
	assert.JSONEq(t, `{"accessToken":"token","expiresAt":"2026-12-01T12:15:00Z","uid":"user-uid","facilityCode":"B","roles":["basics"]}`, rec.Body.String())
	assert.Equal(t, "jane.doe@eli-laser.eu", gotEmail, "email is trimmed")
	assert.Equal(t, "claude", gotClient)
}

func TestIssueMCPToken_InvalidRequest(t *testing.T) {
	for name, body := range map[string]string{
		"not json":          `email=jane`,
		"missing email":     `{"client":"claude"}`,
		"not an email":      `{"email":"jane","client":"claude"}`,
		"missing client":    `{"email":"jane.doe@eli-laser.eu"}`,
		"client upper case": `{"email":"jane.doe@eli-laser.eu","client":"Claude"}`,
		"client too long":   `{"email":"jane.doe@eli-laser.eu","client":"` + strings.Repeat("a", 33) + `"}`,
	} {
		t.Run(name, func(t *testing.T) {
			called := false
			h := NewSecurityHandlers(&securityServiceMock{
				issueMCPAccessTokenFn: func(string, string) (models.MCPTokenResponse, error) {
					called = true
					return models.MCPTokenResponse{}, nil
				},
			}, &userStatusValidatorMock{})

			_, err := postMCPToken(t, h, body)

			var httpErr *echo.HTTPError
			require.ErrorAs(t, err, &httpErr)
			assert.Equal(t, http.StatusBadRequest, httpErr.Code)
			assert.False(t, called, "the service is not called for invalid requests")
		})
	}
}

func TestIssueMCPToken_ServiceErrors(t *testing.T) {
	for name, tc := range map[string]struct {
		err         error
		wantStatus  int
		wantMessage string
	}{
		"unknown user":  {ErrMCPUserNotFound, http.StatusNotFound, ErrMCPUserNotFound.Error()},
		"two accounts":  {ErrMCPUserAmbiguous, http.StatusConflict, ErrMCPUserAmbiguous.Error()},
		"disabled":      {ErrMCPUserDisabled, http.StatusForbidden, ErrMCPUserDisabled.Error()},
		"no roles":      {ErrMCPUserNoRoles, http.StatusForbidden, ErrMCPUserNoRoles.Error()},
		"wrapped":       {fmt.Errorf("lookup: %w", ErrMCPUserNotFound), http.StatusNotFound, "lookup: " + ErrMCPUserNotFound.Error()},
		"database down": {errors.New("neo4j: connection refused"), http.StatusInternalServerError, http.StatusText(http.StatusInternalServerError)},
	} {
		t.Run(name, func(t *testing.T) {
			h := NewSecurityHandlers(&securityServiceMock{
				issueMCPAccessTokenFn: func(string, string) (models.MCPTokenResponse, error) {
					return models.MCPTokenResponse{}, tc.err
				},
			}, &userStatusValidatorMock{})

			_, err := postMCPToken(t, h, `{"email":"jane.doe@eli-laser.eu","client":"claude"}`)

			var httpErr *echo.HTTPError
			require.ErrorAs(t, err, &httpErr)
			assert.Equal(t, tc.wantStatus, httpErr.Code)
			assert.Equal(t, tc.wantMessage, httpErr.Message, "internal errors don't leak details")
		})
	}
}

func TestMapMCPTokenRoute(t *testing.T) {
	handlers := NewSecurityHandlers(&securityServiceMock{
		issueMCPAccessTokenFn: func(string, string) (models.MCPTokenResponse, error) {
			return models.MCPTokenResponse{AccessToken: "token"}, nil
		},
	}, &userStatusValidatorMock{})

	send := func(e *echo.Echo, authorization string) int {
		req := httptest.NewRequest(http.MethodPost, "/v1/auth/mcp/token",
			strings.NewReader(`{"email":"jane.doe@eli-laser.eu","client":"claude"}`))
		req.Header.Set(echo.HeaderContentType, echo.MIMEApplicationJSON)
		if authorization != "" {
			req.Header.Set(echo.HeaderAuthorization, authorization)
		}
		rec := httptest.NewRecorder()
		e.ServeHTTP(rec, req)
		return rec.Code
	}

	t.Run("off without a secret", func(t *testing.T) {
		e := echo.New()
		MapMCPTokenRoute(e, handlers, "")
		assert.Equal(t, http.StatusNotFound, send(e, "Bearer anything"))
	})

	t.Run("off with a short secret", func(t *testing.T) {
		e := echo.New()
		MapMCPTokenRoute(e, handlers, "too-short")
		assert.Equal(t, http.StatusNotFound, send(e, "Bearer too-short"))
	})

	t.Run("on with a valid secret", func(t *testing.T) {
		e := echo.New()
		MapMCPTokenRoute(e, handlers, testServiceSecret)
		assert.Equal(t, http.StatusUnauthorized, send(e, ""), "no secret")
		assert.Equal(t, http.StatusUnauthorized, send(e, "Bearer wrong"), "wrong secret")
		assert.Equal(t, http.StatusOK, send(e, "Bearer "+testServiceSecret))
	})
}
