package toolset

import (
	"context"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"panda/mcp/internal/identity"
)

func fakeTool(set, name string, anyRole ...string) Tool {
	return New(set, anyRole, &mcp.Tool{
		Name:        name,
		Description: "test tool",
		Annotations: ReadOnlyAnnotations(name),
	}, func(context.Context, *mcp.CallToolRequest, struct{}) (*mcp.CallToolResult, any, error) {
		return &mcp.CallToolResult{}, nil, nil
	})
}

func names(tools []Tool) []string {
	result := []string{}
	for _, tool := range tools {
		result = append(result, tool.Name())
	}
	return result
}

var testCatalog = []Tool{
	fakeTool(Search, "search", "basics"),
	fakeTool(Systems, "systems_search", "systems-view"),
	fakeTool(Catalogue, "catalogue_items_search", "catalogue-view"),
	fakeTool(Locations, "zones_list", "zones-view"),
	fakeTool(Locations, "locations_list", "systems-view", "zones-view"),
}

func TestNewPolicy_KeepsOnlyEnabledToolsets(t *testing.T) {
	policy, err := NewPolicy(testCatalog, []string{Search, Locations}, nil)
	require.NoError(t, err)

	all := &identity.Identity{Roles: []string{"basics", "systems-view", "catalogue-view", "zones-view"}}
	assert.Equal(t, []string{"search", "zones_list", "locations_list"}, names(policy.ToolsFor(all)))
}

func TestNewPolicy_RejectsBadTools(t *testing.T) {
	writeTool := fakeTool(Systems, "system_delete", "systems-edit")
	writeTool.Spec.Annotations = &mcp.ToolAnnotations{ReadOnlyHint: false}

	noAnnotations := fakeTool(Systems, "system_raw", "systems-view")
	noAnnotations.Spec.Annotations = nil

	_, err := NewPolicy([]Tool{
		fakeTool(Systems, "systems_search", "systems-view"),
		fakeTool(Systems, "systems_search", "systems-view"),
		fakeTool("payroll", "salaries", "basics"),
		fakeTool(Systems, "system_get"),
		writeTool,
		noAnnotations,
		{},
	}, All, nil)
	require.Error(t, err)

	for _, want := range []string{
		`tool "systems_search" is defined twice`,
		`tool "salaries": unknown toolset "payroll"`,
		`tool "system_get": declares no PANDA role`,
		`tool "system_delete": not marked read-only`,
		`tool "system_raw": not marked read-only`,
		`tool #6 has no name`,
	} {
		assert.Contains(t, err.Error(), want)
	}
}

func TestToolsFor(t *testing.T) {
	policy, err := NewPolicy(testCatalog, All, map[string][]string{
		"chatgpt": {Search, Systems},
		"blocked": nil,
	})
	require.NoError(t, err)

	for name, tc := range map[string]struct {
		id   *identity.Identity
		want []string
	}{
		"no identity sees nothing": {
			nil, []string{},
		},
		"roles decide visibility": {
			&identity.Identity{Roles: []string{"basics", "systems-view"}, Client: "claude"},
			[]string{"search", "systems_search", "locations_list"},
		},
		"one of several roles is enough": {
			&identity.Identity{Roles: []string{"zones-view"}, Client: "claude"},
			[]string{"zones_list", "locations_list"},
		},
		"client profile narrows toolsets": {
			&identity.Identity{Roles: []string{"basics", "systems-view", "catalogue-view", "zones-view"}, Client: "chatgpt"},
			[]string{"search", "systems_search"},
		},
		"empty profile switches a client off": {
			&identity.Identity{Roles: []string{"basics", "systems-view"}, Client: "blocked"},
			[]string{},
		},
		"no roles sees nothing": {
			&identity.Identity{Client: "claude"},
			[]string{},
		},
	} {
		t.Run(name, func(t *testing.T) {
			assert.Equal(t, tc.want, names(policy.ToolsFor(tc.id)))
		})
	}
}

func TestToolsFor_NilPolicy(t *testing.T) {
	var policy *Policy
	assert.Empty(t, policy.ToolsFor(&identity.Identity{Roles: []string{"basics"}}))
}

func TestReadOnlyAnnotations(t *testing.T) {
	a := ReadOnlyAnnotations("Search PANDA")

	assert.Equal(t, "Search PANDA", a.Title)
	assert.True(t, a.ReadOnlyHint)
	assert.True(t, a.IdempotentHint)
	require.NotNil(t, a.DestructiveHint)
	assert.False(t, *a.DestructiveHint)
	require.NotNil(t, a.OpenWorldHint)
	assert.False(t, *a.OpenWorldHint, "tools only touch PANDA")
}

func TestVisible(t *testing.T) {
	ctx := context.Background()
	assert.False(t, Visible(ctx, "search"), "nothing recorded, nothing visible")

	ctx = NewContext(ctx, testCatalog[:2])
	assert.True(t, Visible(ctx, "systems_search"))
	assert.False(t, Visible(ctx, "catalogue_items_search"))
	assert.Equal(t, []string{"search", "systems_search"}, names(FromContext(ctx)))
}
