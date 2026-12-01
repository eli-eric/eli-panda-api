// Package identity carries the signed-in user through a request.
package identity

import "context"

// Identity is the user a request acts for. Sign-in (BSD-19) puts it into the
// request context; requests without one see no tools.
type Identity struct {
	// UserUID is the PANDA user's UID.
	UserUID string
	// Roles are the user's PANDA role codes, e.g. "systems-view".
	Roles []string
	// Client names the AI client the user works in, e.g. "claude" or
	// "chatgpt". Empty when unknown.
	Client string
}

type contextKey struct{}

// NewContext returns a copy of ctx that carries id.
func NewContext(ctx context.Context, id *Identity) context.Context {
	return context.WithValue(ctx, contextKey{}, id)
}

// FromContext returns the identity in ctx, or nil if there is none.
func FromContext(ctx context.Context) *Identity {
	id, _ := ctx.Value(contextKey{}).(*Identity)
	return id
}
