// Package config loads the panda-mcp settings from environment variables.
package config

import (
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/rs/zerolog"

	"panda/mcp/internal/toolset"
)

const (
	defaultPort       = 50010
	defaultAPITimeout = 10 * time.Second

	// profilePrefix starts the variables that narrow the toolsets for one AI
	// client, e.g. PANDA_MCP_PROFILE_CHATGPT=search,systems.
	profilePrefix = "PANDA_MCP_PROFILE_"
)

// clientNamePattern matches client names, the same rule the PANDA API applies.
var clientNamePattern = regexp.MustCompile(`^[a-z0-9-]{1,32}$`)

// codebookNamePattern matches PANDA codebook codes such as SYSTEM_TYPE.
var codebookNamePattern = regexp.MustCompile(`^[A-Z][A-Z0-9_]*$`)

// DefaultCodebooks are the codebooks tools may read when PANDA_MCP_CODEBOOKS
// is not set: the values needed to filter systems and catalogue items.
var DefaultCodebooks = []string{
	"CATALOGUE_CATEGORY", "CATALOGUE_PROPERTY_TYPE", "ITEM_CONDITION_STATUS", "ITEM_USAGE",
	"LOCATION", "OPERATIONAL_STATE", "SYSTEM_ATTRIBUTE", "SYSTEM_CRITICALITY_CLASS",
	"SYSTEM_IMPORTANCE", "SYSTEM_TYPE", "TEAM", "UNIT", "ZONE",
}

// blockedCodebooks list people; they can't be enabled by configuration.
var blockedCodebooks = []string{"EMPLOYEE", "PROCUREMENTER", "USER"}

// Config holds the validated settings of the service.
type Config struct {
	// Port is the HTTP port the service listens on.
	Port int
	// PublicURL is the address clients use to reach the service. It becomes
	// the OAuth resource identifier once sign-in is added (BSD-19).
	PublicURL *url.URL
	// APIURL is the base URL of the PANDA REST API, without the /v1 prefix.
	APIURL *url.URL
	// APITimeout limits every call to the PANDA REST API.
	APITimeout time.Duration
	// WebURL is the base URL of the PANDA web app, used to link results to
	// their page. Nil means results carry no links.
	WebURL *url.URL
	// Toolsets are the enabled toolset names, sorted.
	Toolsets []string
	// ClientProfiles maps an AI client name to the toolsets that client may
	// use. Clients without a profile get all enabled toolsets.
	ClientProfiles map[string][]string
	// Codebooks are the PANDA codebooks tools may read, sorted.
	Codebooks []string
	// LogLevel is the minimum level written to the log.
	LogLevel zerolog.Level

	// DevToken turns on the local-only development sign-in (BSD-32): every
	// request acts as the PANDA user this token belongs to. Never log it.
	DevToken string
	// DevClient is the client name used with the dev sign-in.
	DevClient string
}

// ListenAddress is the address the HTTP server binds to. With a dev token it
// is loopback only, so the dev sign-in can't be reached from other machines
// (or from outside a container).
func (c *Config) ListenAddress() string {
	if c.DevToken != "" {
		return fmt.Sprintf("127.0.0.1:%d", c.Port)
	}
	return fmt.Sprintf(":%d", c.Port)
}

// Load reads the configuration from the process environment.
func Load() (*Config, error) {
	env := map[string]string{}
	for _, entry := range os.Environ() {
		if key, value, ok := strings.Cut(entry, "="); ok {
			env[key] = value
		}
	}
	return FromEnv(env)
}

// FromEnv reads the configuration from env. It reports every invalid value at
// once, so an operator can fix the whole environment in one go.
func FromEnv(env map[string]string) (*Config, error) {
	get := func(key string) string {
		return strings.TrimSpace(env[key])
	}

	var errs []error
	cfg := &Config{}

	cfg.Port = defaultPort
	if raw := get("PANDA_MCP_PORT"); raw != "" {
		port, err := strconv.Atoi(raw)
		if err != nil || port < 1 || port > 65535 {
			errs = append(errs, fmt.Errorf("PANDA_MCP_PORT: %q is not a valid port", raw))
		} else {
			cfg.Port = port
		}
	}

	if raw := get("PANDA_API_URL"); raw == "" {
		errs = append(errs, errors.New("PANDA_API_URL: required"))
	} else if u, err := parseHTTPURL(raw); err != nil {
		errs = append(errs, fmt.Errorf("PANDA_API_URL: %w", err))
	} else {
		cfg.APIURL = u
	}

	publicURL := get("PANDA_MCP_PUBLIC_URL")
	if publicURL == "" {
		publicURL = fmt.Sprintf("http://localhost:%d", cfg.Port)
	}
	if u, err := parseHTTPURL(publicURL); err != nil {
		errs = append(errs, fmt.Errorf("PANDA_MCP_PUBLIC_URL: %w", err))
	} else {
		cfg.PublicURL = u
	}

	if raw := get("PANDA_WEB_URL"); raw != "" {
		if u, err := parseHTTPURL(raw); err != nil {
			errs = append(errs, fmt.Errorf("PANDA_WEB_URL: %w", err))
		} else {
			cfg.WebURL = u
		}
	}

	cfg.APITimeout = defaultAPITimeout
	if raw := get("PANDA_MCP_API_TIMEOUT"); raw != "" {
		timeout, err := time.ParseDuration(raw)
		if err != nil || timeout <= 0 {
			errs = append(errs, fmt.Errorf("PANDA_MCP_API_TIMEOUT: %q is not a positive duration such as 10s", raw))
		} else {
			cfg.APITimeout = timeout
		}
	}

	if raw, set := env["PANDA_MCP_TOOLSETS"]; set {
		toolsets, err := parseToolsets(raw)
		if err != nil {
			errs = append(errs, fmt.Errorf("PANDA_MCP_TOOLSETS: %w", err))
		}
		cfg.Toolsets = toolsets
	} else {
		cfg.Toolsets = slices.Sorted(slices.Values(toolset.Default))
	}

	cfg.Codebooks = slices.Sorted(slices.Values(DefaultCodebooks))
	if raw, set := env["PANDA_MCP_CODEBOOKS"]; set {
		codebooks, err := parseCodebooks(raw)
		if err != nil {
			errs = append(errs, fmt.Errorf("PANDA_MCP_CODEBOOKS: %w", err))
		}
		cfg.Codebooks = codebooks
	}

	profiles, profileErrs := parseProfiles(env)
	cfg.ClientProfiles = profiles
	errs = append(errs, profileErrs...)

	cfg.LogLevel = zerolog.InfoLevel
	if raw := get("PANDA_MCP_LOG_LEVEL"); raw != "" {
		level, err := zerolog.ParseLevel(strings.ToLower(raw))
		if err != nil || level == zerolog.NoLevel {
			errs = append(errs, fmt.Errorf("PANDA_MCP_LOG_LEVEL: %q is not a log level (debug, info, warn, error)", raw))
		} else {
			cfg.LogLevel = level
		}
	}

	cfg.DevToken = get("PANDA_MCP_DEV_TOKEN")
	cfg.DevClient = "dev"
	if raw := get("PANDA_MCP_DEV_CLIENT"); raw != "" {
		cfg.DevClient = strings.ToLower(raw)
		if !clientNamePattern.MatchString(cfg.DevClient) {
			errs = append(errs, fmt.Errorf("PANDA_MCP_DEV_CLIENT: %q must be 1-32 lower-case letters, digits or hyphens", raw))
		}
	}
	if cfg.DevToken != "" && cfg.PublicURL != nil && !isLocalhost(cfg.PublicURL.Hostname()) {
		errs = append(errs, fmt.Errorf("PANDA_MCP_DEV_TOKEN is for local development only, "+
			"but PANDA_MCP_PUBLIC_URL %q is not a localhost address", cfg.PublicURL))
	}

	if err := errors.Join(errs...); err != nil {
		return nil, err
	}
	return cfg, nil
}

