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
	"sync"
	"time"
)

const (
	requestTimeout = 10 * time.Second
	perPage        = "100"
	// shortcut: stops after 200 pages (20k items) to bound latency; raise it if real users hit the cap.
	maxPages = 200
	// maxInFlight caps concurrent requests per client so parallel paging stays gentle on GitLab.
	maxInFlight = 10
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
	slots   chan struct{}
}

// NewClient returns a client for the instance at baseURL (for example https://gitlab.com).
func NewClient(baseURL, token string) *Client {
	return &Client{
		baseURL: baseURL,
		token:   token,
		http:    &http.Client{Timeout: requestTimeout},
		slots:   make(chan struct{}, maxInFlight),
	}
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
// Busy users have thousands of events, and GitLab serves them 100 per page, so the
// range is split into calendar-month windows fetched concurrently. Events come back
// grouped by month, oldest month first.
func (c *Client) UserEvents(ctx context.Context, userID int64, after, before time.Time) ([]Event, error) {
	windows := monthWindows(after, before)
	results := make([][]Event, len(windows))
	err := parallel(ctx, len(windows), func(ctx context.Context, i int) error {
		query := url.Values{
			"after":  {windows[i][0].Format(time.DateOnly)},
			"before": {windows[i][1].Format(time.DateOnly)},
		}
		var err error
		results[i], err = getAll[Event](ctx, c, fmt.Sprintf("/users/%d/events", userID), query)
		return err
	})
	if err != nil {
		return nil, err
	}

	events := []Event{}
	for _, batch := range results {
		events = append(events, batch...)
	}
	return events, nil
}

// monthWindows splits the exclusive range (after, before) into contiguous exclusive
// [after, before] date pairs, one per calendar month touched.
func monthWindows(after, before time.Time) [][2]time.Time {
	var windows [][2]time.Time
	for start := after; start.AddDate(0, 0, 1).Before(before); {
		next := start.AddDate(0, 0, 1)
		end := time.Date(next.Year(), next.Month()+1, 1, 0, 0, 0, 0, next.Location())
		if end.After(before) {
			end = before
		}
		windows = append(windows, [2]time.Time{start, end})
		start = end.AddDate(0, 0, -1)
	}
	return windows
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

// getAll returns every page. When GitLab reports X-Total-Pages, pages after the first are
// fetched concurrently; otherwise (over 10k items GitLab omits it) it follows X-Next-Page.
// Either way it stops at maxPages.
func getAll[T any](ctx context.Context, c *Client, path string, query url.Values) ([]T, error) {
	pageQuery := func(page int) url.Values {
		q := url.Values{}
		for k, v := range query {
			q[k] = v
		}
		q.Set("per_page", perPage)
		q.Set("page", strconv.Itoa(page))
		return q
	}

	var first []T
	header, err := c.get(ctx, path, pageQuery(1), &first)
	if err != nil {
		return nil, err
	}
	items := append([]T{}, first...)

	if total, err := strconv.Atoi(header.Get("X-Total-Pages")); err == nil {
		total = min(total, maxPages)
		if total < 2 {
			return items, nil
		}
		pages := make([][]T, total-1)
		err := parallel(ctx, total-1, func(ctx context.Context, i int) error {
			_, err := c.get(ctx, path, pageQuery(i+2), &pages[i])
			return err
		})
		if err != nil {
			return nil, err
		}
		for _, page := range pages {
			items = append(items, page...)
		}
		return items, nil
	}

	for page := 2; page <= maxPages && header.Get("X-Next-Page") != ""; page++ {
		var batch []T
		if header, err = c.get(ctx, path, pageQuery(page), &batch); err != nil {
			return nil, err
		}
		items = append(items, batch...)
	}
	return items, nil
}

// parallel runs fn for 0..n-1 concurrently and returns the first error, canceling the
// rest. The first error is the cause; the others' cancellation errors are not reported.
func parallel(ctx context.Context, n int, fn func(ctx context.Context, i int) error) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var (
		wg       sync.WaitGroup
		errOnce  sync.Once
		firstErr error
	)
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := fn(ctx, i); err != nil {
				errOnce.Do(func() { firstErr = err; cancel() })
			}
		}()
	}
	wg.Wait()
	return firstErr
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

	select {
	case c.slots <- struct{}{}:
		defer func() { <-c.slots }()
	case <-ctx.Done():
		return nil, fmt.Errorf("gitlab: GET %s: %w", path, ctx.Err())
	}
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
