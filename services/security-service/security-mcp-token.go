package securityService

// MCP token exchange (Jira BSD-19).
//
// panda-mcp verifies the user's Entra ID sign-in itself and then asks this API
// for a short-lived PANDA token for that user. The token carries the user's
// current roles, so the normal route role checks apply to every request made
// through Claude or ChatGPT. Users are never created here.

import (
	"context"
	"errors"
	"fmt"
	"time"

	"panda/apigateway/helpers"
	"panda/apigateway/services/security-service/models"

	"github.com/golang-jwt/jwt"
)

// MCPTokenLifetime is how long a token issued to panda-mcp stays valid. Role
// changes in PANDA reach MCP users within this time.
const MCPTokenLifetime = 15 * time.Minute

// Reasons a user cannot get an MCP token. Their messages are shown to the
// user in Claude or ChatGPT, so they are written for people.
var (
	ErrMCPUserNotFound  = errors.New("no PANDA account uses this email address")
	ErrMCPUserAmbiguous = errors.New("more than one PANDA account uses this email address; ask a PANDA administrator to merge them")
	ErrMCPUserDisabled  = errors.New("this PANDA account is disabled")
	ErrMCPUserNoRoles   = errors.New("this PANDA account has no roles")
)

// IssueMCPAccessToken returns a PANDA token valid for MCPTokenLifetime for the
// user with the given email. client names the MCP client and is written into
// the token.
func (svc *SecurityService) IssueMCPAccessToken(email string, client string) (result models.MCPTokenResponse, err error) {
	session, err := helpers.NewNeo4jSession(*svc.neo4jDriver)
	if err != nil {
		return result, fmt.Errorf("opening neo4j session: %w", err)
	}
	// A failed close of a read-only session loses nothing; the lookup result
	// is already in hand.
	defer func() { _ = session.Close(context.Background()) }()

	users, err := helpers.GetNeo4jArrayOfNodes[models.UserAuthInfo](session, UserForMCPTokenQuery(email))
	if err != nil {
		return result, fmt.Errorf("looking up user for MCP token: %w", err)
	}

	user, err := selectMCPUser(users)
	if err != nil {
		return result, err
	}

	return newMCPAccessToken(user, client, time.Now(), svc.jwtSecret)
}

// selectMCPUser picks the one account that may receive a token, or explains
// why there is none.
func selectMCPUser(users []models.UserAuthInfo) (models.UserAuthInfo, error) {
	switch {
	case len(users) == 0:
		return models.UserAuthInfo{}, ErrMCPUserNotFound
	case len(users) > 1:
		return models.UserAuthInfo{}, ErrMCPUserAmbiguous
	case !users[0].IsEnabled:
		return models.UserAuthInfo{}, ErrMCPUserDisabled
	case len(users[0].Roles) == 0:
		return models.UserAuthInfo{}, ErrMCPUserNoRoles
	}
	return users[0], nil
}

// newMCPAccessToken signs a token with the same claims as a normal PANDA
// login, plus "via" and "client", and a lifetime of MCPTokenLifetime.
func newMCPAccessToken(user models.UserAuthInfo, client string, now time.Time, jwtSecret string) (models.MCPTokenResponse, error) {
	expiresAt := now.Add(MCPTokenLifetime)

	// The jti claim carries the username, which the API uses as userName in
	// handlers and logs. Users created by the Entra web login have their email
	// as username, so the email is a safe fallback.
	username := user.Username
	if username == "" {
		username = user.Email
	}

	claims := &models.JwtCustomClaims{
		Roles:        user.Roles,
		FacilityName: user.Facility,
		FacilityCode: user.FacilityCode,
		Via:          models.TokenViaMCP,
		Client:       client,
		StandardClaims: jwt.StandardClaims{
			ExpiresAt: expiresAt.Unix(),
			IssuedAt:  now.Unix(),
			Subject:   user.Uid,
			Id:        username,
		},
	}

	token, err := jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString([]byte(jwtSecret))
	if err != nil {
		return models.MCPTokenResponse{}, fmt.Errorf("signing MCP token: %w", err)
	}

	return models.MCPTokenResponse{
		AccessToken:  token,
		ExpiresAt:    expiresAt.UTC().Truncate(time.Second),
		Uid:          user.Uid,
		FacilityCode: user.FacilityCode,
		Roles:        user.Roles,
	}, nil
}
