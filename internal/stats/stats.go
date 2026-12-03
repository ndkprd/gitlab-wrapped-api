// Package stats turns GitLab events and projects into the yearly "wrapped" summary.
package stats

import (
	"cmp"
	"maps"
	"math"
	"slices"
	"strings"
	"time"

	"gitlab.com/ndkprd/gitlab-wrapped-api/internal/gitlab"
)

const (
	topCount = 3
	// minWeightedCommits mirrors the reference: below this, languages come from personal projects.
	minWeightedCommits = 3
)

// Stats is the API response body. JSON keys are the public contract.
type Stats struct {
	Year               int          `json:"year"`
	User               User         `json:"user"`
	LongestStreak      int          `json:"longestStreak"`
	TotalCommits       int          `json:"totalCommits"`
	TotalContributions int          `json:"totalContributions"`
	CommitRank         string       `json:"commitRank"`
	CalendarData       []Day        `json:"calendarData"`
	MostActiveDay      Peak         `json:"mostActiveDay"`
	MostActiveMonth    Peak         `json:"mostActiveMonth"`
	StarsEarned        int          `json:"starsEarned"`
	TopLanguages       []string     `json:"topLanguages"`
	MergeRequests      MergeCounts  `json:"mergeRequests"`
	Issues             IssueCounts  `json:"issues"`
	Comments           int          `json:"comments"`
	TopProjects        []TopProject `json:"topProjects"`
}

// User is the public profile shown in the story.
type User struct {
	Username  string `json:"username"`
	Name      string `json:"name"`
	AvatarURL string `json:"avatarUrl"`
	WebURL    string `json:"webUrl"`
}

// Day is one calendar day. Weekday 0 is Sunday.
type Day struct {
	Date              string `json:"date"`
	ContributionCount int    `json:"contributionCount"`
	Weekday           int    `json:"weekday"`
}

// Peak names the busiest weekday or month.
type Peak struct {
	Name    string `json:"name"`
	Commits int    `json:"commits"`
}

// MergeCounts counts merge request activity. Opened also counts reopens.
type MergeCounts struct {
	Opened   int `json:"opened"`
	Merged   int `json:"merged"`
	Approved int `json:"approved"`
}

// IssueCounts counts issue and work item activity. Opened also counts reopens.
type IssueCounts struct {
	Opened int `json:"opened"`
	Closed int `json:"closed"`
}

// TopProject is a project ranked by commits pushed in the year.
type TopProject struct {
	Name              string `json:"name"`
	PathWithNamespace string `json:"pathWithNamespace"`
	WebURL            string `json:"webUrl"`
	Commits           int    `json:"commits"`
}

// Input is everything Compute needs; the caller fetches it from GitLab.
type Input struct {
	Year  int
	Today time.Time
	User  gitlab.User
	// Events may include events outside the year; Compute filters them.
	Events []gitlab.Event
	// PersonalProjects are summed for starsEarned.
	PersonalProjects []gitlab.Project
	// ProjectDetails names the pushed projects; missing IDs are skipped in topProjects.
	ProjectDetails map[int64]gitlab.Project
	TopLanguages   []string
}

// Compute builds the summary for in.Year, cut off at in.Today for the current year.
func Compute(in Input) Stats {
	events := eventsInYear(in.Events, in.Year, in.Today)
	calendar := buildCalendar(events, in.Year, in.Today)
	commits := ProjectCommits(in.Events, in.Year, in.Today)
	totalCommits := sum(slices.Collect(maps.Values(commits)))
	mergeRequests, issues, comments := countTargets(events)

	return Stats{
		Year: in.Year,
		User: User{
			Username:  in.User.Username,
			Name:      in.User.Name,
			AvatarURL: in.User.AvatarURL,
			WebURL:    in.User.WebURL,
		},
		LongestStreak:      longestStreak(calendar),
		TotalCommits:       totalCommits,
		TotalContributions: sum(dayCounts(calendar)),
		CommitRank:         CommitRank(totalCommits),
		CalendarData:       calendar,
		MostActiveDay:      mostActiveDay(calendar),
		MostActiveMonth:    mostActiveMonth(calendar),
		StarsEarned:        starsEarned(in.PersonalProjects),
		TopLanguages:       nonNil(in.TopLanguages),
		MergeRequests:      mergeRequests,
		Issues:             issues,
		Comments:           comments,
		TopProjects:        topProjects(commits, in.ProjectDetails),
	}
}

