package toolset

import "context"

type visibleKey struct{}

// NewContext returns a copy of ctx that records the tools the caller may see.
// The server records them once per request; tools that reach into other
// toolsets, such as search and fetch, use Visible to stay within them.
func NewContext(ctx context.Context, visible []Tool) context.Context {
	return context.WithValue(ctx, visibleKey{}, visible)
}

// FromContext returns the tools recorded in ctx, or nil if none were.
func FromContext(ctx context.Context) []Tool {
	visible, _ := ctx.Value(visibleKey{}).([]Tool)
	return visible
}

// Visible reports whether the caller may see the named tool. It is false
// when ctx records no tools.
func Visible(ctx context.Context, name string) bool {
	for _, tool := range FromContext(ctx) {
		if tool.Name() == name {
			return true
		}
	}
	return false
}
