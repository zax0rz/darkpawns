package auth

import (
	"fmt"
	"sync"
	"testing"

	"golang.org/x/time/rate"
)

func countTrackedIPs(l *IPRateLimiter) int {
	n := 0
	l.ips.Range(func(_, _ any) bool { n++; return true })
	return n
}

func TestAddIPKeepsTrackedAddressesWithinCap(t *testing.T) {
	l := &IPRateLimiter{stopCh: make(chan struct{})}
	for i := range maxTrackedIPs {
		l.ips.Store(fmt.Sprintf("seed-%d", i), rate.NewLimiter(rate.Limit(5), 10))
	}
	l.AddIP("one-more")
	if got := countTrackedIPs(l); got > maxTrackedIPs {
		t.Fatalf("tracked addresses = %d after adding to a full map, want at most %d", got, maxTrackedIPs)
	}
	if _, ok := l.ips.Load("one-more"); !ok {
		t.Fatal("the new address was not tracked")
	}
}

func TestConcurrentAddIPKeepsTrackedAddressesWithinCap(t *testing.T) {
	l := &IPRateLimiter{stopCh: make(chan struct{})}
	for i := range maxTrackedIPs - 8 {
		l.ips.Store(fmt.Sprintf("seed-%d", i), rate.NewLimiter(rate.Limit(5), 10))
	}
	var wg sync.WaitGroup
	for g := range 64 {
		wg.Go(func() { l.AddIP(fmt.Sprintf("new-%d", g)) })
	}
	wg.Wait()
	if got := countTrackedIPs(l); got > maxTrackedIPs {
		t.Fatalf("tracked addresses = %d after concurrent adds, want at most %d", got, maxTrackedIPs)
	}
}

func TestAddIPReturnsExistingLimiter(t *testing.T) {
	l := &IPRateLimiter{stopCh: make(chan struct{})}
	first := l.AddIP("same")
	if again := l.AddIP("same"); again != first {
		t.Fatal("AddIP replaced an existing address's limiter")
	}
}
