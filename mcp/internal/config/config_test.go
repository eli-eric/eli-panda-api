package config

import (
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestFromEnv_Defaults(t *testing.T) {
	cfg, err := FromEnv(map[string]string{
		"PANDA_API_URL": "http://localhost:50000/",
	})
	require.NoError(t, err)

	assert.Equal(t, 50010, cfg.Port)
	assert.Equal(t, "http://localhost:50000", cfg.APIURL.String(), "trailing slash is stripped")
	assert.Equal(t, "http://localhost:50010", cfg.PublicURL.String(), "public URL defaults to the local port")
	assert.Equal(t, 10*time.Second, cfg.APITimeout)
	assert.Equal(t, []string{"catalogue", "codebooks", "locations", "search", "systems"}, cfg.Toolsets)
	assert.Empty(t, cfg.ClientProfiles)
	assert.Equal(t, zerolog.InfoLevel, cfg.LogLevel)
}

func TestFromEnv_AllValues(t *testing.T) {
	cfg, err := FromEnv(map[string]string{
		"PANDA_MCP_PORT":        "8080",
		"PANDA_MCP_PUBLIC_URL":  "https://mcp.dev.panda.eli-beams.eu",
		"PANDA_API_URL":         "http://panda-dev-api:50000",
		"PANDA_MCP_API_TIMEOUT": "3s",
		"PANDA_MCP_TOOLSETS":    " Systems , search,systems ",
		"PANDA_MCP_LOG_LEVEL":   "DEBUG",
	})
	require.NoError(t, err)

	assert.Equal(t, 8080, cfg.Port)
	assert.Equal(t, "https://mcp.dev.panda.eli-beams.eu", cfg.PublicURL.String())
	assert.Equal(t, "http://panda-dev-api:50000", cfg.APIURL.String())
	assert.Equal(t, 3*time.Second, cfg.APITimeout)
	assert.Equal(t, []string{"search", "systems"}, cfg.Toolsets, "names are trimmed, lower-cased, de-duplicated and sorted")
	assert.Equal(t, zerolog.DebugLevel, cfg.LogLevel)
}

func TestFromEnv_EmptyToolsetsMeansNone(t *testing.T) {
	cfg, err := FromEnv(map[string]string{
		"PANDA_API_URL":      "http://localhost:50000",
		"PANDA_MCP_TOOLSETS": "",
	})
	require.NoError(t, err)
	assert.Empty(t, cfg.Toolsets)
}

func TestFromEnv_ClientProfiles(t *testing.T) {
	cfg, err := FromEnv(map[string]string{
		"PANDA_API_URL":                 "http://localhost:50000",
		"PANDA_MCP_PROFILE_CHATGPT":     "systems, search",
		"PANDA_MCP_PROFILE_MY_CLIENT":   "catalogue",
		"PANDA_MCP_PROFILE_SWITCHEDOFF": "",
	})
	require.NoError(t, err)

	assert.Equal(t, map[string][]string{
		"chatgpt":     {"search", "systems"},
		"my-client":   {"catalogue"},
		"switchedoff": {},
	}, cfg.ClientProfiles, "underscores become hyphens; an empty profile gives no tools")
}

func TestFromEnv_ReportsAllErrors(t *testing.T) {
	_, err := FromEnv(map[string]string{
		"PANDA_MCP_PORT":            "99999",
		"PANDA_MCP_PUBLIC_URL":      "ftp://example.com",
		"PANDA_MCP_API_TIMEOUT":     "-1s",
		"PANDA_MCP_TOOLSETS":        "systems,payroll",
		"PANDA_MCP_PROFILE_CHATGPT": "orders,hr",
		"PANDA_MCP_PROFILE_":        "search",
		"PANDA_MCP_LOG_LEVEL":       "loud",
	})
	require.Error(t, err)

	for _, want := range []string{
		"PANDA_MCP_PORT",
		"PANDA_API_URL: required",
		"PANDA_MCP_PUBLIC_URL",
		"PANDA_MCP_API_TIMEOUT",
		"PANDA_MCP_TOOLSETS: unknown toolset(s) payroll",
		"PANDA_MCP_PROFILE_CHATGPT: unknown toolset(s) hr",
		`PANDA_MCP_PROFILE_: client name ""`,
		"PANDA_MCP_LOG_LEVEL",
	} {
		assert.Contains(t, err.Error(), want)
	}
}

func TestFromEnv_RejectsBadAPIURL(t *testing.T) {
	for _, raw := range []string{"localhost:50000", "http://", "http://api?x=1", "::"} {
		_, err := FromEnv(map[string]string{"PANDA_API_URL": raw})
		assert.ErrorContains(t, err, "PANDA_API_URL", raw)
	}
}
