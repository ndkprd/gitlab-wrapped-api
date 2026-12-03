// Package config loads and validates the service configuration from environment variables.
package config

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/rs/zerolog"
)

// firstYear is the year GitLab was first released; no activity can predate it.
const firstYear = 2011

// Config holds the validated service settings.
type Config struct {
	GitLabURL      string
	Token          string
	Year           int
	Port           string
	AllowedOrigins []string
	LogLevel       zerolog.Level
	LogFile        string
}

// Load reads the configuration through getenv and validates it. now decides the
// default and maximum year.
func Load(getenv func(string) string, now time.Time) (Config, error) {
	cfg := Config{
		GitLabURL:      strings.TrimRight(strings.TrimSpace(getenv("GITLAB_URL")), "/"),
		Token:          strings.TrimSpace(getenv("GITLAB_WRAPPED_TOKEN")),
		Port:           orDefault(getenv("PORT"), "8080"),
		AllowedOrigins: splitList(orDefault(getenv("CORS_ALLOWED_ORIGINS"), "*")),
		LogFile:        strings.TrimSpace(getenv("LOG_FILE")),
	}
	if cfg.GitLabURL == "" {
		return Config{}, errors.New("GITLAB_URL is required")
	}
	if cfg.Token == "" {
		return Config{}, errors.New("GITLAB_WRAPPED_TOKEN is required")
	}

	year, err := parseYear(getenv("GITLAB_WRAPPED_YEAR"), now.UTC().Year())
	if err != nil {
		return Config{}, err
	}
	cfg.Year = year

	level, err := zerolog.ParseLevel(strings.ToLower(orDefault(getenv("LOG_LEVEL"), "info")))
	if err != nil {
		return Config{}, fmt.Errorf("LOG_LEVEL: %w", err)
	}
	cfg.LogLevel = level
	return cfg, nil
}

func parseYear(raw string, currentYear int) (int, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return currentYear, nil
	}
	year, err := strconv.Atoi(raw)
	if err != nil {
		return 0, fmt.Errorf("GITLAB_WRAPPED_YEAR %q is not an integer", raw)
	}
	if year < firstYear || year > currentYear {
		return 0, fmt.Errorf("GITLAB_WRAPPED_YEAR %d must be between %d and %d", year, firstYear, currentYear)
	}
	return year, nil
}

func orDefault(value, fallback string) string {
	if v := strings.TrimSpace(value); v != "" {
		return v
	}
	return fallback
}

func splitList(raw string) []string {
	var items []string
	for item := range strings.SplitSeq(raw, ",") {
		if item = strings.TrimSpace(item); item != "" {
			items = append(items, item)
		}
	}
	return items
}
