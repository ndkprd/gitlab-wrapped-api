package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"

	"gitlab.com/ndkprd/gitlab-wrapped-api/internal/config"
)

func TestMain(m *testing.M) {
	log.Logger = zerolog.Nop()
	os.Exit(m.Run())
}

// fakeGitLab serves one active user "jdoe" (ID 1) with a push to project 10.
// Overrides replace the handler for a given path.
type fakeGitLab struct {
	userLookups atomic.Int32
	overrides   map[string]http.HandlerFunc
}

func (f *fakeGitLab) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if h, ok := f.overrides[r.URL.Path]; ok {
		h(w, r)
		return
	}
	switch r.URL.Path {
	case "/api/v4/users":
		f.userLookups.Add(1)
		if !strings.EqualFold(r.URL.Query().Get("username"), "jdoe") {
			_, _ = fmt.Fprint(w, `[]`)
			return
		}
		_, _ = fmt.Fprint(w, `[{"id":1,"username":"jdoe","name":"Jane Doe","state":"active","avatar_url":"https://gitlab.test/a.png","web_url":"https://gitlab.test/jdoe"}]`)
	case "/api/v4/users/1/events":
		// Like GitLab, only the window holding the fixture dates (March) returns them.
		if q := r.URL.Query(); q.Get("after") >= "2026-03-03" || q.Get("before") <= "2026-03-04" {
			_, _ = fmt.Fprint(w, `[]`)
			return
		}
		_, _ = fmt.Fprint(w, `[
			{"action_name":"pushed to","project_id":10,"created_at":"2026-03-03T10:00:00Z","push_data":{"commit_count":5}},
			{"action_name":"accepted","target_type":"MergeRequest","project_id":10,"created_at":"2026-03-04T10:00:00Z"}
		]`)
	case "/api/v4/users/1/projects":
		_, _ = fmt.Fprint(w, `[{"id":10,"name":"api","path_with_namespace":"jdoe/api","web_url":"https://gitlab.test/jdoe/api","star_count":7}]`)
	case "/api/v4/projects/10":
		_, _ = fmt.Fprint(w, `{"id":10,"name":"api","path_with_namespace":"jdoe/api","web_url":"https://gitlab.test/jdoe/api"}`)
	case "/api/v4/projects/10/languages":
		_, _ = fmt.Fprint(w, `{"Go":80.5,"Shell":19.5}`)
	default:
		http.NotFound(w, r)
	}
}

func newTestServer(t *testing.T, overrides map[string]http.HandlerFunc) (http.Handler, *fakeGitLab) {
	t.Helper()
	fake := &fakeGitLab{overrides: overrides}
	upstream := httptest.NewServer(fake)
	t.Cleanup(upstream.Close)
	handler := New(config.Config{
		GitLabURL:      upstream.URL,
		Token:          "test-token",
		Year:           2026,
		AllowedOrigins: []string{"https://web.test"},
	})
	return handler, fake
}

func do(handler http.Handler, method, target string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(method, target, nil))
	return rec
}

func decode(t *testing.T, rec *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var body map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode %q: %v", rec.Body.String(), err)
	}
	return body
}

func TestStatsOK(t *testing.T) {
	handler, _ := newTestServer(t, nil)
	rec := do(handler, http.MethodGet, "/api/stats?username=jdoe")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body %s", rec.Code, rec.Body)
	}
	body := decode(t, rec)
	keys := []string{
		"year", "user", "longestStreak", "totalCommits", "totalContributions", "commitRank",
		"calendarData", "mostActiveDay", "mostActiveMonth", "starsEarned", "topLanguages",
		"mergeRequests", "issues", "comments", "topProjects",
	}
	for _, key := range keys {
		if _, ok := body[key]; !ok {
			t.Errorf("missing key %q", key)
		}
	}
	if len(body) != len(keys) {
		t.Errorf("got %d keys, want %d", len(body), len(keys))
	}
	if body["totalCommits"] != 5.0 || body["starsEarned"] != 7.0 {
		t.Errorf("totalCommits = %v, starsEarned = %v", body["totalCommits"], body["starsEarned"])
	}
	if got := fmt.Sprint(body["topLanguages"]); got != "[Go Shell]" {
		t.Errorf("topLanguages = %s", got)
	}
	projects := body["topProjects"].([]any)
	if len(projects) != 1 || projects[0].(map[string]any)["pathWithNamespace"] != "jdoe/api" {
		t.Errorf("topProjects = %v", projects)
	}
	if body["mergeRequests"].(map[string]any)["merged"] != 1.0 {
		t.Errorf("mergeRequests = %v", body["mergeRequests"])
	}
}

