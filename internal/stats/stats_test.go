package stats

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"

	"gitlab.com/ndkprd/gitlab-wrapped-api/internal/gitlab"
)

var endOf2026 = time.Date(2026, 12, 31, 23, 0, 0, 0, time.UTC)

func at(date string) time.Time {
	t, err := time.Parse(time.DateOnly, date)
	if err != nil {
		panic(err)
	}
	return t.Add(12 * time.Hour)
}

func push(date string, project int64, commits int) gitlab.Event {
	return gitlab.Event{
		ActionName: "pushed to",
		ProjectID:  project,
		CreatedAt:  at(date),
		PushData:   &gitlab.PushData{CommitCount: commits},
	}
}

func event(date, action, target string) gitlab.Event {
	return gitlab.Event{ActionName: action, TargetType: target, CreatedAt: at(date)}
}

func TestComputeNoEvents(t *testing.T) {
	got := Compute(Input{Year: 2026, Today: endOf2026})

	if got.TotalCommits != 0 || got.TotalContributions != 0 || got.LongestStreak != 0 {
		t.Fatalf("counts = %+v, want zeros", got)
	}
	if got.MostActiveDay != (Peak{}) || got.MostActiveMonth != (Peak{}) {
		t.Fatalf("peaks = %+v %+v, want zero", got.MostActiveDay, got.MostActiveMonth)
	}
	if len(got.CalendarData) != 365 {
		t.Fatalf("calendar days = %d, want 365", len(got.CalendarData))
	}
	body, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"topLanguages":[]`, `"topProjects":[]`, `"commitRank":"Bottom 30%"`} {
		if !strings.Contains(string(body), want) {
			t.Errorf("JSON missing %s: %s", want, body)
		}
	}
	if strings.Contains(string(body), "null") {
		t.Errorf("JSON contains null: %s", body)
	}
}

func TestComputeStreakAcrossMonthBoundary(t *testing.T) {
	events := []gitlab.Event{
		event("2026-01-10", "opened", "Issue"),
		event("2026-01-30", "commented on", "Note"),
		event("2026-01-31", "commented on", "DiffNote"),
		event("2026-02-01", "approved", "MergeRequest"),
		event("2026-02-02", "accepted", "MergeRequest"),
		event("2026-02-03", "transferred", "Project"), // not a contribution, breaks the streak
	}
	got := Compute(Input{Year: 2026, Today: endOf2026, Events: events})
	if got.LongestStreak != 4 {
		t.Fatalf("LongestStreak = %d, want 4", got.LongestStreak)
	}
	if got.TotalContributions != 5 {
		t.Fatalf("TotalContributions = %d, want 5", got.TotalContributions)
	}
}

func TestComputeCountsTargets(t *testing.T) {
	events := []gitlab.Event{
		event("2026-03-02", "opened", "MergeRequest"),
		event("2026-03-02", "accepted", "MergeRequest"),
		event("2026-03-02", "approved", "MergeRequest"),
		event("2026-03-02", "opened", "Issue"),
		event("2026-03-02", "opened", "WorkItem"),
		event("2026-03-02", "closed", "WorkItem"),
		event("2026-03-02", "commented on", "DiscussionNote"),
		event("2026-03-02", "commented on", "Note"),
	}
	got := Compute(Input{Year: 2026, Today: endOf2026, Events: events})
	if want := (MergeCounts{Opened: 1, Merged: 1, Approved: 1}); got.MergeRequests != want {
		t.Errorf("MergeRequests = %+v, want %+v", got.MergeRequests, want)
	}
	if want := (IssueCounts{Opened: 2, Closed: 1}); got.Issues != want {
		t.Errorf("Issues = %+v, want %+v", got.Issues, want)
	}
	if got.Comments != 2 {
		t.Errorf("Comments = %d, want 2", got.Comments)
	}
	// 2026-03-02 is a Monday: 8 events / (365/7 weeks) rounds to 0, so the peak keeps the name only.
	if got.MostActiveDay.Name != "Monday" || got.MostActiveMonth != (Peak{Name: "March", Commits: 8}) {
		t.Errorf("peaks = %+v %+v", got.MostActiveDay, got.MostActiveMonth)
	}
}

func TestComputeBulkPushAddsNoCommits(t *testing.T) {
	events := []gitlab.Event{
		push("2026-05-01", 1, 4),
		push("2026-05-02", 1, 0), // bulk push over the limit
		{ActionName: "pushed new", ProjectID: 2, CreatedAt: at("2026-05-03"), PushData: &gitlab.PushData{CommitCount: 0}},
	}
	details := map[int64]gitlab.Project{
		1: {Name: "api", PathWithNamespace: "jdoe/api", WebURL: "https://gitlab.test/jdoe/api"},
		2: {Name: "web"},
	}
	got := Compute(Input{Year: 2026, Today: endOf2026, Events: events, ProjectDetails: details})
	if got.TotalCommits != 4 || got.TotalContributions != 3 {
		t.Fatalf("TotalCommits = %d, TotalContributions = %d, want 4 and 3", got.TotalCommits, got.TotalContributions)
	}
	want := []TopProject{{Name: "api", PathWithNamespace: "jdoe/api", WebURL: "https://gitlab.test/jdoe/api", Commits: 4}}
	if !reflect.DeepEqual(got.TopProjects, want) {
		t.Fatalf("TopProjects = %+v, want %+v", got.TopProjects, want)
	}
}

func TestTopProjectsSkipsMissingAndCapsAtThree(t *testing.T) {
	events := []gitlab.Event{
		push("2026-01-01", 1, 50), push("2026-01-01", 2, 40), push("2026-01-01", 3, 30),
		push("2026-01-01", 4, 20), push("2026-01-01", 5, 10),
	}
	details := map[int64]gitlab.Project{1: {Name: "a"}, 3: {Name: "c"}, 4: {Name: "d"}, 5: {Name: "e"}}
	got := Compute(Input{Year: 2026, Today: endOf2026, Events: events, ProjectDetails: details})
	var names []string
	for _, p := range got.TopProjects {
		names = append(names, p.Name)
	}
	if want := []string{"a", "c", "d"}; !reflect.DeepEqual(names, want) {
		t.Fatalf("TopProjects names = %v, want %v", names, want)
	}
}

func TestCommitRankEdges(t *testing.T) {
	tests := []struct {
		commits int
		want    string
	}{
		{0, "Bottom 30%"},
		{49, "Bottom 30%"},
		{50, "Median 50%"},
		{199, "Median 50%"},
		{200, "Top 25%-30%"},
		{500, "Top 10%-15%"},
		{1000, "Top 5%-10%"},
		{2000, "Top 1%-3%"},
		{4999, "Top 1%-3%"},
		{5000, "Top 0.5%-1%"},
	}
	for _, tt := range tests {
		if got := CommitRank(tt.commits); got != tt.want {
			t.Errorf("CommitRank(%d) = %q, want %q", tt.commits, got, tt.want)
		}
	}
}

func TestCalendarRange(t *testing.T) {
	tests := []struct {
		name     string
		year     int
		today    time.Time
		wantDays int
		wantLast string
	}{
		{"leap year", 2024, endOf2026, 366, "2024-12-31"},
		{"current year cut at today", 2026, time.Date(2026, 12, 4, 23, 59, 0, 0, time.UTC), 338, "2026-12-04"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			events := []gitlab.Event{
				event(tt.wantLast, "opened", "Issue"),
				{ActionName: "opened", TargetType: "Issue", CreatedAt: time.Date(tt.year+1, 1, 1, 0, 0, 0, 0, time.UTC)},
				{ActionName: "opened", TargetType: "Issue", CreatedAt: time.Date(tt.year-1, 12, 31, 23, 59, 0, 0, time.UTC)},
			}
			got := Compute(Input{Year: tt.year, Today: tt.today, Events: events})
			days := got.CalendarData
			if len(days) != tt.wantDays || days[0].Date != fmtYearStart(tt.year) || days[len(days)-1].Date != tt.wantLast {
				t.Fatalf("calendar = %d days, %s..%s", len(days), days[0].Date, days[len(days)-1].Date)
			}
			if days[0].Weekday != int(time.Date(tt.year, 1, 1, 0, 0, 0, 0, time.UTC).Weekday()) {
				t.Errorf("first weekday = %d", days[0].Weekday)
			}
			if got.TotalContributions != 1 {
				t.Errorf("TotalContributions = %d, want 1 (out-of-range events dropped)", got.TotalContributions)
			}
		})
	}
}

func fmtYearStart(year int) string {
	return time.Date(year, 1, 1, 0, 0, 0, 0, time.UTC).Format(time.DateOnly)
}

func TestMostActiveDayAverage(t *testing.T) {
	var events []gitlab.Event
	// 2024-01-02 and 2024-01-09 are Tuesdays: 366 events over 366/7 weeks averages 7.
	for range 183 {
		events = append(events, event("2024-01-02", "opened", "Issue"), event("2024-01-09", "opened", "Issue"))
	}
	got := Compute(Input{Year: 2024, Today: endOf2026, Events: events})
	if want := (Peak{Name: "Tuesday", Commits: 7}); got.MostActiveDay != want {
		t.Fatalf("MostActiveDay = %+v, want %+v", got.MostActiveDay, want)
	}
}

func TestWeightedLanguages(t *testing.T) {
	commits := map[int64]int{1: 100, 2: 4, 3: 1}
	languages := map[int64]map[string]float64{
		1: {"Go": 90, "Shell": 10},
		2: {"Vue": 60, "TypeScript": 40},
		3: {"Python": 100},
	}
	// Go 9, Shell 1, Vue 1.2, TypeScript 0.8, Python 1.
	want := []string{"Go", "Vue", "Python"}
	if got := WeightedLanguages(commits, languages); !reflect.DeepEqual(got, want) {
		t.Fatalf("WeightedLanguages() = %v, want %v", got, want)
	}
}

func TestLanguageFallbackBelowThreeCommits(t *testing.T) {
	commits := map[int64]int{1: 2}
	languages := map[int64]map[string]float64{1: {"Go": 100}}
	if got := WeightedLanguages(commits, languages); len(got) != 0 || got == nil {
		t.Fatalf("WeightedLanguages() = %#v, want empty non-nil slice", got)
	}
	personal := []map[string]float64{
		{"Ruby": 80, "JavaScript": 20},
		{"Ruby": 55, "Go": 45},
		{"Go": 70, "Shell": 30},
		{"Go": 99},
		{},
	}
	want := []string{"Go", "Ruby"}
	if got := FallbackLanguages(personal); !reflect.DeepEqual(got, want) {
		t.Fatalf("FallbackLanguages() = %v, want %v", got, want)
	}
}

func TestStarsEarned(t *testing.T) {
	projects := []gitlab.Project{{StarCount: 40}, {StarCount: 2}, {}}
	if got := Compute(Input{Year: 2026, Today: endOf2026, PersonalProjects: projects}).StarsEarned; got != 42 {
		t.Fatalf("StarsEarned = %d, want 42", got)
	}
}
