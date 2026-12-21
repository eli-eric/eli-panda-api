// Command entra-spike is the throwaway server of the BSD-24 spike: can Claude
// and ChatGPT sign a user in to a PANDA MCP server through Entra ID?
//
// It serves one tool, whoami, which returns the claims of the validated access
// token, plus the protected resource metadata (RFC 9728) that points clients
// to the ELI tenant. It holds no PANDA data and no client secrets: those are
// entered in the Claude and ChatGPT connector settings.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/joho/godotenv"
	"github.com/modelcontextprotocol/go-sdk/auth"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/modelcontextprotocol/go-sdk/oauthex"
	"github.com/rs/zerolog"
)

var version = "dev"

type config struct {
	Port string
	// PublicURL is where clients reach the server, e.g.
	// https://mcp-dev.panda.eli-beams.eu. The MCP endpoint is PublicURL + /mcp.
	PublicURL string
	TenantID  string
	// Audiences are the accepted aud values: the resource app's client ID
	// (v2 tokens) and/or its Application ID URI (v1 tokens).
	Audiences []string
	// AppIDURI is the resource app's Application ID URI, e.g. api://<client id>.
	AppIDURI string
	// Scope is the delegated scope, as it appears in scp.
	Scope string
	// ASMetadata says which authorization server the protected resource
	// metadata names:
	//   - "entra" (default): the tenant's v2 issuer, so clients read Entra's
	//     own openid-configuration.
	//   - "local": this server, which serves authorization server metadata
	//     (RFC 8414) that points to Entra's authorize and token endpoints and,
	//     unlike Entra's, declares PKCE S256. For clients that refuse an
	//     authorization server without code_challenge_methods_supported.
	ASMetadata string
}

const (
	asMetadataEntra = "entra"
	asMetadataLocal = "local"
)

func loadConfig() (config, error) {
	_ = godotenv.Load()
	cfg := config{
		Port:       envOr("SPIKE_PORT", "50011"),
		PublicURL:  strings.TrimSuffix(os.Getenv("SPIKE_PUBLIC_URL"), "/"),
		TenantID:   os.Getenv("ENTRA_TENANT_ID"),
		AppIDURI:   os.Getenv("ENTRA_APP_ID_URI"),
		Scope:      envOr("ENTRA_SCOPE", "panda.read"),
		ASMetadata: envOr("SPIKE_AS_METADATA", asMetadataEntra),
	}
	if cfg.ASMetadata != asMetadataEntra && cfg.ASMetadata != asMetadataLocal {
		return cfg, fmt.Errorf("SPIKE_AS_METADATA must be %q or %q", asMetadataEntra, asMetadataLocal)
	}
	for _, a := range strings.Split(os.Getenv("ENTRA_AUDIENCES"), ",") {
		if a = strings.TrimSpace(a); a != "" {
			cfg.Audiences = append(cfg.Audiences, a)
		}
	}
	var missing []string
	for name, v := range map[string]string{
		"SPIKE_PUBLIC_URL": cfg.PublicURL, "ENTRA_TENANT_ID": cfg.TenantID, "ENTRA_APP_ID_URI": cfg.AppIDURI,
	} {
		if v == "" {
			missing = append(missing, name)
		}
	}
	if len(cfg.Audiences) == 0 {
		missing = append(missing, "ENTRA_AUDIENCES")
	}
	if len(missing) > 0 {
		return cfg, fmt.Errorf("missing configuration: %s", strings.Join(missing, ", "))
	}
	return cfg, nil
}

func envOr(name, fallback string) string {
	if v := os.Getenv(name); v != "" {
		return v
	}
	return fallback
}

func main() {
	log := zerolog.New(os.Stdout).With().Timestamp().Logger()
	cfg, err := loadConfig()
	if err != nil {
		log.Fatal().Err(err).Msg("configuration")
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	keys := oidc.NewRemoteKeySet(ctx, "https://login.microsoftonline.com/"+cfg.TenantID+"/discovery/v2.0/keys")
	srv := &http.Server{
		Addr:              ":" + cfg.Port,
		Handler:           newHandler(cfg, newEntraVerifier(cfg, keys, log), log),
		ReadHeaderTimeout: 10 * time.Second,
	}
	go func() {
		<-ctx.Done()
		shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutdown)
	}()

	log.Info().Str("version", version).Str("addr", srv.Addr).Str("resource", cfg.PublicURL+"/mcp").
		Str("as_metadata", cfg.ASMetadata).Str("scope", cfg.AppIDURI+"/"+cfg.Scope).Msg("entra-spike listening")
	if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Fatal().Err(err).Msg("server")
	}
}

