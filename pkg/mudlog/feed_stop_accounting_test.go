package mudlog

import (
	"sync"
	"testing"
	"time"
)

func TestStopAccountsForEveryConcurrentTap(t *testing.T) {
	for attempt := range 120 {
		feed := NewFeed(8, 32)
		feed.Start()
		_, _, cancel := feed.Subscribe(0)
		var workers sync.WaitGroup
		start := make(chan struct{})
		const tapsPerWorker = 1500
		for range 8 {
			workers.Go(func() {
				<-start
				for range tapsPerWorker {
					feed.Tap("", "race", 1, 31, false)
				}
			})
		}
		close(start)
		time.Sleep(100 * time.Microsecond)
		feed.Stop()
		workers.Wait()
		waitFor(t, "dispatcher exit", func() bool {
			feed.mu.Lock()
			defer feed.mu.Unlock()
			return feed.subs == nil
		})
		stats := feed.Stats()
		cancel()
		if stats.Queued != 0 || stats.Served+stats.Dropped != 8*tapsPerWorker {
			t.Fatalf("attempt %d: stats=%+v for %d taps", attempt, stats, 8*tapsPerWorker)
		}
	}
}
