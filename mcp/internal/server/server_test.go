package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type fakeAPI struct{ err error }

func (f fakeAPI) Ping(context.Context) error { return f.err }

func newTestServer(t *testing.T, api Pinger) *httptest.Server {
	t.Helper()
	ts := httptest.NewServer(NewHandler(Options{
		Version: "test",
		API:     api,
		Logger:  zerolog.Nop(),
	}))
	t.Cleanup(ts.Close)
	return ts
}

// do sends req and closes the response body when the test ends.
func do(t *testing.T, req *http.Request) *http.Response {
	t.Helper()
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	t.Cleanup(func() { _ = resp.Body.Close() })
	return resp
}

func get(t *testing.T, url string) *http.Response {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, url, nil)
	require.NoError(t, err)
	return do(t, req)
}

func postMCP(t *testing.T, url, body string, headers map[string]string) *http.Response {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, url+"/mcp", strings.NewReader(body))
	require.NoError(t, err)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	for key, value := range headers {
		req.Header.Set(key, value)
	}
	return do(t, req)
}

func TestHealthz(t *testing.T) {
	ts := newTestServer(t, fakeAPI{err: errors.New("down")})

	resp := get(t, ts.URL+"/healthz")
	assert.Equal(t, http.StatusOK, resp.StatusCode, "liveness does not depend on the API")
}

func TestReadyz(t *testing.T) {
	for name, tc := range map[string]struct {
		api  Pinger
		want int
	}{
		"api reachable":   {fakeAPI{}, http.StatusOK},
		"api unreachable": {fakeAPI{err: errors.New("connection refused")}, http.StatusServiceUnavailable},
	} {
		t.Run(name, func(t *testing.T) {
			resp := get(t, newTestServer(t, tc.api).URL+"/readyz")
			assert.Equal(t, tc.want, resp.StatusCode)
		})
	}
}

// TestMCP_Protocol20260728 connects with the SDK client, which negotiates the
// newest protocol revision, and checks server/discover and tools/list.
func TestMCP_Protocol20260728(t *testing.T) {
	ts := newTestServer(t, fakeAPI{})
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	client := mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "0"}, nil)
	session, err := client.Connect(ctx, &mcp.StreamableClientTransport{Endpoint: ts.URL + "/mcp"}, nil)
	require.NoError(t, err)
	t.Cleanup(func() { _ = session.Close() })

	discover, err := session.Discover(ctx, nil)
	require.NoError(t, err, "server/discover only exists in 2026-07-28, so this proves the new protocol")
	assert.Contains(t, discover.SupportedVersions, "2026-07-28")
	assert.Contains(t, discover.SupportedVersions, "2025-11-25")
	assert.NotEmpty(t, discover.Instructions)

	capabilities, err := json.Marshal(discover.Capabilities)
	require.NoError(t, err)
	assert.JSONEq(t, `{"tools":{}}`, string(capabilities),
		"tools are advertised; the deprecated logging capability is not")

	tools, err := session.ListTools(ctx, nil)
	require.NoError(t, err)
	assert.Empty(t, tools.Tools, "no toolsets are registered yet")
}

// TestMCP_Protocol20251125 sends a raw 2025-11-25 initialize request, as a
// client that doesn't know the new revision would.
func TestMCP_Protocol20251125(t *testing.T) {
	ts := newTestServer(t, fakeAPI{})

	resp := postMCP(t, ts.URL, `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{`+
		`"protocolVersion":"2025-11-25","capabilities":{},`+
		`"clientInfo":{"name":"legacy-client","version":"0"}}}`, nil)
	require.Equal(t, http.StatusOK, resp.StatusCode)

	var rpc struct {
		Result struct {
			ProtocolVersion string `json:"protocolVersion"`
			ServerInfo      struct {
				Name string `json:"name"`
			} `json:"serverInfo"`
		} `json:"result"`
	}
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&rpc))
	assert.Equal(t, "2025-11-25", rpc.Result.ProtocolVersion)
	assert.Equal(t, "panda-mcp", rpc.Result.ServerInfo.Name)
}

func TestMCP_RejectsCrossOriginBrowserRequests(t *testing.T) {
	ts := newTestServer(t, fakeAPI{})

	resp := postMCP(t, ts.URL, `{}`, map[string]string{
		"Origin":         "https://attacker.example",
		"Sec-Fetch-Site": "cross-site",
	})
	assert.Equal(t, http.StatusForbidden, resp.StatusCode)
}

func TestMCP_GetIsNotAllowed(t *testing.T) {
	ts := newTestServer(t, fakeAPI{})

	resp := get(t, ts.URL+"/mcp")
	assert.Equal(t, http.StatusMethodNotAllowed, resp.StatusCode, "stateless servers have no GET stream")
}
