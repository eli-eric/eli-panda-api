// Package tools defines the MCP tools of panda-mcp. Each tool belongs to a
// toolset and declares the PANDA roles that may use it; package toolset
// decides who sees what.
package tools

import (
	"panda/mcp/internal/pandaapi"
	"panda/mcp/internal/toolset"
)

// Catalog returns every tool the server knows, enabled or not. The toolsets
// are filled in by BSD-26 (search), BSD-27 (systems), BSD-28 (catalogue) and
// BSD-29 (locations, codebooks).
func Catalog(_ *pandaapi.Client) []toolset.Tool {
	return nil
}
