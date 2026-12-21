package securityService

import (
	"errors"
	"net/http"
	"panda/apigateway/helpers"
	"panda/apigateway/middlewares"
	"panda/apigateway/services/security-service/models"
	"regexp"
	"strings"

	"github.com/labstack/echo/v4"
	"github.com/rs/zerolog/log"
)

type SecurityHandlers struct {
	securityService     ISecurityService
	userStatusValidator middlewares.IUserStatusValidator
}

type ISecurityHandlers interface {
	AuthenticateByUsernameAndPassword() echo.HandlerFunc
	//ChangeUserPassword() echo.HandlerFunc

	GetUserByAzureIdToken() echo.HandlerFunc
	GetUserStatusCache() echo.HandlerFunc
	InvalidateUserStatusCache() echo.HandlerFunc
	EnableUser() echo.HandlerFunc
	DisableUser() echo.HandlerFunc
	IssueMCPToken() echo.HandlerFunc
}

// NewCommentsHandlers Comments handlers constructor
func NewSecurityHandlers(securitySvc ISecurityService, userStatusValidator middlewares.IUserStatusValidator) ISecurityHandlers {
	return &SecurityHandlers{securityService: securitySvc, userStatusValidator: userStatusValidator}
}

// AuthenticateByUsernameAndPassword godoc
// @Summary Authenticate user
// @Description Authenticates user using username and password and returns user info with access token.
// @Tags Security
// @Accept json
// @Produce json
// @Param credentials body models.UserCredentials true "User credentials"
// @Success 200 {object} models.UserAuthInfo
// @Failure 401 "Unauthorized"
// @Failure 500 "Internal server error"
// @Router /v1/authenticate [post]
func (h *SecurityHandlers) AuthenticateByUsernameAndPassword() echo.HandlerFunc {

	return func(c echo.Context) error {

		cred := new(models.UserCredentials)
		if err := c.Bind(cred); err == nil {
			// authenticate and Generate encoded token and send it as response.
			authUser, err := h.securityService.AuthenticateByUsernameAndPassword(cred.Username, cred.Password)
			if err != nil {
				if err.Error() == "Unauthorized" {
					return echo.ErrUnauthorized
				} else {
					return err
				}
			}

			return c.JSON(http.StatusOK, authUser)
		} else {
			return echo.ErrUnauthorized
		}
	}
}

// Get user by azure id token
// GetUserByAzureADIdToken godoc
// @Summary  Get user by azure id token
// @Description  Get user by azure id token
// @Tags Security
// @Param tenantId query string true "Tenant ID"
// @Param azureIdToken query string true "Azure ID Token"
// @Success 200  {object} models.UserAuthInfo
// @Failure 401 "Unauthorized"
// @Router /v1/getuserbyazureidtoken [get]
func (h *SecurityHandlers) GetUserByAzureIdToken() echo.HandlerFunc {
	return func(c echo.Context) error {
		azureIdToken := c.QueryParam("azureIdToken")
		tenantId := c.QueryParam("tenantId")

		if azureIdToken == "" {
			return echo.ErrUnauthorized
		}

		user, err := h.securityService.GetUserByAzureIdToken(azureIdToken, tenantId)
		if err != nil {
			log.Error().Err(err).Msg("Error getting user by azure id token")
			return echo.ErrUnauthorized
		}

		return c.JSON(http.StatusOK, user)
	}
}

// Get user status cache godoc
// @Summary Get user status cache
// @Description Returns current users stored in auth status cache.
// @Tags Security
// @Security BearerAuth
// @Success 200 {array} models.UserStatusCacheItem
// @Failure 500 "Internal server error"
// @Router /v1/auth/cache [get]
func (h *SecurityHandlers) GetUserStatusCache() echo.HandlerFunc {
	return func(c echo.Context) error {
		if h.userStatusValidator == nil {
			return echo.NewHTTPError(http.StatusInternalServerError, "user status validator is not configured")
		}

		cacheEntries := h.userStatusValidator.GetCacheEntries()
		response := make([]models.UserStatusCacheItem, 0, len(cacheEntries))
		for _, cacheEntry := range cacheEntries {
			response = append(response, models.UserStatusCacheItem{
				UserUID:   cacheEntry.UserUID,
				IsEnabled: cacheEntry.IsEnabled,
				ExpiresAt: cacheEntry.ExpiresAt,
			})
		}

		return c.JSON(http.StatusOK, response)
	}
}

// Invalidate user status cache godoc
// @Summary Invalidate user status cache
// @Description Invalidates cached auth status for selected user UID.
// @Tags Security
// @Security BearerAuth
// @Param userUID path string true "User UID"
// @Success 200 {string} string
// @Failure 400 "Bad Request"
// @Failure 500 "Internal server error"
// @Router /v1/auth/cache/invalidate/{userUID} [post]
func (h *SecurityHandlers) InvalidateUserStatusCache() echo.HandlerFunc {
	return func(c echo.Context) error {
		userUID := c.Param("userUID")
		if userUID == "" {
			return echo.NewHTTPError(http.StatusBadRequest, "userUID is required")
		}

		if h.userStatusValidator == nil {
			return echo.NewHTTPError(http.StatusInternalServerError, "user status validator is not configured")
		}

		h.userStatusValidator.InvalidateUser(userUID)

		return c.JSON(http.StatusOK, "OK")
	}
}

