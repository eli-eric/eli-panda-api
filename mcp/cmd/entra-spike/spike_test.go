package main

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/go-jose/go-jose/v4"
	"github.com/go-jose/go-jose/v4/jwt"
	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	testTenant   = "11111111-1111-1111-1111-111111111111"
	testClientID = "22222222-2222-2222-2222-222222222222"
	testAppIDURI = "api://" + testClientID
	testPublic   = "https://mcp.example.test"
)

var testConfig = config{
	PublicURL:  testPublic,
	TenantID:   testTenant,
	Audiences:  []string{testClientID, testAppIDURI},
	AppIDURI:   testAppIDURI,
	Scope:      "panda.read",
	ASMetadata: asMetadataEntra,
}

func newTestServer(t *testing.T, key *rsa.PrivateKey) *httptest.Server {
	t.Helper()
	return newTestServerWith(t, key, testConfig)
}

func newTestServerWith(t *testing.T, key *rsa.PrivateKey, cfg config) *httptest.Server {
	t.Helper()
	keys := &oidc.StaticKeySet{PublicKeys: []crypto.PublicKey{&key.PublicKey}}
	srv := httptest.NewServer(newHandler(cfg, newEntraVerifier(cfg, keys, zerolog.Nop()), zerolog.Nop()))
	t.Cleanup(srv.Close)
	return srv
}

func newKey(t *testing.T) *rsa.PrivateKey {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	return key
}

func sign(t *testing.T, key *rsa.PrivateKey, claims map[string]any) string {
	t.Helper()
	signer, err := jose.NewSigner(jose.SigningKey{Algorithm: jose.RS256, Key: key},
		(&jose.SignerOptions{}).WithType("JWT").WithHeader("kid", "test-key"))
	require.NoError(t, err)
	token, err := jwt.Signed(signer).Claims(claims).Serialize()
	require.NoError(t, err)
	return token
}

// v2Claims are the claims of an Entra v2 access token for the resource app.
func v2Claims() map[string]any {
	now := time.Now()
	return map[string]any{
		"iss":                "https://login.microsoftonline.com/" + testTenant + "/v2.0",
		"aud":                testClientID,
		"tid":                testTenant,
		"ver":                "2.0",
		"oid":                "33333333-3333-3333-3333-333333333333",
		"azp":                "44444444-4444-4444-4444-444444444444",
		"scp":                "panda.read",
		"preferred_username": "jane.doe@example.test",
		"name":               "Jane Doe",
		"iat":                now.Unix(),
		"nbf":                now.Unix(),
		"exp":                now.Add(time.Hour).Unix(),
	}
}

