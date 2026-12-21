package models

import (
	"github.com/golang-jwt/jwt"
)

// jwtCustomClaims are custom claims extending default ones.
// See https://github.com/golang-jwt/jwt for more examples
type JwtCustomClaims struct {
	Roles        []string `json:"roles"`
	FacilityName string   `json:"facilityName"`
	FacilityCode string   `json:"facilityCode"`
	// Via and Client are set only on tokens issued to panda-mcp (see
	// MCPTokenRequest), so requests made through Claude or ChatGPT can be told
	// apart. Other tokens leave them empty.
	Via    string `json:"via,omitempty"`
	Client string `json:"client,omitempty"`
	jwt.StandardClaims
}

type JWTAzureAdClaims struct {
	Email  string   `json:"email"`
	Name   string   `json:"name"`
	Groups []string `json:"groups"`
	jwt.StandardClaims
}