// ProjectCommits sums pushed commits per project ID within the year.
func ProjectCommits(events []gitlab.Event, year int, today time.Time) map[int64]int {
	commits := map[int64]int{}
	for _, e := range eventsInYear(events, year, today) {
		if isPush(e.ActionName) && e.PushData != nil && e.PushData.CommitCount > 0 {
			commits[e.ProjectID] += e.PushData.CommitCount
		}
	}
	return commits
}

// RankProjects returns project IDs by commits, highest first; ties go to the lower ID.
func RankProjects(commits map[int64]int) []int64 {
	ids := slices.Collect(maps.Keys(commits))
	slices.SortFunc(ids, func(a, b int64) int {
		return cmp.Or(cmp.Compare(commits[b], commits[a]), cmp.Compare(a, b))
	})
	return ids
}

// WeightedLanguages ranks languages of pushed projects, each weighted by sqrt(commits there)
// so one busy project does not hide the rest. It returns nothing below minWeightedCommits.
func WeightedLanguages(commits map[int64]int, languages map[int64]map[string]float64) []string {
	if sum(slices.Collect(maps.Values(commits))) < minWeightedCommits {
		return []string{}
	}
	scores := map[string]float64{}
	for id, count := range commits {
		weight := math.Sqrt(float64(count))
		for name, percent := range languages[id] {
			scores[name] += percent / 100 * weight
		}
	}
	return topKeys(scores)
}

// FallbackLanguages counts the top language of each project and ranks them.
func FallbackLanguages(projectLanguages []map[string]float64) []string {
	scores := map[string]float64{}
	for _, languages := range projectLanguages {
		if top := topKeys(languages); len(top) > 0 {
			scores[top[0]]++
		}
	}
	return topKeys(scores)
}

// CommitRank maps a yearly commit count to the reference rank labels.
func CommitRank(totalCommits int) string {
	switch {
	case totalCommits >= 5000:
		return "Top 0.5%-1%"
	case totalCommits >= 2000:
		return "Top 1%-3%"
	case totalCommits >= 1000:
		return "Top 5%-10%"
	case totalCommits >= 500:
		return "Top 10%-15%"
	case totalCommits >= 200:
		return "Top 25%-30%"
	case totalCommits >= 50:
		return "Median 50%"
	default:
		return "Bottom 30%"
	}
}

// yearRange returns the first and last UTC day of the year, the last capped at today.
func yearRange(year int, today time.Time) (time.Time, time.Time) {
	first := time.Date(year, time.January, 1, 0, 0, 0, 0, time.UTC)
	last := time.Date(year, time.December, 31, 0, 0, 0, 0, time.UTC)
	t := today.UTC()
	if todayDate := time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC); todayDate.Before(last) {
		last = todayDate
	}
	return first, last
}

func eventsInYear(events []gitlab.Event, year int, today time.Time) []gitlab.Event {
	first, last := yearRange(year, today)
	end := last.AddDate(0, 0, 1)
	var kept []gitlab.Event
	for _, e := range events {
		if at := e.CreatedAt.UTC(); !at.Before(first) && at.Before(end) {
			kept = append(kept, e)
		}
	}
	return kept
}

func buildCalendar(events []gitlab.Event, year int, today time.Time) []Day {
	perDay := map[string]int{}
	for _, e := range events {
		if e.ActionName != "transferred" {
			perDay[e.CreatedAt.UTC().Format(time.DateOnly)]++
		}
	}
	first, last := yearRange(year, today)
	calendar := []Day{}
	for d := first; !d.After(last); d = d.AddDate(0, 0, 1) {
		date := d.Format(time.DateOnly)
		calendar = append(calendar, Day{Date: date, ContributionCount: perDay[date], Weekday: int(d.Weekday())})
	}
	return calendar
}

