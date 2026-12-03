package gitlab

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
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
		if q.Get("after") != "2025-12-31" || q.Get("before") != "2027-01-01" || q.Get("per_page") != "100" {
			t.Errorf("query = %v", q)
		}
		page, _ := strconv.Atoi(q.Get("page"))
		if page < 3 {
			w.Header().Set("X-Next-Page", strconv.Itoa(page+1))
		}
		_, _ = fmt.Fprintf(w, `[{"action_name":"pushed to","project_id":%d,"created_at":"2026-03-01T10:00:00Z","push_data":{"commit_count":2}}]`, page)
	})

	after := time.Date(2025, 12, 31, 0, 0, 0, 0, time.UTC)
	before := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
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