func TestStatsErrors(t *testing.T) {
	failWith := func(status int, retryAfter string) http.HandlerFunc {
		return func(w http.ResponseWriter, _ *http.Request) {
			if retryAfter != "" {
				w.Header().Set("Retry-After", retryAfter)
			}
			w.WriteHeader(status)
		}
	}
	blocked := func(w http.ResponseWriter, _ *http.Request) {
		_, _ = fmt.Fprint(w, `[{"id":1,"username":"jdoe","state":"blocked"}]`)
	}
	tests := []struct {
		name           string
		method         string
		target         string
		overrides      map[string]http.HandlerFunc
		wantStatus     int
		wantRetryAfter string
	}{
		{"missing username", http.MethodGet, "/api/stats", nil, http.StatusBadRequest, ""},
		{"invalid username", http.MethodGet, "/api/stats?username=-bad%20name", nil, http.StatusBadRequest, ""},
		{"unknown user", http.MethodGet, "/api/stats?username=ghost", nil, http.StatusNotFound, ""},
		{"blocked user", http.MethodGet, "/api/stats?username=jdoe", map[string]http.HandlerFunc{"/api/v4/users": blocked}, http.StatusNotFound, ""},
		{"upstream 500", http.MethodGet, "/api/stats?username=jdoe", map[string]http.HandlerFunc{"/api/v4/users/1/events": failWith(500, "")}, http.StatusBadGateway, ""},
		{"rate limited", http.MethodGet, "/api/stats?username=jdoe", map[string]http.HandlerFunc{"/api/v4/users": failWith(429, "42")}, http.StatusServiceUnavailable, "42"},
		{"wrong method", http.MethodPost, "/api/stats?username=jdoe", nil, http.StatusMethodNotAllowed, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			handler, _ := newTestServer(t, tt.overrides)
			rec := do(handler, tt.method, tt.target)
			if rec.Code != tt.wantStatus {
				t.Fatalf("status = %d, want %d, body %s", rec.Code, tt.wantStatus, rec.Body)
			}
			if msg, ok := decode(t, rec)["error"].(string); !ok || msg == "" {
				t.Errorf("body %s has no error message", rec.Body)
			}
			if got := rec.Header().Get("Retry-After"); got != tt.wantRetryAfter {
				t.Errorf("Retry-After = %q, want %q", got, tt.wantRetryAfter)
			}
		})
	}
}

func TestStatsPrivateProfileGivesZeros(t *testing.T) {
	forbidden := func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusForbidden) }
	handler, _ := newTestServer(t, map[string]http.HandlerFunc{
		"/api/v4/users/1/events":   forbidden,
		"/api/v4/users/1/projects": http.NotFound,
	})
	rec := do(handler, http.MethodGet, "/api/stats?username=jdoe")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body %s", rec.Code, rec.Body)
	}
	body := decode(t, rec)
	if body["totalContributions"] != 0.0 || fmt.Sprint(body["topLanguages"]) != "[]" {
		t.Fatalf("body = %s", rec.Body)
	}
}

func TestStatsCacheHit(t *testing.T) {
	handler, fake := newTestServer(t, nil)
	for _, name := range []string{"jdoe", "JDoe"} {
		if rec := do(handler, http.MethodGet, "/api/stats?username="+name); rec.Code != http.StatusOK {
			t.Fatalf("status = %d for %s", rec.Code, name)
		}
	}
	if got := fake.userLookups.Load(); got != 1 {
		t.Fatalf("GitLab user lookups = %d, want 1", got)
	}
}

func TestCORSPreflight(t *testing.T) {
	handler, _ := newTestServer(t, nil)
	req := httptest.NewRequest(http.MethodOptions, "/api/stats", nil)
	req.Header.Set("Origin", "https://web.test")
	req.Header.Set("Access-Control-Request-Method", "GET")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusNoContent {
		t.Fatalf("status = %d", rec.Code)
	}
	want := map[string]string{
		"Access-Control-Allow-Origin":  "https://web.test",
		"Access-Control-Allow-Methods": "GET, OPTIONS",
		"Vary":                         "Origin",
	}
	for header, value := range want {
		if got := rec.Header().Get(header); got != value {
			t.Errorf("%s = %q, want %q", header, got, value)
		}
	}
}

func TestCORSRejectsUnknownOrigin(t *testing.T) {
	handler, _ := newTestServer(t, nil)
	req := httptest.NewRequest(http.MethodGet, "/healthz", nil)
	req.Header.Set("Origin", "https://evil.test")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || rec.Header().Get("Access-Control-Allow-Origin") != "" {
		t.Fatalf("status = %d, allow-origin = %q", rec.Code, rec.Header().Get("Access-Control-Allow-Origin"))
	}
}

func TestDocsEndpoints(t *testing.T) {
	handler, _ := newTestServer(t, nil)
	tests := []struct {
		path        string
		contentType string
		bodyPart    string
	}{
		{"/openapi.yml", "yaml", "openapi: 3.1.0"},
		{"/docs", "text/html", "@scalar/api-reference"},
	}
	for _, tt := range tests {
		rec := do(handler, http.MethodGet, tt.path)
		if rec.Code != http.StatusOK || !strings.Contains(rec.Header().Get("Content-Type"), tt.contentType) {
			t.Errorf("%s: status = %d, Content-Type = %q", tt.path, rec.Code, rec.Header().Get("Content-Type"))
		}
		if !strings.Contains(rec.Body.String(), tt.bodyPart) {
			t.Errorf("%s: body lacks %q", tt.path, tt.bodyPart)
		}
	}
}
