package models

import "time"

// TokenViaMCP is the value of the "via" claim on tokens issued to panda-mcp.
const TokenViaMCP = "mcp"

// MCPTokenRequest asks for a PANDA token for a user who signed in through an
// MCP client (Claude, ChatGPT). panda-mcp has already verified the user's
// Entra ID sign-in before it sends this request.
type MCPTokenRequest struct {
	// Email of the signed-in user, taken from the verified Entra token.
	Email string `json:"email" example:"user@eli-laser.eu"`
	// Client is the MCP client the user works in, e.g. "claude" or "chatgpt".
	Client string `json:"client" example:"claude"`
}

// MCPTokenResponse is a short-lived PANDA token for one user, with the facts
// panda-mcp needs to decide which tools the user may see.
type MCPTokenResponse struct {
	AccessToken  string    `json:"accessToken"`
	ExpiresAt    time.Time `json:"expiresAt"`
	Uid          string    `json:"uid"`
	FacilityCode string    `json:"facilityCode,omitempty"`
	Roles        []string  `json:"roles"`
}
