package auth

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"panda/mcp/internal/identity"
	"panda/mcp/internal/pandaapi"
	"panda/mcp/internal/server"
	"panda/mcp/internal/toolset"
)

type fakeUsers struct {
	user pandaapi.User
	err  error
}

func (f fakeUsers) CurrentUser(context.Context, string) (pandaapi.User, error) {
	return f.user, f.err
}

func TestResolveDevIdentity(t *testing.T) {
	users := fakeUsers{user: pandaapi.User{UID: "u-1", Roles: []string{"basics", "systems-view"}}}

	id, err := ResolveDevIdentity(context.Background(), users, "dev-token", "dev")
	require.NoError(t, err)

	assert.Equal(t, &identity.Identity{
		UserUID:  "u-1",
		Roles:    []string{"basics", "systems-view"},
		Client:   "dev",
		APIToken: "dev-token",
	}, id)
}

func TestResolveDevIdentity_Errors(t *testing.T) {
	for name, tc := range map[string]struct {
		users fakeUsers
		want  string
	}{
		"token rejected":  {fakeUsers{err: pandaapi.ErrUnauthorized}, "rejected PANDA_MCP_DEV_TOKEN"},
		"api unreachable": {fakeUsers{err: errors.New("connection refused")}, "connection refused"},
		"no user":         {fakeUsers{}, "returned no user"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := ResolveDevIdentity(context.Background(), tc.users, "dev-token", "dev")
			assert.ErrorContains(t, err, tc.want)
		})
	}
}

func TestDevSignIn_RemoteAddress(t *testing.T) {
	id := &identity.Identity{UserUID: "u-1"}

	for remoteAddr, want := range map[string]int{
		"127.0.0.1:52000":    http.StatusOK,
		"[::1]:52000":        http.StatusOK,
		"203.0.113.7:52000":  http.StatusForbidden,
		"10.0.0.5:52000":     http.StatusForbidden,
		"[2001:db8::1]:5200": http.StatusForbidden,
		"garbage":            http.StatusForbidden,
	} {
		t.Run(remoteAddr, func(t *testing.T) {
			var seen *identity.Identity
			handler := DevSignIn(id)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				seen = identity.FromContext(r.Context())
			}))

			req := httptest.NewRequest(http.MethodPost, "/mcp", nil)
			req.RemoteAddr = remoteAddr
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)

			assert.Equal(t, want, rec.Code)
			if want == http.StatusOK {
				assert.Same(t, id, seen, "the request carries the dev identity")
			} else {
				assert.Nil(t, seen, "rejected requests never reach the MCP handler")
			}
		})
	}
}

// TestDevSignIn_ShowsToolsForTheDevUsersRoles runs the dev sign-in in front of
// the real handler: the dev user sees exactly the tools of their roles.
func TestDevSignIn_ShowsToolsForTheDevUsersRoles(t *testing.T) {
	noop := func(context.Context, *mcp.CallToolRequest, struct{}) (*mcp.CallToolResult, any, error) {
		return &mcp.CallToolResult{}, nil, nil
	}
	catalog := []toolset.Tool{
		toolset.New(toolset.Systems, []string{"systems-view"},
			&mcp.Tool{Name: "systems_search", Annotations: toolset.ReadOnlyAnnotations("Search systems")}, noop),
		toolset.New(toolset.Catalogue, []string{"catalogue-view"},
			&mcp.Tool{Name: "catalogue_items_search", Annotations: toolset.ReadOnlyAnnotations("Search catalogue")}, noop),
	}
	policy, err := toolset.NewPolicy(catalog, toolset.All, nil)
	require.NoError(t, err)

	id, err := ResolveDevIdentity(context.Background(),
		fakeUsers{user: pandaapi.User{UID: "u-1", Roles: []string{"basics", "systems-view"}}}, "dev-token", "dev")
	require.NoError(t, err)

	ts := httptest.NewServer(server.NewHandler(server.Options{
		Version:      "test",
		Logger:       zerolog.Nop(),
		Policy:       policy,
		Authenticate: DevSignIn(id),
	}))
	t.Cleanup(ts.Close)

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	session, err := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "0"}, nil).
		Connect(ctx, &mcp.StreamableClientTransport{Endpoint: ts.URL + "/mcp"}, nil)
	require.NoError(t, err)
	t.Cleanup(func() { _ = session.Close() })

	tools, err := session.ListTools(ctx, nil)
	require.NoError(t, err)
	require.Len(t, tools.Tools, 1)
	assert.Equal(t, "systems_search", tools.Tools[0].Name)
}