// newHandler wires the endpoints:
//
//	/mcp                                      MCP, Streamable HTTP, stateless; bearer token required
//	/.well-known/oauth-protected-resource/mcp protected resource metadata (RFC 9728, path form)
//	/.well-known/oauth-protected-resource     the same, for clients that only try the root
//	/.well-known/oauth-authorization-server   authorization server metadata, only with SPIKE_AS_METADATA=local
//	/.well-known/openid-configuration         the same
//	/healthz                                  liveness
func newHandler(cfg config, verifier *entraVerifier, log zerolog.Logger) http.Handler {
	resource := cfg.PublicURL + "/mcp"
	metadataURL := cfg.PublicURL + "/.well-known/oauth-protected-resource/mcp"
	authServer := "https://login.microsoftonline.com/" + cfg.TenantID + "/v2.0"
	if cfg.ASMetadata == asMetadataLocal {
		authServer = cfg.PublicURL
	}

	metadata := auth.ProtectedResourceMetadataHandler(&oauthex.ProtectedResourceMetadata{
		Resource:               resource,
		AuthorizationServers:   []string{authServer},
		ScopesSupported:        []string{verifier.fullScope()},
		BearerMethodsSupported: []string{"header"},
		ResourceName:           "PANDA MCP (dev, sign-in spike)",
	})

	server := mcp.NewServer(&mcp.Implementation{Name: "panda-mcp-entra-spike", Version: version}, nil)
	mcp.AddTool(server, &mcp.Tool{
		Name:        "whoami",
		Description: "Shows who you are signed in as: the claims of your Entra ID access token. Contains no PANDA data.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true},
	}, whoami(log))

	mcpHandler := mcp.NewStreamableHTTPHandler(
		func(*http.Request) *mcp.Server { return server },
		&mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true},
	)
	requireToken := auth.RequireBearerToken(verifier.Verify, &auth.RequireBearerTokenOptions{
		ResourceMetadataURL: metadataURL,
		Scopes:              []string{verifier.fullScope()},
		ClockSkew:           time.Minute,
	})

	mux := http.NewServeMux()
	mux.Handle("/mcp", requireToken(mcpHandler))
	mux.Handle("/.well-known/oauth-protected-resource/mcp", metadata)
	mux.Handle("/.well-known/oauth-protected-resource", metadata)
	if cfg.ASMetadata == asMetadataLocal {
		asMetadata := authServerMetadata(cfg, verifier.fullScope())
		mux.Handle("GET /.well-known/oauth-authorization-server", asMetadata)
		mux.Handle("GET /.well-known/openid-configuration", asMetadata)
	}
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"status":"ok"}`))
	})
	return logRequests(log, mux)
}

// authServerMetadata serves RFC 8414 metadata that names this server as the
// issuer and Entra's endpoints for everything else. Clients send the user to
// Entra and exchange the code with Entra: this server sees neither the code
// nor the client secret. The access tokens are still Entra's (issuer
// login.microsoftonline.com), which clients don't check.
func authServerMetadata(cfg config, scope string) http.Handler {
	entra := "https://login.microsoftonline.com/" + cfg.TenantID
	body, err := json.Marshal(map[string]any{
		"issuer":                                cfg.PublicURL,
		"authorization_endpoint":                entra + "/oauth2/v2.0/authorize",
		"token_endpoint":                        entra + "/oauth2/v2.0/token",
		"jwks_uri":                              entra + "/discovery/v2.0/keys",
		"response_types_supported":              []string{"code"},
		"response_modes_supported":              []string{"query"},
		"grant_types_supported":                 []string{"authorization_code", "refresh_token"},
		"code_challenge_methods_supported":      []string{"S256"},
		"token_endpoint_auth_methods_supported": []string{"client_secret_post", "client_secret_basic", "none"},
		// No openid/profile/email: ChatGPT requests every OpenID scope listed
		// here, and the spike needs no ID token. offline_access makes Claude
		// and ChatGPT ask for a refresh token.
		"scopes_supported": []string{scope, "offline_access"},
	})
	if err != nil {
		panic(err) // static content
	}
	return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Access-Control-Allow-Origin", "*")
		_, _ = w.Write(body)
	})
}

type whoamiInput struct{}

type whoamiOutput struct {
	// Claims are all claims of the access token, as Entra issued them.
	Claims             map[string]any `json:"claims"`
	Issuer             string         `json:"issuer"`
	Audience           []string       `json:"audience"`
	Scopes             []string       `json:"scopes"`
	MCPProtocolVersion string         `json:"mcpProtocolVersion"`
	UserAgent          string         `json:"userAgent"`
}

func whoami(log zerolog.Logger) mcp.ToolHandlerFor[whoamiInput, whoamiOutput] {
	return func(_ context.Context, req *mcp.CallToolRequest, _ whoamiInput) (*mcp.CallToolResult, whoamiOutput, error) {
		info := req.Extra.TokenInfo
		if info == nil {
			return nil, whoamiOutput{}, errors.New("not signed in")
		}
		out := whoamiOutput{Scopes: info.Scopes}
		out.Claims, _ = info.Extra["claims"].(map[string]any)
		out.Issuer, _ = info.Extra["issuer"].(string)
		out.Audience, _ = info.Extra["audience"].([]string)
		if req.Extra.Header != nil {
			out.MCPProtocolVersion = req.Extra.Header.Get("Mcp-Protocol-Version")
			out.UserAgent = req.Extra.Header.Get("User-Agent")
		}
		log.Info().Str("protocol", out.MCPProtocolVersion).Str("user_agent", out.UserAgent).Msg("whoami called")

		summary := fmt.Sprintf("Signed in as %s (oid %s), token v%s issued to client app %s, scopes %s.",
			firstNonEmpty(out.Claims, "preferred_username", "upn", "email", "name"),
			stringClaim(out.Claims, "oid"), stringClaim(out.Claims, "ver"),
			firstNonEmpty(out.Claims, "azp", "appid"), stringClaim(out.Claims, "scp"))
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: summary}}}, out, nil
	}
}

func stringClaim(claims map[string]any, name string) string {
	s, _ := claims[name].(string)
	return s
}

func firstNonEmpty(claims map[string]any, names ...string) string {
	for _, n := range names {
		if s := stringClaim(claims, n); s != "" {
			return s
		}
	}
	return "(unknown)"
}

// logRequests logs every request, with what the spike records about the
// clients: the MCP protocol version, the JSON-RPC method and, on initialize,
// the client's name and requested protocol version. Discovery requests to
// paths this server doesn't serve are logged too (status 404), to see what
// each client probes.
func logRequests(log zerolog.Logger, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		event := log.Info().
			Str("method", r.Method).
			Str("path", r.URL.Path).
			Str("mcp_protocol_version", r.Header.Get("Mcp-Protocol-Version")).
			Str("user_agent", r.UserAgent()).
			Bool("has_bearer", strings.HasPrefix(strings.ToLower(r.Header.Get("Authorization")), "bearer "))
		if r.Method == http.MethodPost && r.URL.Path == "/mcp" {
			addJSONRPCFields(r, event)
		}
		next.ServeHTTP(rec, r)
		event.Int("status", rec.status).Dur("duration", time.Since(start)).Msg("request")
	})
}

// addJSONRPCFields reads the request body (up to 64 KiB), logs the JSON-RPC
// method and initialize parameters, and puts the body back.
func addJSONRPCFields(r *http.Request, event *zerolog.Event) {
	body, err := io.ReadAll(io.LimitReader(r.Body, 64<<10))
	if err != nil {
		return
	}
	r.Body = io.NopCloser(io.MultiReader(bytes.NewReader(body), r.Body))
	var msg struct {
		Method string `json:"method"`
		Params struct {
			ProtocolVersion string `json:"protocolVersion"`
			ClientInfo      struct {
				Name    string `json:"name"`
				Version string `json:"version"`
			} `json:"clientInfo"`
		} `json:"params"`
	}
	if json.Unmarshal(body, &msg) != nil {
		return
	}
	event.Str("rpc_method", msg.Method)
	if msg.Method == "initialize" {
		event.Str("init_protocol_version", msg.Params.ProtocolVersion).
			Str("client_name", msg.Params.ClientInfo.Name).
			Str("client_version", msg.Params.ClientInfo.Version)
	}
}

type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (s *statusRecorder) WriteHeader(code int) {
	s.status = code
	s.ResponseWriter.WriteHeader(code)
}
