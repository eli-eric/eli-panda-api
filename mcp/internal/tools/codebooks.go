package tools

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"panda/mcp/internal/identity"
	"panda/mcp/internal/pandaapi"
	"panda/mcp/internal/toolset"
)

// Toolset "codebooks" (Jira BSD-29): the values models need to fill filters,
// such as system types, zones and locations. Only codebooks on the
// configured allowlist can be read; codebooks of people are never on it.

// codebookRoles mirror the roles the API requires for GET /v1/codebook/:code.
var codebookRoles = []string{
	"systems-view", "systems-edit",
	"catalogue-view", "catalogue-edit", "catalogue-category-edit",
	"orders-view", "orders-edit",
	"publications-view", "publications-edit",
}

const (
	defaultCodebookLimit = 50
	maxCodebookLimit     = 500
)

// basicsRole is the PANDA role the API also requires for codebooks it reads
// through its generic path, such as OPERATIONAL_STATE and UNIT. Without it
// the API answers 401, as it does for a rejected token.
const basicsRole = "basics"

func codebooksTools(d Deps) []toolset.Tool {
	if len(d.Codebooks) == 0 {
		return nil
	}
	c := codebooks{d}

	return []toolset.Tool{
		toolset.New(toolset.Codebooks, codebookRoles, &mcp.Tool{
			Name: "codebook_values",
			Description: "Values of a PANDA codebook, with UIDs for filters in other tools. For example SYSTEM_TYPE for " +
				"system_type_uid, ZONE for zone_uid, LOCATION for location_uid (names include building and floor). " +
				"Values without a uid can't be used as filters.",
			Annotations: toolset.ReadOnlyAnnotations("Codebook values"),
			InputSchema: codebookValuesSchema(d.Codebooks),
		}, c.values),
	}
}

// codebookValuesSchema is the inferred input schema with the allowed
// codebooks as the only choices for "codebook".
func codebookValuesSchema(allowed []string) *jsonschema.Schema {
	schema, err := jsonschema.For[codebookValuesInput](nil)
	if err != nil {
		// The input type is fixed, so this only fails if the code is broken;
		// tests catch it before release.
		panic(fmt.Sprintf("codebook_values schema: %v", err))
	}
	choices := make([]any, len(allowed))
	for i, name := range allowed {
		choices[i] = name
	}
	schema.Properties["codebook"].Enum = choices
	return schema
}

type codebooks struct{ Deps }

type codebookValuesInput struct {
	Codebook string `json:"codebook" jsonschema:"Which codebook to read."`
	Search   string `json:"search,omitempty" jsonschema:"Only values whose name contains this text."`
	Limit    int    `json:"limit,omitempty" jsonschema:"Most values to return, 1 to 500. Default 50."`
}

type codebookValue struct {
	UID  string `json:"uid,omitempty"`
	Name string `json:"name"`
}

type codebookValuesOutput struct {
	Codebook string          `json:"codebook"`
	Values   []codebookValue `json:"values"`
	// Total counts matching values before the limit.
	Total int `json:"total"`
	// Truncated means more values exist; narrow the search.
	Truncated bool `json:"truncated,omitempty"`
}

func (c codebooks) values(ctx context.Context, _ *mcp.CallToolRequest, in codebookValuesInput) (*mcp.CallToolResult, codebookValuesOutput, error) {
	out := codebookValuesOutput{Codebook: in.Codebook, Values: []codebookValue{}}
	token, err := apiToken(ctx)
	if err != nil {
		return nil, out, err
	}
	// The schema already restricts the choice; this guards the allowlist
	// even if a client skips schema validation.
	if !slices.Contains(c.Codebooks, in.Codebook) {
		return nil, out, fmt.Errorf("codebook %q isn't available; use one of %s", in.Codebook, strings.Join(c.Codebooks, ", "))
	}

	limit := in.Limit
	if limit <= 0 {
		limit = defaultCodebookLimit
	}
	limit = min(limit, maxCodebookLimit)
	search := strings.TrimSpace(in.Search)

	codebook, err := c.API.GetCodebook(ctx, token, in.Codebook, search, maxCodebookLimit)
	if errors.Is(err, pandaapi.ErrUnauthorized) && !hasRole(ctx, basicsRole) {
		return nil, out, fmt.Errorf("reading %s needs the PANDA role %s, which your account doesn't have", in.Codebook, basicsRole)
	}
	if err != nil {
		return nil, out, c.apiError(err, "codebook_values", fmt.Sprintf("codebook %q not found", in.Codebook))
	}

	// Codebooks the API doesn't search come whole, so filter them here.
	// The API's own search may ignore diacritics, so its results are kept
	// as they are.
	needle := ""
	if !codebook.Searched {
		needle = strings.ToLower(search)
	}
	for _, v := range codebook.Values {
		if needle != "" && !strings.Contains(strings.ToLower(v.Name), needle) {
			continue
		}
		out.Total++
		if len(out.Values) < limit {
			out.Values = append(out.Values, codebookValue{UID: v.UID, Name: v.Name})
		}
	}
	// The API cuts searched codebooks off at the limit it was sent.
	apiCapped := codebook.Searched && len(codebook.Values) >= maxCodebookLimit
	out.Truncated = out.Total > limit || apiCapped

	count := plural(out.Total, "value", "values")
	if apiCapped {
		count = "at least " + count
	}
	summary := in.Codebook + " has " + count
	if search != "" {
		summary += fmt.Sprintf(" matching %q", oneLine(search))
	}
	summary += "." + cappedNote(len(out.Values), out.Total, "Narrow the search or raise the limit (up to 500).")
	if apiCapped {
		summary += " Narrow the search to see others."
	}
	return result(summary, out), out, nil
}

// hasRole reports whether the signed-in user has a PANDA role.
func hasRole(ctx context.Context, role string) bool {
	id := identity.FromContext(ctx)
	return id != nil && slices.Contains(id.Roles, role)
}
