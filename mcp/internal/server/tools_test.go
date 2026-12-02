package server

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"panda/mcp/internal/identity"
	"panda/mcp/internal/toolset"
)

func echoTool(set, name string, anyRole ...string) toolset.Tool {
	return toolset.New(set, anyRole, &mcp.Tool{
		Name:        name,
		Description: "test tool",
		Annotations: toolset.ReadOnlyAnnotations(name),
	}, func(context.Context, *mcp.CallToolRequest, struct{}) (*mcp.CallToolResult, any, error) {
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "called " + name}}}, nil, nil
	})
}

// visibilityTool answers with the names of the tools the caller may see, as
// the server recorded them in the request context.
func visibilityTool(set, name string, anyRole ...string) toolset.Tool {
	return toolset.New(set, anyRole, &mcp.Tool{
		Name:        name,
		Description: "test tool",
		Annotations: toolset.ReadOnlyAnnotations(name),
	}, func(ctx context.Context, _ *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, any, error) {
		names := []string{}
		for _, tool := range toolset.FromContext(ctx) {
			names = append(names, tool.Name())
		}
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: strings.Join(names, ",")}}}, nil, nil
	})
}

var testCatalog = []toolset.Tool{
	visibilityTool(toolset.Search, "search", "basics"),
	echoTool(toolset.Systems, "systems_search", "systems-view"),
	echoTool(toolset.Catalogue, "catalogue_items_search", "catalogue-view"),
}

// testAuthenticate stands in for sign-in (BSD-19): it takes the identity from
// test headers. Requests without X-Test-Roles have no identity.
func testAuthenticate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if roles := r.Header.Get("X-Test-Roles"); roles != "" {
			id := &identity.Identity{Roles: strings.Split(roles, ","), Client: r.Header.Get("X-Test-Client")}
			r = r.WithContext(identity.NewContext(r.Context(), id))
		}
		next.ServeHTTP(w, r)
	})
}

// headerTransport adds fixed headers to every request of the MCP client.
type headerTransport map[string]string

func (h headerTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	for key, value := range h {
		r.Header.Set(key, value)
	}
	return http.DefaultTransport.RoundTrip(r)
}

func connect(t *testing.T, enabled []string, profiles map[string][]string, headers map[string]string) *mcp.ClientSession {
	t.Helper()
	policy, err := toolset.NewPolicy(testCatalog, enabled, profiles)
	require.NoError(t, err)

	ts := httptest.NewServer(NewHandler(Options{
		Version:      "test",
		API:          fakeAPI{},
		Logger:       zerolog.Nop(),
		Policy:       policy,
		Authenticate: testAuthenticate,
	}))
	t.Cleanup(ts.Close)

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	t.Cleanup(cancel)

	client := mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "0"}, nil)
	session, err := client.Connect(ctx, &mcp.StreamableClientTransport{
		Endpoint:   ts.URL + "/mcp",
		HTTPClient: &http.Client{Transport: headerTransport(headers)},
	}, nil)
	require.NoError(t, err)
	t.Cleanup(func() { _ = session.Close() })
	return session
}

func listToolNames(t *testing.T, session *mcp.ClientSession) []string {
	t.Helper()
	result, err := session.ListTools(context.Background(), nil)
	require.NoError(t, err)

	names := []string{}
	for _, tool := range result.Tools {
		names = append(names, tool.Name)
	}
	return names
}

func TestTools_VisibleByRole(t *testing.T) {
	session := connect(t, toolset.All, nil, map[string]string{"X-Test-Roles": "basics,systems-view"})

	assert.ElementsMatch(t, []string{"search", "systems_search"}, listToolNames(t, session),
		"no catalogue tools without catalogue-view")

	result, err := session.CallTool(context.Background(), &mcp.CallToolParams{Name: "systems_search"})
	require.NoError(t, err)
	assert.Equal(t, "called systems_search", result.Content[0].(*mcp.TextContent).Text)
}

func TestTools_HiddenToolFailsLikeUnknownTool(t *testing.T) {
	session := connect(t, toolset.All, nil, map[string]string{"X-Test-Roles": "basics"})

	_, err := session.CallTool(context.Background(), &mcp.CallToolParams{Name: "catalogue_items_search"})
	require.Error(t, err)
	assert.Contains(t, err.Error(), `unknown tool "catalogue_items_search"`)
}

func TestTools_DisabledToolsetIsNotListed(t *testing.T) {
	session := connect(t, []string{toolset.Search, toolset.Catalogue}, nil,
		map[string]string{"X-Test-Roles": "basics,systems-view,catalogue-view"})

	assert.ElementsMatch(t, []string{"search", "catalogue_items_search"}, listToolNames(t, session),
		"systems is switched off on the server")
}

func TestTools_ClientProfile(t *testing.T) {
	profiles := map[string][]string{"chatgpt": {toolset.Search}}
	allRoles := "basics,systems-view,catalogue-view"

	chatgpt := connect(t, toolset.All, profiles, map[string]string{"X-Test-Roles": allRoles, "X-Test-Client": "chatgpt"})
	assert.ElementsMatch(t, []string{"search"}, listToolNames(t, chatgpt))

	claude := connect(t, toolset.All, profiles, map[string]string{"X-Test-Roles": allRoles, "X-Test-Client": "claude"})
	assert.ElementsMatch(t, []string{"search", "systems_search", "catalogue_items_search"}, listToolNames(t, claude),
		"clients without a profile get all enabled toolsets")
}

// TestTools_HandlersKnowTheVisibleTools checks that tools spanning toolsets
// (search, fetch) learn which tools the caller may use: all three switches
// apply, the server's toolsets, the client's profile and the user's roles.
func TestTools_HandlersKnowTheVisibleTools(t *testing.T) {
	visibleToSearch := func(session *mcp.ClientSession) string {
		t.Helper()
		result, err := session.CallTool(context.Background(), &mcp.CallToolParams{Name: "search"})
		require.NoError(t, err)
		return result.Content[0].(*mcp.TextContent).Text
	}
	profiles := map[string][]string{"chatgpt": {toolset.Search, toolset.Catalogue}}

	byRole := connect(t, toolset.All, profiles, map[string]string{"X-Test-Roles": "basics,systems-view"})
	assert.Equal(t, "search,systems_search", visibleToSearch(byRole))

	byToolset := connect(t, []string{toolset.Search, toolset.Systems}, profiles,
		map[string]string{"X-Test-Roles": "basics,systems-view,catalogue-view"})
	assert.Equal(t, "search,systems_search", visibleToSearch(byToolset))

	byProfile := connect(t, toolset.All, profiles,
		map[string]string{"X-Test-Roles": "basics,systems-view,catalogue-view", "X-Test-Client": "chatgpt"})
	assert.Equal(t, "search,catalogue_items_search", visibleToSearch(byProfile))
}

func TestTools_NoIdentitySeesNothing(t *testing.T) {
	session := connect(t, toolset.All, nil, nil)
	assert.Empty(t, listToolNames(t, session))
}

func TestServerPool_SharesServersForEqualToolSets(t *testing.T) {
	pool := newServerPool("test")

	a := pool.get(testCatalog[:2])
	b := pool.get(testCatalog[:2])
	c := pool.get(testCatalog[1:])

	assert.Same(t, a, b)
	assert.NotSame(t, a, c)
	assert.Len(t, pool.servers, 2)
}
