// Package auth signs callers in and puts their identity into the request
// context. Sign-in through Entra ID comes with BSD-19; this file holds the
// local-only development sign-in (BSD-32).
package auth

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"

	"panda/mcp/internal/identity"
	"panda/mcp/internal/pandaapi"
)

// UserLookup returns the PANDA user a token belongs to.
type UserLookup interface {
	CurrentUser(ctx context.Context, token string) (pandaapi.User, error)
}

// ResolveDevIdentity asks the PANDA API who the dev token belongs to. The API
// verifies the token, so the user's UID and roles come from PANDA rather than
// from panda-mcp reading an unverified token.
func ResolveDevIdentity(ctx context.Context, users UserLookup, token, client string) (*identity.Identity, error) {
	user, err := users.CurrentUser(ctx, token)
	switch {
	case errors.Is(err, pandaapi.ErrUnauthorized):
		return nil, errors.New("the PANDA API rejected PANDA_MCP_DEV_TOKEN " +
			"(wrong token, a token from another environment, or a disabled user)")
	case err != nil:
		return nil, fmt.Errorf("checking PANDA_MCP_DEV_TOKEN with the PANDA API: %w", err)
	case user.UID == "":
		return nil, errors.New("the PANDA API returned no user for PANDA_MCP_DEV_TOKEN")
	}

	return &identity.Identity{
		UserUID:  user.UID,
		Roles:    user.Roles,
		Client:   client,
		APIToken: token,
	}, nil
}

// DevSignIn makes every request act as id. It serves only requests from the
// local machine and answers anything else with 403, in addition to the
// server listening on loopback only (see config.ListenAddress).
func DevSignIn(id *identity.Identity) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if !isLoopback(r.RemoteAddr) {
				http.Error(w, "dev sign-in only serves requests from this machine", http.StatusForbidden)
				return
			}
			next.ServeHTTP(w, r.WithContext(identity.NewContext(r.Context(), id)))
		})
	}
}

func isLoopback(remoteAddr string) bool {
	host, _, err := net.SplitHostPort(remoteAddr)
	if err != nil {
		host = remoteAddr
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}
