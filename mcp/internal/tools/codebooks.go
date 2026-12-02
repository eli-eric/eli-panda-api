package tools

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/modelcontextprotocol/go-sdk/mcp"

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

	list, err := c.API.GetCodebook(ctx, token, in.Codebook, search, maxCodebookLimit)
	if err != nil {
		return nil, out, c.apiError(err, "codebook_values", fmt.Sprintf("codebook %q not found", in.Codebook))
	}

	// Small codebooks ignore the API's search, so filter here as well.
	needle := strings.ToLower(search)
	for _, v := range list {
		if needle != "" && !strings.Contains(strings.ToLower(v.Name), needle) {
			continue
		}
		out.Total++
		if len(out.Values) < limit {
			out.Values = append(out.Values, codebookValue{UID: v.UID, Name: v.Name})
		}
	}
	out.Truncated = out.Total > limit || len(list) >= maxCodebookLimit
	return nil, out, nil
}
