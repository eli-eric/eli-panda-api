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

	"panda/mcp/internal/config"
	"panda/mcp/internal/pandaapi"
	"panda/mcp/internal/server"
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

	srv := &http.Server{
		Addr: fmt.Sprintf(":%d", cfg.Port),
		Handler: server.NewHandler(server.Options{
			Version: version,
			API:     pandaapi.New(cfg.APIURL, cfg.APITimeout),
			Logger:  logger,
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
			Int("port", cfg.Port).
			Str("public_url", cfg.PublicURL.String()).
			Str("api_url", cfg.APIURL.String()).
			Strs("toolsets", cfg.Toolsets).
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
