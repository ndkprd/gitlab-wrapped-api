// Package gitlab is a minimal GitLab REST API v4 client covering what the stats need.
package gitlab

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"time"
)

const (
	requestTimeout = 10 * time.Second
	perPage        = "100"
	// shortcut: stops after 200 pages (20k items) to bound latency; raise it if real users hit the cap.
	maxPages = 200
)

// ErrNotFound means GitLab returned 404, or the looked-up user does not exist.
var ErrNotFound = errors.New("gitlab: not found")

// UpstreamError is a non-2xx GitLab response other than 404.
type UpstreamError struct {
	StatusCode int
	// RetryAfter is GitLab's Retry-After header value, if any.
	RetryAfter string
}

func (e *UpstreamError) Error() string {
	return fmt.Sprintf("gitlab: upstream status %d", e.StatusCode)
}

// User is a GitLab user account.
type User struct {
	ID        int64  `json:"id"`
	Username  string `json:"username"`
	Name      string `json:"name"`
	State     string `json:"state"`
	AvatarURL string `json:"avatar_url"`
	WebURL    string `json:"web_url"`
}

// PushData is the push payload of a push event.
type PushData struct {
	CommitCount int `json:"commit_count"`
}

// Event is one entry of a user's activity feed.
type Event struct {
	ActionName string    `json:"action_name"`
	TargetType string    `json:"target_type"`
	ProjectID  int64     `json:"project_id"`
	CreatedAt  time.Time `json:"created_at"`
	PushData   *PushData `json:"push_data"`
}

// Project is a GitLab project.
type Project struct {
	ID                int64  `json:"id"`
	Name              string `json:"name"`
	PathWithNamespace string `json:"path_with_namespace"`
	WebURL            string `json:"web_url"`
	StarCount         int    `json:"star_count"`
}

// Client calls one GitLab instance with a private token.
type Client struct {
	baseURL string
	token   string
	http    *http.Client
}

// NewClient returns a client for the instance at baseURL (for example https://gitlab.com).
func NewClient(baseURL, token string) *Client {
	return &Client{baseURL: baseURL, token: token, http: &http.Client{Timeout: requestTimeout}}
}

// FindUser looks a user up by username (case-insensitive on GitLab's side).
func (c *Client) FindUser(ctx context.Context, username string) (User, error) {
	var users []User
	if _, err := c.get(ctx, "/users", url.Values{"username": {username}}, &users); err != nil {
		return User{}, err
	}
	if len(users) == 0 {
		return User{}, ErrNotFound
	}
	return users[0], nil
}

// UserEvents returns the user's events strictly between the after and before dates.
func (c *Client) UserEvents(ctx context.Context, userID int64, after, before time.Time) ([]Event, error) {
	query := url.Values{
		"after":  {after.Format(time.DateOnly)},
		"before": {before.Format(time.DateOnly)},
	}
	return getAll[Event](ctx, c, fmt.Sprintf("/users/%d/events", userID), query)
}

// UserProjects returns the user's personal-namespace projects, most recently active first.
func (c *Client) UserProjects(ctx context.Context, userID int64) ([]Project, error) {
	query := url.Values{"order_by": {"last_activity_at"}, "sort": {"desc"}}
	return getAll[Project](ctx, c, fmt.Sprintf("/users/%d/projects", userID), query)
}

// Project returns one project by ID.
func (c *Client) Project(ctx context.Context, id int64) (Project, error) {
	var project Project
	_, err := c.get(ctx, fmt.Sprintf("/projects/%d", id), nil, &project)
	return project, err
}

// ProjectLanguages returns the project's language shares in percent, e.g. {"Go": 71.3}.
func (c *Client) ProjectLanguages(ctx context.Context, id int64) (map[string]float64, error) {
	languages := map[string]float64{}
	_, err := c.get(ctx, fmt.Sprintf("/projects/%d/languages", id), nil, &languages)
	return languages, err
}

// getAll follows X-Next-Page until the last page or maxPages.
func getAll[T any](ctx context.Context, c *Client, path string, query url.Values) ([]T, error) {
	items := []T{}
	query.Set("per_page", perPage)
	for page := 1; page <= maxPages; page++ {
		query.Set("page", strconv.Itoa(page))
		var batch []T
		header, err := c.get(ctx, path, query, &batch)
		if err != nil {
			return nil, err
		}
		items = append(items, batch...)
		if header.Get("X-Next-Page") == "" {
			break
		}
	}
	return items, nil
}

func (c *Client) get(ctx context.Context, path string, query url.Values, out any) (http.Header, error) {
	endpoint := c.baseURL + "/api/v4" + path
	if len(query) > 0 {
		endpoint += "?" + query.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("PRIVATE-TOKEN", c.token)
	req.Header.Set("Accept", "application/json")

	resp, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("gitlab: GET %s: %w", path, err)
	}
	// Read-only body: a close error has nothing left to lose.
	defer func() { _ = resp.Body.Close() }()

	switch {
	case resp.StatusCode == http.StatusNotFound:
		return nil, ErrNotFound
	case resp.StatusCode < 200 || resp.StatusCode > 299:
		return nil, &UpstreamError{StatusCode: resp.StatusCode, RetryAfter: resp.Header.Get("Retry-After")}
	}
	if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
		return nil, fmt.Errorf("gitlab: decode %s: %w", path, err)
	}
	return resp.Header, nil
}
