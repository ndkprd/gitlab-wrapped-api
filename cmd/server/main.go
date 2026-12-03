// Command server runs the GitLab Wrapped stats API.
package main

import (
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"

	"gitlab.com/ndkprd/gitlab-wrapped-api/internal/config"
	"gitlab.com/ndkprd/gitlab-wrapped-api/internal/server"
)

func main() {
	cfg, err := config.Load(os.Getenv, time.Now())
	if err != nil {
		log.Fatal().Str("event", "config_invalid").Err(err).Send()
	}
	logFile, err := setupLogger(cfg)
	if err != nil {
		log.Fatal().Str("event", "log_file_open_failed").Err(err).Send()
	}
	if logFile != nil {
		defer func() { _ = logFile.Close() }()
	}

	srv := &http.Server{
		Addr:              ":" + cfg.Port,
		Handler:           server.New(cfg),
		ReadHeaderTimeout: 10 * time.Second,
		// Above the 60s stats deadline so a 504 can still be written.
		WriteTimeout: 75 * time.Second,
	}
	if err := run(srv, cfg); err != nil {
		log.Error().Str("event", "server_failed").Err(err).Send()
		os.Exit(1)
	}
}

// setupLogger writes JSON logs to stdout and, when LOG_FILE is set, to that file too.
func setupLogger(cfg config.Config) (*os.File, error) {
	zerolog.SetGlobalLevel(cfg.LogLevel)
	zerolog.TimeFieldFormat = time.RFC3339Nano
	var out io.Writer = os.Stdout
	var file *os.File
	if cfg.LogFile != "" {
		f, err := os.OpenFile(cfg.LogFile, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
		if err != nil {
			return nil, err
		}
		file = f
		out = zerolog.MultiLevelWriter(os.Stdout, f)
	}
	log.Logger = zerolog.New(out).With().Timestamp().Str("service", "gitlab-wrapped-api").Logger()
	return file, nil
}

// run serves until SIGINT/SIGTERM, then drains in-flight requests.
func run(srv *http.Server, cfg config.Config) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	serveErr := make(chan error, 1)
	go func() { serveErr <- srv.ListenAndServe() }()
	log.Info().Str("event", "server_started").Str("addr", srv.Addr).
		Str("gitlab_url", cfg.GitLabURL).Int("year", cfg.Year).Send()

	select {
	case err := <-serveErr:
		return err
	case <-ctx.Done():
	}
	log.Info().Str("event", "server_stopping").Send()
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 70*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}
