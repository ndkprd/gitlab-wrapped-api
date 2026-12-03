package server

import (
	"context"
	"errors"
	"maps"
	"net/http"
	"slices"
	"sync"
	"time"

	"gitlab.com/ndkprd/gitlab-wrapped-api/internal/gitlab"
	"gitlab.com/ndkprd/gitlab-wrapped-api/internal/stats"
)

const (
	maxConcurrentCalls = 8
	topProjectCount    = 3
	// fallbackProjectCount caps the per-project language calls of the fallback path.
	fallbackProjectCount = 20
)

// fetchStats gathers everything for one user from GitLab and computes the stats.
func (s *server) fetchStats(ctx context.Context, username string) (stats.Stats, error) {
	user, err := s.client.FindUser(ctx, username)
	if err != nil {
		return stats.Stats{}, err
	}
	if user.State != "active" {
		return stats.Stats{}, gitlab.ErrNotFound // blocked, banned and deactivated users stay hidden
	}

	today := time.Now().UTC()
	after := time.Date(s.year-1, time.December, 31, 0, 0, 0, 0, time.UTC)
	before := time.Date(s.year+1, time.January, 1, 0, 0, 0, 0, time.UTC)
	events, err := hiddenAsEmpty(s.client.UserEvents(ctx, user.ID, after, before))
	if err != nil {
		return stats.Stats{}, err
	}
	projects, err := hiddenAsEmpty(s.client.UserProjects(ctx, user.ID))
	if err != nil {
		return stats.Stats{}, err
	}

	commits := stats.ProjectCommits(events, s.year, today)
	ranked := stats.RankProjects(commits)
	details, err := fetchEach(ctx, ranked[:min(len(ranked), topProjectCount)], s.client.Project)
	if err != nil {
		return stats.Stats{}, err
	}
	languages, err := s.topLanguages(ctx, commits, projects)
	if err != nil {
		return stats.Stats{}, err
	}

	return stats.Compute(stats.Input{
		Year:             s.year,
		Today:            today,
		User:             user,
		Events:           events,
		PersonalProjects: projects,
		ProjectDetails:   details,
		TopLanguages:     languages,
	}), nil
}

// topLanguages weights the pushed projects' languages, falling back to the user's most
// recently active personal projects when that gives nothing.
func (s *server) topLanguages(ctx context.Context, commits map[int64]int, projects []gitlab.Project) ([]string, error) {
	if len(commits) > 0 {
		pushed, err := fetchEach(ctx, slices.Collect(maps.Keys(commits)), s.client.ProjectLanguages)
		if err != nil {
			return nil, err
		}
		if languages := stats.WeightedLanguages(commits, pushed); len(languages) > 0 {
			return languages, nil
		}
	}

	ids := make([]int64, 0, fallbackProjectCount)
	for _, p := range projects[:min(len(projects), fallbackProjectCount)] {
		ids = append(ids, p.ID)
	}
	perProject, err := fetchEach(ctx, ids, s.client.ProjectLanguages)
	if err != nil {
		return nil, err
	}
	return stats.FallbackLanguages(slices.Collect(maps.Values(perProject))), nil
}

// fetchEach calls fetch for every ID with bounded concurrency. IDs GitLab hides
// (403/404) are left out of the result; any other error aborts the batch.
func fetchEach[T any](ctx context.Context, ids []int64, fetch func(context.Context, int64) (T, error)) (map[int64]T, error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	var (
		wg       sync.WaitGroup
		mu       sync.Mutex
		firstErr error
		results  = make(map[int64]T, len(ids))
		slots    = make(chan struct{}, maxConcurrentCalls)
	)
	for _, id := range ids {
		wg.Go(func() {
			slots <- struct{}{}
			defer func() { <-slots }()
			value, err := fetch(ctx, id)
			mu.Lock()
			defer mu.Unlock()
			switch {
			case isHidden(err):
			case err != nil:
				if firstErr == nil {
					firstErr = err
					cancel()
				}
			default:
				results[id] = value
			}
		})
	}
	wg.Wait()
	return results, firstErr
}

// hiddenAsEmpty treats a 403/404 as no data: private profiles hide their activity.
func hiddenAsEmpty[T any](items []T, err error) ([]T, error) {
	if isHidden(err) {
		return nil, nil
	}
	return items, err
}

func isHidden(err error) bool {
	var upstream *gitlab.UpstreamError
	return errors.Is(err, gitlab.ErrNotFound) ||
		(errors.As(err, &upstream) && upstream.StatusCode == http.StatusForbidden)
}
