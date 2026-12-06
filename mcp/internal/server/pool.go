package server

import (
	"strings"
	"sync"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"panda/mcp/internal/toolset"
)

// serverPool keeps one MCP server per distinct set of visible tools, so callers
// that may see the same tools share a server instead of building one per
// request. The number of distinct sets is small: it depends only on which
// toolsets and roles a caller has, not on who the caller is.
type serverPool struct {
	version string

	mu      sync.Mutex
	servers map[string]*mcp.Server
}

func newServerPool(version string) *serverPool {
	return &serverPool{version: version, servers: map[string]*mcp.Server{}}
}

// get returns the server holding exactly tools, creating it on first use.
func (p *serverPool) get(tools []toolset.Tool) *mcp.Server {
	names := make([]string, len(tools))
	for i, tool := range tools {
		names[i] = tool.Name()
	}
	// Tools arrive in catalog order, so equal sets give equal keys. Tool
	// names can't contain NUL.
	key := strings.Join(names, "\x00")

	p.mu.Lock()
	defer p.mu.Unlock()

	if server, ok := p.servers[key]; ok {
		return server
	}
	server := NewMCPServer(p.version, tools)
	p.servers[key] = server
	return server
}
