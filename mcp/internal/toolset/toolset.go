// Package toolset groups the MCP tools into toolsets and decides which tools
// a caller may see (Jira BSD-18). Three switches apply, in this order:
//
//  1. Toolsets enabled on the server (PANDA_MCP_TOOLSETS). Tools of other
//     toolsets are never registered.
//  2. The client's profile (PANDA_MCP_PROFILE_<CLIENT>), which can narrow the
//     enabled toolsets for one AI client.
//  3. The user's PANDA roles: a tool is visible only to users with at least
//     one of its roles. The PANDA API still checks roles on every call; this
//     filter keeps the model from seeing tools the user can't use.
package toolset

import (
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Toolset names.
const (
	Search       = "search"
	Systems      = "systems"
	Catalogue    = "catalogue"
	Locations    = "locations"
	Codebooks    = "codebooks"
	Orders       = "orders"
	Publications = "publications"
)

// All lists every toolset name the server knows. Orders and publications have
// no tools yet (see BSD-17), but are valid names.
var All = []string{Search, Systems, Catalogue, Locations, Codebooks, Orders, Publications}

// Default lists the toolsets enabled when PANDA_MCP_TOOLSETS is not set.
var Default = []string{Search, Systems, Catalogue, Locations, Codebooks}

// Tool is one MCP tool together with its toolset and the PANDA roles that may
// use it.
type Tool struct {
	// Toolset is the toolset the tool belongs to.
	Toolset string
	// AnyRole lists the PANDA roles allowed to use the tool; one is enough.
	AnyRole []string
	// Spec is the MCP description of the tool. Its annotations must mark it
	// read-only; use ReadOnlyAnnotations.
	Spec *mcp.Tool

	add func(*mcp.Server)
}

// New defines a tool with a typed handler. The MCP SDK derives the input and
// output schemas from In and Out.
func New[In, Out any](toolset string, anyRole []string, spec *mcp.Tool, handler mcp.ToolHandlerFor[In, Out]) Tool {
	return Tool{
		Toolset: toolset,
		AnyRole: anyRole,
		Spec:    spec,
		add: func(s *mcp.Server) {
			// AddTool fills in the schemas; work on a copy so the shared
			// definition stays untouched when several servers add the tool.
			specCopy := *spec
			mcp.AddTool(s, &specCopy, handler)
		},
	}
}

// Name returns the tool's MCP name.
func (t Tool) Name() string {
	return t.Spec.Name
}

// AddTo registers the tool on s.
func (t Tool) AddTo(s *mcp.Server) {
	t.add(s)
}

// ReadOnlyAnnotations returns the annotations every PANDA tool uses: read-only,
// safe to repeat, and limited to PANDA data.
func ReadOnlyAnnotations(title string) *mcp.ToolAnnotations {
	no := false
	return &mcp.ToolAnnotations{
		Title:           title,
		ReadOnlyHint:    true,
		DestructiveHint: &no,
		IdempotentHint:  true,
		OpenWorldHint:   &no,
	}
}
