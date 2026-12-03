package config

import (
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/rs/zerolog"
)

var now = time.Date(2026, 12, 4, 10, 0, 0, 0, time.UTC)

func envFrom(vars map[string]string) func(string) string {
	return func(key string) string { return vars[key] }
}

func validEnv() map[string]string {
	return map[string]string{
		"GITLAB_URL":           "https://gitlab.com/",
		"GITLAB_WRAPPED_TOKEN": "secret",
	}
}

func TestLoadErrors(t *testing.T) {
	tests := []struct {
		name    string
		key     string
		value   string
		wantErr string
	}{
		{"missing URL", "GITLAB_URL", "", "GITLAB_URL is required"},
		{"missing token", "GITLAB_WRAPPED_TOKEN", "", "GITLAB_WRAPPED_TOKEN is required"},
		{"year not integer", "GITLAB_WRAPPED_YEAR", "abc", "not an integer"},
		{"year before GitLab", "GITLAB_WRAPPED_YEAR", "2010", "must be between"},
		{"future year", "GITLAB_WRAPPED_YEAR", "2027", "must be between"},
		{"bad log level", "LOG_LEVEL", "loud", "LOG_LEVEL"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			env := validEnv()
			env[tt.key] = tt.value
			_, err := Load(envFrom(env), now)
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("Load() error = %v, want it to contain %q", err, tt.wantErr)
			}
		})
	}
}

func TestLoadDefaults(t *testing.T) {
	cfg, err := Load(envFrom(validEnv()), now)
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	want := Config{
		GitLabURL:      "https://gitlab.com",
		Token:          "secret",
		Year:           2026,
		Port:           "8080",
		AllowedOrigins: []string{"*"},
		LogLevel:       zerolog.InfoLevel,
	}
	if !reflect.DeepEqual(cfg, want) {
		t.Fatalf("Load() = %+v, want %+v", cfg, want)
	}
}

func TestLoadOverrides(t *testing.T) {
	env := validEnv()
	env["GITLAB_WRAPPED_YEAR"] = "2024"
	env["PORT"] = "9090"
	env["CORS_ALLOWED_ORIGINS"] = "https://a.test, https://b.test,"
	env["LOG_LEVEL"] = "DEBUG"
	cfg, err := Load(envFrom(env), now)
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if cfg.Year != 2024 || cfg.Port != "9090" || cfg.LogLevel != zerolog.DebugLevel {
		t.Fatalf("Load() = %+v, want year 2024, port 9090, debug level", cfg)
	}
	if want := []string{"https://a.test", "https://b.test"}; !reflect.DeepEqual(cfg.AllowedOrigins, want) {
		t.Fatalf("AllowedOrigins = %v, want %v", cfg.AllowedOrigins, want)
	}
}
