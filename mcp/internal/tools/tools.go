// Package tools defines the MCP tools of panda-mcp. Each tool belongs to a
// toolset and declares the PANDA roles that may use it; package toolset
// decides who sees what.
//
// Rules every tool follows (see Jira BSD-17):
//   - read-only, marked with toolset.ReadOnlyAnnotations;
//   - calls the PANDA API as the signed-in user, never with its own rights;
//   - returns only whitelisted fields, so data the epic keeps out (prices,
//     order numbers) can't slip through;
//   - reports "not found" and "no permission" as plain tool errors.
package tools

import (
	"context"
	"errors"
	"net/url"

	"github.com/rs/zerolog"

	"panda/mcp/internal/identity"
	"panda/mcp/internal/pandaapi"
	"panda/mcp/internal/toolset"
)

// Deps are what the tools need.
type Deps struct {
	API *pandaapi.Client
	// WebURL is the PANDA web app, used for links. Nil means no links.
	WebURL *url.URL
	// Codebooks are the codebooks codebook_values may read.
	Codebooks []string
	// Logger receives details of failed API calls, which tools don't pass
	// on to the model.
	Logger zerolog.Logger
}

// Catalog returns every tool the server knows, enabled or not.
func Catalog(deps Deps) []toolset.Tool {
	var catalog []toolset.Tool
	catalog = append(catalog, searchTools(deps)...)
	catalog = append(catalog, systemsTools(deps)...)
	catalog = append(catalog, catalogueTools(deps)...)
	catalog = append(catalog, locationsTools(deps)...)
	catalog = append(catalog, codebooksTools(deps)...)
	return catalog
}

// errNotSignedIn shouldn't reach users: requests without an identity see no
// tools. It guards against wiring mistakes.
var errNotSignedIn = errors.New("you are not signed in to PANDA")

// apiToken returns the caller's PANDA token from the request context.
func apiToken(ctx context.Context) (string, error) {
	id := identity.FromContext(ctx)
	if id == nil || id.APIToken == "" {
		return "", errNotSignedIn
	}
	return id.APIToken, nil
}

// apiError turns an API error into a message for the user. Details of
// unexpected failures go to the log only.
func (d Deps) apiError(err error, tool string, notFound string) error {
	switch {
	case errors.Is(err, pandaapi.ErrNotFound):
		return errors.New(notFound)
	case errors.Is(err, pandaapi.ErrForbidden):
		return errors.New("your PANDA account doesn't have permission to see this")
	case errors.Is(err, pandaapi.ErrUnauthorized):
		// The API answers both a bad token and a missing role with 401.
		return errors.New("PANDA refused the request: your sign-in was rejected, or your account lacks the PANDA role this needs")
	default:
		d.Logger.Error().Err(err).Str("tool", tool).Msg("PANDA API call failed")
		return errors.New("PANDA couldn't answer right now; try again later")
	}
}

// link returns the web app address of a page, or "" without a web URL.
func (d Deps) link(path string) string {
	if d.WebURL == nil {
		return ""
	}
	return d.WebURL.JoinPath(path).String()
}
