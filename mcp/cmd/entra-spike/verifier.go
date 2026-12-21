package main

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/modelcontextprotocol/go-sdk/auth"
	"github.com/rs/zerolog"
)

// entraClaims are the access token claims the spike records. Entra v1 and v2
// tokens carry different subsets: v2 has azp and preferred_username, v1 has
// appid and upn.
type entraClaims struct {
	Version           string   `json:"ver"`
	TenantID          string   `json:"tid"`
	ObjectID          string   `json:"oid"`
	Scope             string   `json:"scp"`
	Roles             []string `json:"roles"`
	AuthorizedParty   string   `json:"azp"`
	AppID             string   `json:"appid"`
	UPN               string   `json:"upn"`
	PreferredUsername string   `json:"preferred_username"`
	Email             string   `json:"email"`
	Name              string   `json:"name"`
}

// clientAppID is the client application the token was issued to.
func (c entraClaims) clientAppID() string {
	if c.AuthorizedParty != "" {
		return c.AuthorizedParty
	}
	return c.AppID
}

// entraVerifier validates Entra ID access tokens for the PANDA MCP resource app:
// signature (tenant JWKS), issuer, tenant, audience, expiry and the delegated
// scope.
type entraVerifier struct {
	keys      oidc.KeySet
	tenantID  string
	issuers   []string
	audiences []string
	// scope is the scp value Entra puts into the token, e.g. "panda.read".
	scope string
	// scopePrefix turns a scp value into the fully qualified scope clients
	// request, e.g. "api://<client id>/" + "panda.read".
	scopePrefix string
	log         zerolog.Logger
}

func newEntraVerifier(cfg config, keys oidc.KeySet, log zerolog.Logger) *entraVerifier {
	return &entraVerifier{
		keys:     keys,
		tenantID: cfg.TenantID,
		// v2 tokens come from the first issuer, v1 tokens from the second. The
		// spike accepts both and records which one each client got.
		issuers: []string{
			"https://login.microsoftonline.com/" + cfg.TenantID + "/v2.0",
			"https://sts.windows.net/" + cfg.TenantID + "/",
		},
		audiences:   cfg.Audiences,
		scope:       cfg.Scope,
		scopePrefix: strings.TrimSuffix(cfg.AppIDURI, "/") + "/",
		log:         log,
	}
}

// fullScope is the scope clients must request and the one the server
// advertises, e.g. "api://<client id>/panda.read".
func (v *entraVerifier) fullScope() string { return v.scopePrefix + v.scope }

// Verify is an auth.TokenVerifier. A token without the scope is returned
// without it, so the middleware answers 403 insufficient_scope.
func (v *entraVerifier) Verify(ctx context.Context, token string, req *http.Request) (*auth.TokenInfo, error) {
	verifier := oidc.NewVerifier("", v.keys, &oidc.Config{
		// Issuer and audience are checked below against lists, so both token
		// versions and both audience forms (client ID, Application ID URI) work.
		SkipIssuerCheck:   true,
		SkipClientIDCheck: true,
	})
	idToken, err := verifier.Verify(ctx, token)
	if err != nil {
		return v.reject(req, "signature or expiry", err.Error())
	}
	if !slices.Contains(v.issuers, idToken.Issuer) {
		return v.reject(req, "issuer", idToken.Issuer)
	}
	if !slices.ContainsFunc(idToken.Audience, func(a string) bool { return slices.Contains(v.audiences, a) }) {
		return v.reject(req, "audience", strings.Join(idToken.Audience, ","))
	}

	var claims entraClaims
	if err := idToken.Claims(&claims); err != nil {
		return v.reject(req, "claims", err.Error())
	}
	if claims.TenantID != v.tenantID {
		return v.reject(req, "tenant", claims.TenantID)
	}
	var raw map[string]any
	if err := idToken.Claims(&raw); err != nil {
		return v.reject(req, "claims", err.Error())
	}

	// Report every scp value both short and fully qualified, so the
	// middleware's check against the advertised (full) scope passes.
	var scopes []string
	for _, s := range strings.Fields(claims.Scope) {
		scopes = append(scopes, s, v.scopePrefix+s)
	}

	// Record what the spike is about, without personal data: the values go
	// back to the signed-in user through whoami, not into the log.
	v.log.Info().
		Str("token_version", claims.Version).
		Str("issuer", idToken.Issuer).
		Strs("audience", idToken.Audience).
		Str("client_app_id", claims.clientAppID()).
		Str("scp", claims.Scope).
		Bool("has_upn", claims.UPN != "").
		Bool("has_preferred_username", claims.PreferredUsername != "").
		Bool("has_email", claims.Email != "").
		Str("user_agent", req.UserAgent()).
		Msg("token accepted")

	return &auth.TokenInfo{
		Scopes:     scopes,
		Expiration: idToken.Expiry,
		UserID:     claims.ObjectID,
		Extra: map[string]any{
			"claims":   raw,
			"issuer":   idToken.Issuer,
			"audience": idToken.Audience,
		},
	}, nil
}

func (v *entraVerifier) reject(req *http.Request, check, detail string) (*auth.TokenInfo, error) {
	v.log.Warn().
		Str("check", check).
		Str("detail", detail).
		Str("user_agent", req.UserAgent()).
		Msg("token rejected")
	return nil, fmt.Errorf("%w: %s", auth.ErrInvalidToken, check)
}
