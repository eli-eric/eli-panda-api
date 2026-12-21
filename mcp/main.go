// Command panda-mcp is the MCP server that lets Claude and ChatGPT read PANDA
// data as the signed-in user. See README.md and Jira epic BSD-17.
package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/joho/godotenv"
	"github.com/rs/zerolog"

	"panda/mcp/internal/auth"
	"panda/mcp/internal/config"
	"panda/mcp/internal/pandaapi"
	"panda/mcp/internal/server"
	"panda/mcp/internal/tools"
	"panda/mcp/internal/toolset"
)

// version is set at build time with -ldflags "-X main.version=...".
var version = "dev"

const shutdownTimeout = 10 * time.Second

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "panda-mcp:", err)
		os.Exit(1)
	}
}

func run() error {
	// A .env file is optional and only meant for local development. Values
	// already set in the environment win.
	if err := godotenv.Load(); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("reading .env: %w", err)
	}

	cfg, err := config.Load()
	if err != nil {
		return fmt.Errorf("invalid configuration:\n%w", err)
	}

	logger := zerolog.New(os.Stdout).Level(cfg.LogLevel).With().
		Timestamp().
		Str("service", "panda-mcp").
		Logger()

	api := pandaapi.New(cfg.APIURL, cfg.APITimeout)

	// The policy checks every tool definition; a tool that isn't read-only or
	// doesn't declare its PANDA role stops the service here.
	policy, err := toolset.NewPolicy(tools.Catalog(tools.Deps{API: api, WebURL: cfg.WebURL, Codebooks: cfg.Codebooks, Logger: logger}), cfg.Toolsets, cfg.ClientProfiles)
	if err != nil {
		return fmt.Errorf("invalid tool definitions:\n%w", err)
	}

	// Until Entra sign-in (BSD-19) exists, the only way to sign in is the
	// local-only dev sign-in. Without it, callers have no identity and see no
	// tools.
	var authenticate func(http.Handler) http.Handler
	if cfg.DevToken != "" {
		ctx, cancel := context.WithTimeout(context.Background(), cfg.APITimeout)
		id, err := auth.ResolveDevIdentity(ctx, api, cfg.DevToken, cfg.DevClient)
		cancel()
		if err != nil {
			return fmt.Errorf("dev sign-in: %w", err)
		}
		logger.Warn().
			Str("user_uid", id.UserUID).
			Strs("roles", id.Roles).
			Str("client", id.Client).
			Msg("DEV SIGN-IN ACTIVE: every request acts as this PANDA user. Listening on 127.0.0.1 only. Never use this on a server.")
		authenticate = auth.DevSignIn(id)
	}

	srv := &http.Server{
		Addr: cfg.ListenAddress(),
		Handler: server.NewHandler(server.Options{
			Version:      version,
			API:          api,
			Logger:       logger,
			Policy:       policy,
			Authenticate: authenticate,
		}),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      60 * time.Second,
		IdleTimeout:       120 * time.Second,
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	serveErr := make(chan error, 1)
	go func() {
		logger.Info().
			Str("version", version).
			Str("listen_address", cfg.ListenAddress()).
			Str("public_url", cfg.PublicURL.String()).
			Str("api_url", cfg.APIURL.String()).
			Strs("toolsets", cfg.Toolsets).
			Interface("client_profiles", cfg.ClientProfiles).
			Msg("panda-mcp listening")
		serveErr <- srv.ListenAndServe()
	}()

	select {
	case err := <-serveErr:
		return err
	case <-ctx.Done():
	}

	logger.Info().Msg("shutting down")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()
	return srv.Shutdown(shutdownCtx)
}
