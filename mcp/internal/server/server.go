// Package server wires the MCP endpoint and the health checks into one HTTP
// handler.
package server

import (
	"context"
	"encoding/json"
	"net/http"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/rs/zerolog"

	"panda/mcp/internal/identity"
	"panda/mcp/internal/toolset"
)

// instructions tell the model what the server is for. Clients may show them to
// the model when it decides which tools to use.
const instructions = `PANDA is the operations and maintenance database of ELI ERIC. ` +
	`It holds technical systems and their hierarchy, the equipment catalogue, locations and zones. ` +
	`All tools are read-only and return only data the signed-in user is allowed to see in PANDA.`

const readinessTimeout = 3 * time.Second

// Pinger checks that the PANDA REST API is reachable.
type Pinger interface {
	Ping(ctx context.Context) error
}

// Options configure the handler.
type Options struct {
	// Version is reported to clients as the server version.
	Version string
	// API is checked by the readiness endpoint.
	API Pinger
	// Logger receives the access log.
	Logger zerolog.Logger
	// Policy decides which tools each caller sees. Nil means no tools.
	Policy *toolset.Policy
	// Authenticate signs in requests to /mcp and puts the caller's identity
	// into the request context (see package identity). Nil means no sign-in:
	// callers have no identity and see no tools. Sign-in comes with BSD-19.
	Authenticate func(http.Handler) http.Handler
}

// NewMCPServer creates an MCP server with the given tools.
func NewMCPServer(version string, tools []toolset.Tool) *mcp.Server {
	server := mcp.NewServer(&mcp.Implementation{
		Name:    "panda-mcp",
		Title:   "ELI PANDA",
		Version: version,
	}, &mcp.ServerOptions{
		Instructions: instructions,
		// Advertise tools even when the caller may see none, and leave out the
		// logging capability, which is deprecated as of 2026-07-28.
		Capabilities: &mcp.ServerCapabilities{Tools: &mcp.ToolCapabilities{}},
	})
	for _, tool := range tools {
		tool.AddTo(server)
	}
	return server
}

// NewHandler returns the HTTP handler of the service:
//
//   - /mcp: the MCP endpoint (Streamable HTTP, stateless)
//   - /healthz: liveness, always 200 while the process serves requests
//   - /readyz: readiness, 200 only when the PANDA REST API is reachable
func NewHandler(opts Options) http.Handler {
	servers := newServerPool(opts.Version)

	// In stateless mode the SDK asks for a server on every request, so each
	// caller gets a server holding exactly the tools it may see. Tools it may
	// not see aren't registered and fail like unknown tools.
	getServer := func(r *http.Request) *mcp.Server {
		return servers.get(toolset.FromContext(r.Context()))
	}

	// Stateless serves protocol 2026-07-28 and still answers 2025-11-25
	// clients on the same endpoint. JSON responses instead of SSE streams keep
	// reverse proxies simple; no tool needs streaming.
	var mcpHandler http.Handler = mcp.NewStreamableHTTPHandler(getServer,
		&mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true})
	mcpHandler = withVisibleTools(opts.Policy, mcpHandler)
	if opts.Authenticate != nil {
		mcpHandler = opts.Authenticate(mcpHandler)
	}

	mux := http.NewServeMux()
	mux.Handle("/mcp", originProtection().Handler(mcpHandler))
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	})
	mux.HandleFunc("GET /readyz", readiness(opts.API, opts.Logger))

	return accessLog(opts.Logger, mux)
}

// withVisibleTools works out once per request which tools the signed-in caller
// may see and records them in the request context: getServer picks the
// caller's server by them, and tools that span toolsets check them.
func withVisibleTools(policy *toolset.Policy, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		visible := policy.ToolsFor(identity.FromContext(r.Context()))
		next.ServeHTTP(w, r.WithContext(toolset.NewContext(r.Context(), visible)))
	})
}

// originProtection rejects browser requests coming from another origin with
// 403, as the MCP transport spec requires. Requests without an Origin or
// Sec-Fetch-Site header (Claude and ChatGPT call from their servers) pass.
// DNS rebinding through localhost is blocked separately by the SDK.
func originProtection() *http.CrossOriginProtection {
	protection := http.NewCrossOriginProtection()
	protection.SetDenyHandler(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "cross-origin request rejected", http.StatusForbidden)
	}))
	return protection
}

func readiness(api Pinger, logger zerolog.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), readinessTimeout)
		defer cancel()

		if err := api.Ping(ctx); err != nil {
			logger.Warn().Err(err).Msg("readiness check failed: PANDA API unreachable")
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{"status": "unavailable"})
			return
		}
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	}
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	// The status is already sent; if the client has gone away there is
	// nobody left to report an encoding error to.
	_ = json.NewEncoder(w).Encode(body)
}