func isLocalhost(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// parseHTTPURL accepts an absolute http or https URL without query or
// fragment and strips a trailing slash, so paths can be appended safely.
func parseHTTPURL(raw string) (*url.URL, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return nil, fmt.Errorf("%q is not a valid URL", raw)
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return nil, fmt.Errorf("%q must start with http:// or https://", raw)
	}
	if u.Host == "" {
		return nil, fmt.Errorf("%q has no host", raw)
	}
	if u.RawQuery != "" || u.Fragment != "" {
		return nil, fmt.Errorf("%q must not contain a query or fragment", raw)
	}
	u.Path = strings.TrimSuffix(u.Path, "/")
	return u, nil
}

// parseToolsets splits a comma-separated list. An empty value means no
// toolsets at all.
func parseToolsets(raw string) ([]string, error) {
	var toolsets, unknown []string
	for name := range strings.SplitSeq(raw, ",") {
		name = strings.ToLower(strings.TrimSpace(name))
		switch {
		case name == "":
			continue
		case !slices.Contains(toolset.All, name):
			unknown = append(unknown, name)
		case !slices.Contains(toolsets, name):
			toolsets = append(toolsets, name)
		}
	}
	if len(unknown) > 0 {
		return nil, fmt.Errorf("unknown toolset(s) %s; known: %s",
			strings.Join(unknown, ", "), strings.Join(toolset.All, ", "))
	}
	slices.Sort(toolsets)
	return toolsets, nil
}

// parseCodebooks splits a comma-separated list of codebook codes. An empty
// value means no codebook may be read. Codebooks of people are refused.
func parseCodebooks(raw string) ([]string, error) {
	codebooks := []string{}
	var errs []error
	for name := range strings.SplitSeq(raw, ",") {
		name = strings.ToUpper(strings.TrimSpace(name))
		switch {
		case name == "":
			continue
		case !codebookNamePattern.MatchString(name):
			errs = append(errs, fmt.Errorf("%q is not a codebook code such as SYSTEM_TYPE", name))
		case slices.Contains(blockedCodebooks, name):
			errs = append(errs, fmt.Errorf("%s lists people and can't be exposed through MCP", name))
		case !slices.Contains(codebooks, name):
			codebooks = append(codebooks, name)
		}
	}
	slices.Sort(codebooks)
	return codebooks, errors.Join(errs...)
}

// parseProfiles reads PANDA_MCP_PROFILE_<CLIENT> variables. The client name
// is the suffix in lower case with underscores turned into hyphens, so
// PANDA_MCP_PROFILE_CHATGPT configures client "chatgpt". An empty value
// gives that client no tools.
func parseProfiles(env map[string]string) (map[string][]string, []error) {
	profiles := map[string][]string{}
	var errs []error

	keys := slices.Sorted(func(yield func(string) bool) {
		for key := range env {
			if strings.HasPrefix(key, profilePrefix) && !yield(key) {
				return
			}
		}
	})

	for _, key := range keys {
		client := strings.ToLower(strings.ReplaceAll(strings.TrimPrefix(key, profilePrefix), "_", "-"))
		if !clientNamePattern.MatchString(client) {
			errs = append(errs, fmt.Errorf("%s: client name %q must be 1-32 letters, digits or underscores", key, client))
			continue
		}
		toolsets, err := parseToolsets(env[key])
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", key, err))
			continue
		}
		if toolsets == nil {
			toolsets = []string{} // logs as [] rather than null: the client gets nothing
		}
		profiles[client] = toolsets
	}
	return profiles, errs
}