func countTargets(events []gitlab.Event) (MergeCounts, IssueCounts, int) {
	var mergeRequests MergeCounts
	var issues IssueCounts
	var comments int
	for _, e := range events {
		action := e.ActionName
		switch {
		case strings.HasPrefix(action, "commented"):
			comments++
		case e.TargetType == "MergeRequest":
			mergeRequests.Opened += boolInt(strings.HasPrefix(action, "opened"))
			mergeRequests.Merged += boolInt(strings.HasPrefix(action, "accepted"))
			mergeRequests.Approved += boolInt(strings.HasPrefix(action, "approved"))
		case e.TargetType == "Issue" || e.TargetType == "WorkItem":
			issues.Opened += boolInt(strings.HasPrefix(action, "opened"))
			issues.Closed += boolInt(strings.HasPrefix(action, "closed"))
		}
	}
	return mergeRequests, issues, comments
}

func isPush(action string) bool {
	return strings.HasPrefix(action, "pushed") || action == "deleted"
}

func longestStreak(calendar []Day) int {
	longest, current := 0, 0
	for _, d := range calendar {
		if d.ContributionCount == 0 {
			current = 0
			continue
		}
		current++
		longest = max(longest, current)
	}
	return longest
}

// mostActiveDay averages contributions per occurrence of the busiest weekday, like the reference.
func mostActiveDay(calendar []Day) Peak {
	var perWeekday [7]int
	for _, d := range calendar {
		perWeekday[d.Weekday] += d.ContributionCount
	}
	i := peakIndex(perWeekday[:])
	if i < 0 {
		return Peak{}
	}
	weeks := float64(len(calendar)) / 7
	return Peak{Name: time.Weekday(i).String(), Commits: int(math.Round(float64(perWeekday[i]) / weeks))}
}

func mostActiveMonth(calendar []Day) Peak {
	var perMonth [12]int
	for _, d := range calendar {
		date, _ := time.Parse(time.DateOnly, d.Date) // built by buildCalendar, always valid
		perMonth[date.Month()-1] += d.ContributionCount
	}
	i := peakIndex(perMonth[:])
	if i < 0 {
		return Peak{}
	}
	return Peak{Name: time.Month(i + 1).String(), Commits: perMonth[i]}
}

// peakIndex returns the index of the largest positive value (earliest on ties), or -1.
func peakIndex(values []int) int {
	best := -1
	for i, v := range values {
		if v > 0 && (best < 0 || v > values[best]) {
			best = i
		}
	}
	return best
}

func starsEarned(projects []gitlab.Project) int {
	total := 0
	for _, p := range projects {
		total += p.StarCount
	}
	return total
}

func topProjects(commits map[int64]int, details map[int64]gitlab.Project) []TopProject {
	top := []TopProject{}
	for _, id := range RankProjects(commits) {
		project, ok := details[id]
		if !ok {
			continue
		}
		top = append(top, TopProject{
			Name:              project.Name,
			PathWithNamespace: project.PathWithNamespace,
			WebURL:            project.WebURL,
			Commits:           commits[id],
		})
		if len(top) == topCount {
			break
		}
	}
	return top
}

// topKeys returns up to topCount keys with the highest scores; ties sort by name.
func topKeys(scores map[string]float64) []string {
	keys := slices.Collect(maps.Keys(scores))
	slices.SortFunc(keys, func(a, b string) int {
		return cmp.Or(cmp.Compare(scores[b], scores[a]), cmp.Compare(a, b))
	})
	return keys[:min(len(keys), topCount)]
}

func dayCounts(calendar []Day) []int {
	counts := make([]int, len(calendar))
	for i, d := range calendar {
		counts[i] = d.ContributionCount
	}
	return counts
}

func sum(values []int) int {
	total := 0
	for _, v := range values {
		total += v
	}
	return total
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

func nonNil(items []string) []string {
	if items == nil {
		return []string{}
	}
	return items
}