// callWhoami posts a tools/call of whoami, as a stateless client does.
func callWhoami(t *testing.T, srv *httptest.Server, token string) (*http.Response, string) {
	t.Helper()
	body := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"whoami","arguments":{}}}`
	req, err := http.NewRequest(http.MethodPost, srv.URL+"/mcp", strings.NewReader(body))
	require.NoError(t, err)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	req.Header.Set("Mcp-Protocol-Version", "2025-11-25")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	defer resp.Body.Close()
	out, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	return resp, string(out)
}

func TestProtectedResourceMetadata(t *testing.T) {
	srv := newTestServer(t, newKey(t))
	for _, path := range []string{"/.well-known/oauth-protected-resource/mcp", "/.well-known/oauth-protected-resource"} {
		resp, err := http.Get(srv.URL + path)
		require.NoError(t, err)
		var meta map[string]any
		require.NoError(t, json.NewDecoder(resp.Body).Decode(&meta))
		resp.Body.Close()

		assert.Equal(t, http.StatusOK, resp.StatusCode, path)
		assert.Equal(t, testPublic+"/mcp", meta["resource"], path)
		assert.Equal(t, []any{"https://login.microsoftonline.com/" + testTenant + "/v2.0"}, meta["authorization_servers"], path)
		assert.Equal(t, []any{testAppIDURI + "/panda.read"}, meta["scopes_supported"], path)
	}
}

func getJSON(t *testing.T, url string) (int, map[string]any) {
	t.Helper()
	resp, err := http.Get(url)
	require.NoError(t, err)
	defer resp.Body.Close()
	var body map[string]any
	if resp.StatusCode == http.StatusOK {
		require.NoError(t, json.NewDecoder(resp.Body).Decode(&body))
	}
	return resp.StatusCode, body
}

func TestLocalAuthServerMetadata(t *testing.T) {
	entra := testConfig
	status, _ := getJSON(t, newTestServerWith(t, newKey(t), entra).URL+"/.well-known/oauth-authorization-server")
	assert.Equal(t, http.StatusNotFound, status, "entra mode serves no authorization server metadata")

	local := testConfig
	local.ASMetadata = asMetadataLocal
	srv := newTestServerWith(t, newKey(t), local)

	_, prm := getJSON(t, srv.URL+"/.well-known/oauth-protected-resource/mcp")
	assert.Equal(t, []any{testPublic}, prm["authorization_servers"])

	for _, path := range []string{"/.well-known/oauth-authorization-server", "/.well-known/openid-configuration"} {
		status, meta := getJSON(t, srv.URL+path)
		require.Equal(t, http.StatusOK, status, path)
		assert.Equal(t, testPublic, meta["issuer"], path)
		assert.Equal(t, "https://login.microsoftonline.com/"+testTenant+"/oauth2/v2.0/authorize", meta["authorization_endpoint"], path)
		assert.Equal(t, "https://login.microsoftonline.com/"+testTenant+"/oauth2/v2.0/token", meta["token_endpoint"], path)
		assert.Equal(t, []any{"S256"}, meta["code_challenge_methods_supported"], path)
		assert.Equal(t, []any{testAppIDURI + "/panda.read", "offline_access"}, meta["scopes_supported"], path)
		assert.NotContains(t, meta, "authorization_response_iss_parameter_supported", path)
	}
}

func TestMCPWithoutTokenChallenges(t *testing.T) {
	srv := newTestServer(t, newKey(t))
	resp, _ := callWhoami(t, srv, "")

	assert.Equal(t, http.StatusUnauthorized, resp.StatusCode)
	challenge := resp.Header.Get("WWW-Authenticate")
	assert.Contains(t, challenge, `resource_metadata="`+testPublic+`/.well-known/oauth-protected-resource/mcp"`)
	assert.Contains(t, challenge, `scope="`+testAppIDURI+`/panda.read"`)
}

func TestWhoamiReturnsTokenClaims(t *testing.T) {
	key := newKey(t)
	srv := newTestServer(t, key)
	resp, body := callWhoami(t, srv, sign(t, key, v2Claims()))
	require.Equal(t, http.StatusOK, resp.StatusCode, body)

	var rpc struct {
		Result struct {
			IsError           bool         `json:"isError"`
			StructuredContent whoamiOutput `json:"structuredContent"`
			Content           []struct {
				Text string `json:"text"`
			} `json:"content"`
		} `json:"result"`
	}
	require.NoError(t, json.Unmarshal([]byte(body), &rpc), body)
	out := rpc.Result.StructuredContent
	assert.False(t, rpc.Result.IsError)
	assert.Equal(t, "33333333-3333-3333-3333-333333333333", out.Claims["oid"])
	assert.Equal(t, "jane.doe@example.test", out.Claims["preferred_username"])
	assert.Equal(t, "https://login.microsoftonline.com/"+testTenant+"/v2.0", out.Issuer)
	assert.Equal(t, []string{testClientID}, out.Audience)
	assert.Equal(t, "2025-11-25", out.MCPProtocolVersion)
	require.Len(t, rpc.Result.Content, 1)
	assert.Contains(t, rpc.Result.Content[0].Text, "jane.doe@example.test")
	assert.Contains(t, rpc.Result.Content[0].Text, "44444444-4444-4444-4444-444444444444")
}

func TestTokenChecks(t *testing.T) {
	key := newKey(t)
	srv := newTestServer(t, key)

	tests := []struct {
		name   string
		change func(c map[string]any)
		key    *rsa.PrivateKey
		status int
	}{
		{name: "v2 token", change: func(map[string]any) {}, status: http.StatusOK},
		{name: "v1 token", change: func(c map[string]any) {
			c["iss"] = "https://sts.windows.net/" + testTenant + "/"
			c["aud"] = testAppIDURI
			c["ver"] = "1.0"
			delete(c, "azp")
			c["appid"] = "44444444-4444-4444-4444-444444444444"
		}, status: http.StatusOK},
		{name: "other audience", change: func(c map[string]any) { c["aud"] = "00000003-0000-0000-c000-000000000000" }, status: http.StatusUnauthorized},
		{name: "other tenant's issuer", change: func(c map[string]any) {
			c["iss"] = "https://login.microsoftonline.com/99999999-9999-9999-9999-999999999999/v2.0"
		}, status: http.StatusUnauthorized},
		{name: "tid differs from issuer", change: func(c map[string]any) { c["tid"] = "99999999-9999-9999-9999-999999999999" }, status: http.StatusUnauthorized},
		{name: "expired", change: func(c map[string]any) {
			c["iat"] = time.Now().Add(-3 * time.Hour).Unix()
			c["nbf"] = time.Now().Add(-3 * time.Hour).Unix()
			c["exp"] = time.Now().Add(-2 * time.Hour).Unix()
		}, status: http.StatusUnauthorized},
		{name: "signed by another key", change: func(map[string]any) {}, key: newKey(t), status: http.StatusUnauthorized},
		{name: "without panda.read", change: func(c map[string]any) { c["scp"] = "User.Read" }, status: http.StatusForbidden},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			claims := v2Claims()
			tt.change(claims)
			signingKey := key
			if tt.key != nil {
				signingKey = tt.key
			}
			resp, body := callWhoami(t, srv, sign(t, signingKey, claims))
			assert.Equal(t, tt.status, resp.StatusCode, body)
		})
	}
}
