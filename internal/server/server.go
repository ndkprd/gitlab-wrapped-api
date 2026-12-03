// Package server exposes the stats API over HTTP.
package server

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/rs/zerolog/log"

	"gitlab.com/ndkprd/gitlab-wrapped-api/internal/config"
	"gitlab.com/ndkprd/gitlab-wrapped-api/internal/gitlab"
	"gitlab.com/ndkprd/gitlab-wrapped-api/internal/stats"
)

const (
	cacheTTL = 15 * time.Minute
	// fetchTimeout bounds one whole stats computation; past it the request gets 504.
	fetchTimeout = 60 * time.Second
)

var usernamePattern = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]{0,254}$`)

type server struct {
	client *gitlab.Client
	year   int
	cache  *cache
}

// New returns the API handler with CORS and access logging applied.
func New(cfg config.Config) http.Handler {
	s := &server{
		client: gitlab.NewClient(cfg.GitLabURL, cfg.Token),
		year:   cfg.Year,
		cache:  newCache(cacheTTL),
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/api/stats", s.handleStats)
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	})
	mux.HandleFunc("GET /openapi.yml", handleOpenAPI)
	mux.HandleFunc("GET /docs", handleDocs)
	return accessLog(cors(cfg.AllowedOrigins, mux))
}

func (s *server) handleStats(w http.ResponseWriter, r *http.Request) {
	// Matched without a method pattern so 405 also gets the JSON error body.
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	username := r.URL.Query().Get("username")
	if username == "" {
		writeError(w, http.StatusBadRequest, "username is required")
		return
	}
	if !usernamePattern.MatchString(username) {
		writeError(w, http.StatusBadRequest, "username is invalid")
		return
	}

	info := requestInfoFrom(r.Context())
	info.username = username
	result, hit, err := s.cache.get(strings.ToLower(username), func() (stats.Stats, error) {
		// Detached from the request so one client hanging up does not fail callers sharing the fetch.
		ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), fetchTimeout)
		defer cancel()
		return s.fetchStats(ctx, username)
	})
	info.cacheHit = hit
	if err != nil {
		s.writeFetchError(w, info, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (s *server) writeFetchError(w http.ResponseWriter, info *requestInfo, err error) {
	var upstream *gitlab.UpstreamError
	var netErr net.Error
	logger := log.With().Str("request_id", info.id).Str("username", info.username).Err(err).Logger()
	switch {
	case errors.Is(err, gitlab.ErrNotFound):
		writeError(w, http.StatusNotFound, "user not found")
	case errors.As(err, &upstream) && upstream.StatusCode == http.StatusTooManyRequests:
		logger.Warn().Str("event", "gitlab_rate_limited").Str("retry_after", upstream.RetryAfter).Send()
		if upstream.RetryAfter != "" {
			w.Header().Set("Retry-After", upstream.RetryAfter)
		}
		writeError(w, http.StatusServiceUnavailable, "GitLab rate limit reached, try again later")
	case errors.Is(err, context.DeadlineExceeded) || (errors.As(err, &netErr) && netErr.Timeout()):
		logger.Warn().Str("event", "gitlab_timed_out").Send()
		writeError(w, http.StatusGatewayTimeout, "GitLab took too long to respond")
	default:
		logger.Error().Str("event", "gitlab_request_failed").Send()
		writeError(w, http.StatusBadGateway, "GitLab upstream error")
	}
}

func writeError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, map[string]string{"error": message})
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(body); err != nil {
		log.Warn().Str("event", "response_write_failed").Err(err).Send()
	}
}