// Enable user godoc
// @Summary Enable user
// @Description Enables user account and invalidates auth status cache.
// @Tags Security
// @Security BearerAuth
// @Param userUID path string true "User UID"
// @Success 200 {object} models.UserStatusResponse
// @Failure 400 "Bad Request"
// @Failure 500 "Internal server error"
// @Router /v1/users/{userUID}/enable [post]
func (h *SecurityHandlers) EnableUser() echo.HandlerFunc {
	return h.setUserEnabledHandler(true)
}

// Disable user godoc
// @Summary Disable user
// @Description Disables user account and invalidates auth status cache.
// @Tags Security
// @Security BearerAuth
// @Param userUID path string true "User UID"
// @Success 200 {object} models.UserStatusResponse
// @Failure 400 "Bad Request"
// @Failure 500 "Internal server error"
// @Router /v1/users/{userUID}/disable [post]
func (h *SecurityHandlers) DisableUser() echo.HandlerFunc {
	return h.setUserEnabledHandler(false)
}

func (h *SecurityHandlers) setUserEnabledHandler(isEnabled bool) echo.HandlerFunc {
	return func(c echo.Context) error {
		userUID := c.Param("userUID")
		if userUID == "" {
			return echo.NewHTTPError(http.StatusBadRequest, "userUID is required")
		}

		if h.userStatusValidator == nil {
			return echo.NewHTTPError(http.StatusInternalServerError, "user status validator is not configured")
		}

		// First invalidate any existing cached state before updating the database
		h.userStatusValidator.InvalidateUser(userUID)

		updatedUserUID, err := h.securityService.SetUserEnabled(userUID, isEnabled)
		if err != nil {
			return echo.NewHTTPError(http.StatusInternalServerError, err.Error())
		}

		// Invalidate again after the database update to avoid caching a stale state
		h.userStatusValidator.InvalidateUser(updatedUserUID)

		return c.JSON(http.StatusOK, models.UserStatusResponse{
			UserUID:   updatedUserUID,
			IsEnabled: isEnabled,
		})
	}
}

// mcpClientPattern limits the client name written into MCP tokens.
var mcpClientPattern = regexp.MustCompile(`^[a-z0-9-]{1,32}$`)

// IssueMCPToken godoc
// @Summary Issue a short-lived PANDA token for the MCP server
// @Description Service-to-service endpoint for panda-mcp (Jira BSD-19). panda-mcp has already verified the user's Entra ID sign-in; it sends the user's email and receives a PANDA access token valid for 15 minutes with the user's current roles.
// @Description Authenticate with the shared service secret as a bearer token (`Authorization: Bearer <API_MCP_SERVICE_SECRET>`); user tokens are not accepted. The endpoint exists only when API_MCP_SERVICE_SECRET is configured. Unknown users are not created.
// @Tags Security
// @Accept json
// @Produce json
// @Param request body models.MCPTokenRequest true "Email of the signed-in user and the MCP client name"
// @Success 200 {object} models.MCPTokenResponse
// @Failure 400 "Invalid request"
// @Failure 401 "Missing or wrong service secret"
// @Failure 403 "The account is disabled or has no roles"
// @Failure 404 "No PANDA account uses this email address"
// @Failure 409 "More than one PANDA account uses this email address"
// @Failure 500 "Internal server error"
// @Router /v1/auth/mcp/token [post]
func (h *SecurityHandlers) IssueMCPToken() echo.HandlerFunc {
	return func(c echo.Context) error {
		var req models.MCPTokenRequest
		if err := c.Bind(&req); err != nil {
			return helpers.BadRequest("body must be JSON with email and client")
		}

		email := strings.TrimSpace(req.Email)
		if email == "" || len(email) > 320 || !strings.Contains(email, "@") {
			return helpers.BadRequest("email must be an email address")
		}
		if !mcpClientPattern.MatchString(req.Client) {
			return helpers.BadRequest("client must be 1-32 lower-case letters, digits or hyphens")
		}

		token, err := h.securityService.IssueMCPAccessToken(email, req.Client)
		if err != nil {
			status := mcpTokenErrorStatus(err)
			if status == http.StatusInternalServerError {
				log.Error().Err(err).Str("client", req.Client).Msg("MCP token: internal error")
				return echo.ErrInternalServerError
			}
			log.Warn().Str("email", email).Str("client", req.Client).Int("status", status).Msg("MCP token refused: " + err.Error())
			return echo.NewHTTPError(status, err.Error())
		}

		log.Info().Str("userUID", token.Uid).Str("client", req.Client).Time("expiresAt", token.ExpiresAt).Msg("MCP token issued")
		return c.JSON(http.StatusOK, token)
	}
}

// mcpTokenErrorStatus maps the reasons a user can't get an MCP token to HTTP
// status codes. Anything else is an internal error.
func mcpTokenErrorStatus(err error) int {
	switch {
	case errors.Is(err, ErrMCPUserNotFound):
		return http.StatusNotFound
	case errors.Is(err, ErrMCPUserAmbiguous):
		return http.StatusConflict
	case errors.Is(err, ErrMCPUserDisabled), errors.Is(err, ErrMCPUserNoRoles):
		return http.StatusForbidden
	default:
		return http.StatusInternalServerError
	}
}
