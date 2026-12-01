package toolset

import (
	"errors"
	"fmt"
	"slices"

	"panda/mcp/internal/identity"
)

// Policy decides which tools a caller may see.
type Policy struct {
	// tools are the tools of enabled toolsets, in catalog order.
	tools []Tool
	// profiles maps a client name to the toolsets that client may use.
	profiles map[string][]string
}

// NewPolicy checks every tool in catalog and keeps the tools of the enabled
// toolsets. It fails if any tool breaks the rules all PANDA tools follow, so
// a bad tool stops the service at start-up instead of reaching users. The
// read-only rule is the guard required by BSD-18: there are no write tools.
func NewPolicy(catalog []Tool, enabled []string, profiles map[string][]string) (*Policy, error) {
	if err := validate(catalog); err != nil {
		return nil, err
	}

	policy := &Policy{profiles: profiles}
	for _, tool := range catalog {
		if slices.Contains(enabled, tool.Toolset) {
			policy.tools = append(policy.tools, tool)
		}
	}
	return policy, nil
}

// ToolsFor returns the tools the caller may see, in catalog order. A request
// without an identity sees none.
func (p *Policy) ToolsFor(id *identity.Identity) []Tool {
	if p == nil || id == nil {
		return nil
	}

	profile, hasProfile := p.profiles[id.Client]

	var visible []Tool
	for _, tool := range p.tools {
		if hasProfile && !slices.Contains(profile, tool.Toolset) {
			continue
		}
		if !hasAnyRole(id.Roles, tool.AnyRole) {
			continue
		}
		visible = append(visible, tool)
	}
	return visible
}

func hasAnyRole(userRoles, allowed []string) bool {
	for _, role := range allowed {
		if slices.Contains(userRoles, role) {
			return true
		}
	}
	return false
}

func validate(catalog []Tool) error {
	var errs []error
	seen := map[string]bool{}

	for i, tool := range catalog {
		if tool.Spec == nil || tool.Spec.Name == "" {
			errs = append(errs, fmt.Errorf("tool #%d has no name", i))
			continue
		}
		name := tool.Spec.Name
		if seen[name] {
			errs = append(errs, fmt.Errorf("tool %q is defined twice", name))
		}
		seen[name] = true

		if !slices.Contains(All, tool.Toolset) {
			errs = append(errs, fmt.Errorf("tool %q: unknown toolset %q", name, tool.Toolset))
		}
		if len(tool.AnyRole) == 0 {
			errs = append(errs, fmt.Errorf("tool %q: declares no PANDA role", name))
		}
		if tool.Spec.Annotations == nil || !tool.Spec.Annotations.ReadOnlyHint {
			errs = append(errs, fmt.Errorf("tool %q: not marked read-only; only read-only tools are allowed", name))
		}
	}
	return errors.Join(errs...)
}
