package gitlab

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"sync"
	"testing"
	"time"
)

func newTestClient(t *testing.T, handler http.HandlerFunc) *Client {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	return NewClient(srv.URL, "test-token")
}

func TestUserEventsFollowsPagination(t *testing.T) {
	var calls int
	client := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		calls++
		if got := r.Header.Get("PRIVATE-TOKEN"); got != "test-token" {
			t.Errorf("PRIVATE-TOKEN = %q, want test-token", got)
		}
		if r.URL.Path != "/api/v4/users/7/events" {
			t.Errorf("path = %q", r.URL.Path)
		}
		q := r.URL.Query()
		if q.Get("after") != "2026-02-28" || q.Get("before") != "2026-04-01" || q.Get("per_page") != "100" {
			t.Errorf("query = %v", q)
		}
		page, _ := strconv.Atoi(q.Get("page"))
		if page < 3 {
			w.Header().Set("X-Next-Page", strconv.Itoa(page+1))
		}
		_, _ = fmt.Fprintf(w, `[{"action_name":"pushed to","project_id":%d,"created_at":"2026-03-01T10:00:00Z","push_data":{"commit_count":2}}]`, page)
	})

	// One calendar month, so all pages come from a single window.
	after := time.Date(2026, 2, 28, 0, 0, 0, 0, time.UTC)
	before := time.Date(2026, 4, 1, 0, 0, 0, 0, time.UTC)
	events, err := client.UserEvents(context.Background(), 7, after, before)
	if err != nil {
		t.Fatalf("UserEvents() error = %v", err)
	}
	if calls != 3 || len(events) != 3 {
		t.Fatalf("calls = %d, events = %d, want 3 and 3", calls, len(events))
	}
	if events[2].ProjectID != 3 || events[2].PushData.CommitCount != 2 {
		t.Fatalf("events[2] = %+v", events[2])
	}
}

func TestGetAllFetchesKnownPagesInOrder(t *testing.T) {
	client := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		page, _ := strconv.Atoi(r.URL.Query().Get("page"))
		w.Header().Set("X-Total-Pages", "5")
		_, _ = fmt.Fprintf(w, `[{"id":%d}]`, page)
	})

	projects, err := getAll[Project](context.Background(), client, "/users/7/projects", url.Values{})
	if err != nil {
		t.Fatalf("getAll() error = %v", err)
	}
	if len(projects) != 5 {
		t.Fatalf("got %d projects, want 5", len(projects))
	}
	for i, p := range projects {
		if p.ID != int64(i+1) {
			t.Fatalf("projects[%d].ID = %d, want %d (page order)", i, p.ID, i+1)
		}
	}
}

func TestUserEventsSplitsYearIntoMonths(t *testing.T) {
	var mu sync.Mutex
	windows := map[string]bool{}
	client := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		mu.Lock()
		windows[q.Get("after")+".."+q.Get("before")] = true
		mu.Unlock()
		_, _ = fmt.Fprintf(w, `[{"action_name":"opened","created_at":"%sT10:00:00Z"}]`, q.Get("before"))
	})

	after := time.Date(2025, 12, 31, 0, 0, 0, 0, time.UTC)
	before := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	events, err := client.UserEvents(context.Background(), 7, after, before)
	if err != nil {
		t.Fatalf("UserEvents() error = %v", err)
	}
	if len(windows) != 12 || len(events) != 12 {
		t.Fatalf("windows = %d, events = %d, want 12 and 12", len(windows), len(events))
	}
	for _, want := range []string{"2025-12-31..2026-02-01", "2026-01-31..2026-03-01", "2026-11-30..2027-01-01"} {
		if !windows[want] {
			t.Errorf("missing window %s in %v", want, windows)
		}
	}
	if got := events[0].CreatedAt.Format(time.DateOnly); got != "2026-02-01" {
		t.Errorf("first event from window ending %s, want January window first", got)
	}
}

func TestUserEventsReturnsWindowError(t *testing.T) {
	client := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("after") == "2026-05-31" {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		_, _ = fmt.Fprint(w, `[]`)
	})

	after := time.Date(2025, 12, 31, 0, 0, 0, 0, time.UTC)
	before := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	_, err := client.UserEvents(context.Background(), 7, after, before)
	var upstream *UpstreamError
	if !errors.As(err, &upstream) || upstream.StatusCode != http.StatusInternalServerError {
		t.Fatalf("err = %v, want 500 UpstreamError", err)
	}
}

func TestFindUserEmptyListIsNotFound(t *testing.T) {
	client := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("username") != "ghost" {
			t.Errorf("username query = %q", r.URL.Query().Get("username"))
		}
		_, _ = fmt.Fprint(w, `[]`)
	})
	if _, err := client.FindUser(context.Background(), "ghost"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("FindUser() error = %v, want ErrNotFound", err)
	}
}

func TestProjectNotFound(t *testing.T) {
	client := newTestClient(t, func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, `{"message":"404 Project Not Found"}`, http.StatusNotFound)
	})
	if _, err := client.Project(context.Background(), 1); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Project() error = %v, want ErrNotFound", err)
	}
}

func TestUpstreamError(t *testing.T) {
	tests := []struct {
		name           string
		status         int
		retryAfter     string
		wantRetryAfter string
	}{
		{"server error", http.StatusInternalServerError, "", ""},
		{"rate limited", http.StatusTooManyRequests, "30", "30"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := newTestClient(t, func(w http.ResponseWriter, _ *http.Request) {
				if tt.retryAfter != "" {
					w.Header().Set("Retry-After", tt.retryAfter)
				}
				w.WriteHeader(tt.status)
			})
			_, err := client.ProjectLanguages(context.Background(), 1)
			var upstream *UpstreamError
			if !errors.As(err, &upstream) {
				t.Fatalf("error = %v, want *UpstreamError", err)
			}
			if upstream.StatusCode != tt.status || upstream.RetryAfter != tt.wantRetryAfter {
				t.Fatalf("UpstreamError = %+v", upstream)
			}
		})
	}
}
