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
	assert.Nil(t, cfg.WebURL, "no links unless PANDA_WEB_URL is set")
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
		"PANDA_WEB_URL":         "https://panda.eli-laser.eu/",
	})
	require.NoError(t, err)

	assert.Equal(t, "https://panda.eli-laser.eu", cfg.WebURL.String())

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
		"PANDA_WEB_URL":             "panda.eli-laser.eu",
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
		"PANDA_WEB_URL",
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

func TestFromEnv_DevSignIn(t *testing.T) {
	for name, publicURL := range map[string]string{
		"default public URL": "",
		"localhost":          "http://localhost:50010",
		"ipv4 loopback":      "http://127.0.0.1:50010",
		"ipv6 loopback":      "http://[::1]:50010",
	} {
		t.Run(name, func(t *testing.T) {
			env := map[string]string{"PANDA_API_URL": "http://localhost:50000", "PANDA_MCP_DEV_TOKEN": "dev-token"}
			if publicURL != "" {
				env["PANDA_MCP_PUBLIC_URL"] = publicURL
			}
			cfg, err := FromEnv(env)
			require.NoError(t, err)

			assert.Equal(t, "dev-token", cfg.DevToken)
			assert.Equal(t, "dev", cfg.DevClient, "default client name")
			assert.Equal(t, "127.0.0.1:50010", cfg.ListenAddress(), "dev sign-in listens on loopback only")
		})
	}
}

func TestFromEnv_DevSignInRefusesNonLocalPublicURL(t *testing.T) {
	_, err := FromEnv(map[string]string{
		"PANDA_API_URL":        "http://localhost:50000",
		"PANDA_MCP_PUBLIC_URL": "https://mcp.dev.panda.eli-beams.eu",
		"PANDA_MCP_DEV_TOKEN":  "dev-token",
	})
	assert.ErrorContains(t, err, "PANDA_MCP_DEV_TOKEN is for local development only")
}

func TestFromEnv_DevClient(t *testing.T) {
	cfg, err := FromEnv(map[string]string{
		"PANDA_API_URL":        "http://localhost:50000",
		"PANDA_MCP_DEV_TOKEN":  "dev-token",
		"PANDA_MCP_DEV_CLIENT": "ChatGPT",
	})
	require.NoError(t, err)
	assert.Equal(t, "chatgpt", cfg.DevClient)

	_, err = FromEnv(map[string]string{
		"PANDA_API_URL":        "http://localhost:50000",
		"PANDA_MCP_DEV_CLIENT": "chat gpt",
	})
	assert.ErrorContains(t, err, "PANDA_MCP_DEV_CLIENT")
}

func TestListenAddress_WithoutDevToken(t *testing.T) {
	cfg, err := FromEnv(map[string]string{"PANDA_API_URL": "http://localhost:50000"})
	require.NoError(t, err)
	assert.Equal(t, ":50010", cfg.ListenAddress(), "all interfaces, as in a container")
}

func TestFromEnv_Codebooks(t *testing.T) {
	cfg, err := FromEnv(map[string]string{"PANDA_API_URL": "http://localhost:50000"})
	require.NoError(t, err)
	assert.Contains(t, cfg.Codebooks, "SYSTEM_TYPE")
	assert.NotContains(t, cfg.Codebooks, "EMPLOYEE", "no codebooks of people by default")
	assert.IsIncreasing(t, cfg.Codebooks)

	cfg, err = FromEnv(map[string]string{"PANDA_API_URL": "http://localhost:50000", "PANDA_MCP_CODEBOOKS": " zone, SYSTEM_TYPE,zone "})
	require.NoError(t, err)
	assert.Equal(t, []string{"SYSTEM_TYPE", "ZONE"}, cfg.Codebooks)

	cfg, err = FromEnv(map[string]string{"PANDA_API_URL": "http://localhost:50000", "PANDA_MCP_CODEBOOKS": ""})
	require.NoError(t, err)
	assert.Empty(t, cfg.Codebooks, "set but empty means none")
}

func TestFromEnv_CodebooksOfPeopleAreRefused(t *testing.T) {
	_, err := FromEnv(map[string]string{
		"PANDA_API_URL":       "http://localhost:50000",
		"PANDA_MCP_CODEBOOKS": "SYSTEM_TYPE,employee,USER,procurementer,bad code",
	})
	require.Error(t, err)
	for _, want := range []string{"EMPLOYEE lists people", "USER lists people", "PROCUREMENTER lists people", `"BAD CODE" is not a codebook code`} {
		assert.Contains(t, err.Error(), want)
	}
}
