package server

import (
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"gitlab.com/ndkprd/gitlab-wrapped-api/internal/stats"
)

func TestCacheSharesInFlightFetch(t *testing.T) {
	c := newCache(time.Minute)
	var fetches atomic.Int32
	release := make(chan struct{})
	fetch := func() (stats.Stats, error) {
		fetches.Add(1)
		<-release
		return stats.Stats{Year: 2026}, nil
	}

	var wg sync.WaitGroup
	for range 5 {
		wg.Go(func() {
			if got, _, err := c.get("jdoe", fetch); err != nil || got.Year != 2026 {
				t.Errorf("get() = %+v, %v", got, err)
			}
		})
	}
	time.Sleep(20 * time.Millisecond) // let every goroutine reach the in-flight wait
	close(release)
	wg.Wait()

	if got := fetches.Load(); got != 1 {
		t.Fatalf("fetches = %d, want 1", got)
	}
	if _, hit, _ := c.get("jdoe", fetch); !hit {
		t.Fatal("second get missed the cache")
	}
}

func TestCacheDoesNotStoreErrors(t *testing.T) {
	c := newCache(time.Minute)
	failing := func() (stats.Stats, error) { return stats.Stats{}, errors.New("boom") }
	if _, _, err := c.get("jdoe", failing); err == nil {
		t.Fatal("want error")
	}
	if _, hit, err := c.get("jdoe", func() (stats.Stats, error) { return stats.Stats{}, nil }); hit || err != nil {
		t.Fatalf("hit = %v, err = %v, want a fresh fetch", hit, err)
	}
}
