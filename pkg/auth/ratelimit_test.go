package auth

import (
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

// ---------------------------------------------------------------------------
// H-12: GetIPFromRequest
// ---------------------------------------------------------------------------

func resetTrustedProxies() {
	trustedProxiesOnce = sync.Once{}
	trustedProxies = nil
}

func TestGetIPFromRequest_RemoteAddr(t *testing.T) {
	resetTrustedProxies()

	// No trusted proxies configured — should always use RemoteAddr
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.RemoteAddr = "203.0.113.50:12345"
	req.Header.Set("X-Forwarded-For", "10.0.0.1")

	ip := GetIPFromRequest(req)
	if ip != "203.0.113.50" {
		t.Errorf("expected RemoteAddr IP, got %q", ip)
	}
}

func TestGetIPFromRequest_TrustedProxy(t *testing.T) {
	resetTrustedProxies()

	// Configure the server's own network (e.g. Docker bridge) as trusted
	_ = SetTrustedProxies([]string{"10.0.0.0/8", "172.16.0.0/12"})

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.RemoteAddr = "10.0.0.5:43210"
	req.Header.Set("X-Forwarded-For", "203.0.113.50")

	ip := GetIPFromRequest(req)
	if ip != "203.0.113.50" {
		t.Errorf("expected X-Forwarded-For IP from trusted proxy, got %q", ip)
	}
}

func TestGetIPFromRequest_TrustedProxy_MultipleForwards(t *testing.T) {
	resetTrustedProxies()
	_ = SetTrustedProxies([]string{"10.0.0.0/8"})

	// The header is followed from the right through trusted proxies only.
	// 172.16.0.1 is not trusted, so it is the client as far as anyone can
	// vouch; the entries to its left are whatever that client wrote.
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.RemoteAddr = "10.0.0.5:43210"
	req.Header.Set("X-Forwarded-For", "203.0.113.50, 10.0.0.3, 172.16.0.1")

	ip := GetIPFromRequest(req)
	if ip != "172.16.0.1" {
		t.Errorf("expected the rightmost untrusted X-Forwarded-For IP, got %q", ip)
	}

	// A chain of trusted proxies is followed through to the client.
	req.Header.Set("X-Forwarded-For", "203.0.113.50, 10.0.0.3")
	if ip := GetIPFromRequest(req); ip != "203.0.113.50" {
		t.Errorf("expected the client behind two trusted proxies, got %q", ip)
	}
}

// TestGetIPFromRequest_ClientCannotForgeItsAddress: a client sends its own
// X-Forwarded-For through a proxy that appends to it. The forged entry is on
// the left and must not be believed.
func TestGetIPFromRequest_ClientCannotForgeItsAddress(t *testing.T) {
	resetTrustedProxies()
	_ = SetTrustedProxies(DefaultTrustedProxies)

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.RemoteAddr = "127.0.0.1:50000"
	req.Header.Set("X-Forwarded-For", "8.8.8.8, 198.51.100.7")
	if ip := GetIPFromRequest(req); ip != "198.51.100.7" {
		t.Errorf("forged leftmost entry was believed: got %q", ip)
	}

	// Split across several header lines, and with a malformed hop.
	req.Header.Del("X-Forwarded-For")
	req.Header.Add("X-Forwarded-For", "8.8.8.8")
	req.Header.Add("X-Forwarded-For", "198.51.100.7")
	if ip := GetIPFromRequest(req); ip != "198.51.100.7" {
		t.Errorf("multi-line header: got %q", ip)
	}
	req.Header.Set("X-Forwarded-For", "not-an-ip")
	if ip := GetIPFromRequest(req); ip != "127.0.0.1" {
		t.Errorf("malformed header: got %q, want the proxy's own address", ip)
	}
}

// TestGetIPFromRequest_LoopbackProxyDefault: with the defaults, a reverse
// proxy on the same machine (the production topology) passes the real client
// through, over IPv4 or IPv6 loopback.
func TestGetIPFromRequest_LoopbackProxyDefault(t *testing.T) {
	resetTrustedProxies()
	_ = SetTrustedProxies(DefaultTrustedProxies)

	for _, remote := range []string{"127.0.0.1:41000", "[::1]:41000"} {
		req := httptest.NewRequest(http.MethodGet, "/ws", nil)
		req.RemoteAddr = remote
		req.Header.Set("X-Forwarded-For", "203.0.113.9")
		if ip := GetIPFromRequest(req); ip != "203.0.113.9" {
			t.Errorf("behind a loopback proxy at %s: got %q", remote, ip)
		}
	}
	// A direct public connection's header is still ignored.
	req := httptest.NewRequest(http.MethodGet, "/ws", nil)
	req.RemoteAddr = "198.51.100.75:9999"
	req.Header.Set("X-Forwarded-For", "203.0.113.9")
	if ip := GetIPFromRequest(req); ip != "198.51.100.75" {
		t.Errorf("direct connection trusted its own header: got %q", ip)
	}
}

func TestGetIPFromRequest_UntrustedProxy_IgnoresHeader(t *testing.T) {
	resetTrustedProxies()
	_ = SetTrustedProxies([]string{"10.0.0.0/8"})

	// Connection from an untrusted IP — should ignore X-Forwarded-For
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.RemoteAddr = "198.51.100.75:9999"
	req.Header.Set("X-Forwarded-For", "10.0.0.1")

	ip := GetIPFromRequest(req)
	if ip != "198.51.100.75" {
		t.Errorf("expected RemoteAddr from untrusted proxy, got %q", ip)
	}
}

func TestGetIPFromRequest_NoHeader(t *testing.T) {
	resetTrustedProxies()

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.RemoteAddr = "203.0.113.50:12345"

	ip := GetIPFromRequest(req)
	if ip != "203.0.113.50" {
		t.Errorf("expected RemoteAddr when no X-Forwarded-For, got %q", ip)
	}
}

func TestIsTrustedProxy(t *testing.T) {
	resetTrustedProxies()
	_ = SetTrustedProxies([]string{"10.0.0.0/8", "192.168.1.0/24"})

	tests := []struct {
		ip   string
		want bool
	}{
		{"10.0.0.1", true},
		{"10.255.255.255", true},
		{"192.168.1.100", true},
		{"192.168.1.0", true},
		{"192.168.2.1", false},
		{"203.0.113.50", false},
		{"8.8.8.8", false},
	}

	for _, tt := range tests {
		t.Run(tt.ip, func(t *testing.T) {
			ip := net.ParseIP(tt.ip)
			got := isTrustedProxy(ip)
			if got != tt.want {
				t.Errorf("isTrustedProxy(%s) = %v, want %v", tt.ip, got, tt.want)
			}
		})
	}
}

// ---------------------------------------------------------------------------
// H-15: LoginAttemptTracker
// ---------------------------------------------------------------------------

func TestLoginAttemptTracker_NotLockedInitially(t *testing.T) {
	tracker := NewLoginAttemptTracker(LoginAttemptConfig{
		Threshold: 3,
		Lockout:   1 * time.Minute,
	})
	defer tracker.Stop()

	locked, remaining := tracker.IsLocked("1.2.3.4")
	if locked {
		t.Error("new IP should not be locked")
	}
	if remaining != 0 {
		t.Errorf("expected 0 remaining, got %v", remaining)
	}
}

func TestLoginAttemptTracker_LockoutAfterThreshold(t *testing.T) {
	tracker := NewLoginAttemptTracker(LoginAttemptConfig{
		Threshold: 3,
		Lockout:   10 * time.Minute,
	})
	defer tracker.Stop()

	ip := "10.0.0.1"
	for range 3 {
		tracker.RecordFailure(ip)
	}

	locked, remaining := tracker.IsLocked(ip)
	if !locked {
		t.Error("should be locked after 3 failures")
	}
	if remaining <= 0 {
		t.Error("remaining should be positive")
	}
	if remaining > 10*time.Minute {
		t.Errorf("remaining %v exceeds lockout duration", remaining)
	}
}

func TestLoginAttemptTracker_NotLockedBelowThreshold(t *testing.T) {
	tracker := NewLoginAttemptTracker(LoginAttemptConfig{
		Threshold: 5,
		Lockout:   10 * time.Minute,
	})
	defer tracker.Stop()

	ip := "10.0.0.2"
	for range 4 {
		tracker.RecordFailure(ip)
	}

	locked, _ := tracker.IsLocked(ip)
	if locked {
		t.Error("should not be locked below threshold")
	}
}

func TestLoginAttemptTracker_RecordSuccessResets(t *testing.T) {
	tracker := NewLoginAttemptTracker(LoginAttemptConfig{
		Threshold: 3,
		Lockout:   10 * time.Minute,
	})
	defer tracker.Stop()

	ip := "10.0.0.3"
	tracker.RecordFailure(ip)
	tracker.RecordFailure(ip)
	tracker.RecordSuccess(ip)

	locked, _ := tracker.IsLocked(ip)
	if locked {
		t.Error("should not be locked after success resets counter")
	}
}

func TestLoginAttemptTracker_LockoutExpires(t *testing.T) {
	tracker := NewLoginAttemptTracker(LoginAttemptConfig{
		Threshold: 2,
		Lockout:   50 * time.Millisecond,
	})
	defer tracker.Stop()

	ip := "10.0.0.4"
	tracker.RecordFailure(ip)
	tracker.RecordFailure(ip)

	locked, _ := tracker.IsLocked(ip)
	if !locked {
		t.Error("should be locked immediately")
	}

	// Wait for lockout to expire
	time.Sleep(100 * time.Millisecond)

	locked, remaining := tracker.IsLocked(ip)
	if locked {
		t.Errorf("should be unlocked after expiry, remaining=%v", remaining)
	}
}

func TestLoginAttemptTracker_IndependentIPs(t *testing.T) {
	tracker := NewLoginAttemptTracker(LoginAttemptConfig{
		Threshold: 2,
		Lockout:   10 * time.Minute,
	})
	defer tracker.Stop()

	tracker.RecordFailure("10.0.0.1")
	tracker.RecordFailure("10.0.0.1")

	locked, _ := tracker.IsLocked("10.0.0.1")
	if !locked {
		t.Error("10.0.0.1 should be locked")
	}

	locked, _ = tracker.IsLocked("10.0.0.2")
	if locked {
		t.Error("10.0.0.2 should not be locked")
	}
}

func TestLoginAttemptTracker_DefaultConfig(t *testing.T) {
	// Ensure defaults are applied when config is zero-value
	tracker := NewLoginAttemptTracker(LoginAttemptConfig{})
	defer tracker.Stop()

	if tracker.threshold != 10 {
		t.Errorf("default threshold should be 10, got %d", tracker.threshold)
	}
	if tracker.lockout != 15*time.Minute {
		t.Errorf("default lockout should be 15m, got %v", tracker.lockout)
	}
}

// ---------------------------------------------------------------------------
// IPRateLimiter (existing coverage)
// ---------------------------------------------------------------------------

func TestIPRateLimiter_BasicRateLimit(t *testing.T) {
	rl := NewIPRateLimiter()
	t.Cleanup(func() { rl.Stop() })

	limiter := rl.GetLimiter("192.168.1.1")

	allowed := 0
	for range 15 {
		if limiter.Allow() {
			allowed++
		}
	}

	if allowed < 10 {
		t.Errorf("expected at least burst=10 allowed, got %d", allowed)
	}
	if allowed > 10 {
		// Some may leak through due to token refill, but shouldn't be >> burst
		t.Logf("allowed %d (burst=10, tokens refill over time)", allowed)
	}
}

func TestIPRateLimiter_DifferentIPs(t *testing.T) {
	rl := NewIPRateLimiter()
	t.Cleanup(func() { rl.Stop() })

	l1 := rl.GetLimiter("10.0.0.1")
	l2 := rl.GetLimiter("10.0.0.2")

	if l1 == nil || l2 == nil {
		t.Error("limiters should not be nil")
	}

	// Drain one limiter; the other should be unaffected
	for range 15 {
		l1.Allow()
	}

	allowed := 0
	for range 10 {
		if l2.Allow() {
			allowed++
		}
	}

	if allowed < 10 {
		t.Errorf("separate IP limiter should have full burst, got %d", allowed)
	}
}

func TestIPRateLimiter_CleanupDeletesAllStale(t *testing.T) {
	rl := NewIPRateLimiter()
	t.Cleanup(func() { rl.Stop() })

	const totalIPs = 10050
	for i := range totalIPs {
		rl.AddIP(fmt.Sprintf("192.168.0.%d", i))
	}

	// All limiters are stale (full burst, never used). Each cleanup pass deletes
	// at most maxDeletions entries, so keep running until the map is empty.
	for range 25 {
		rl.cleanupOnce()
		empty := true
		rl.ips.Range(func(key, value any) bool {
			empty = false
			return false
		})
		if empty {
			return
		}
	}

	t.Fatalf("expected all %d stale limiters to be deleted within cleanup passes", totalIPs)
}

func TestIPRateLimiter_CleanupPreservesActive(t *testing.T) {
	rl := NewIPRateLimiter()
	t.Cleanup(func() { rl.Stop() })

	activeIP := "10.0.0.1"
	staleIP := "10.0.0.2"

	active := rl.GetLimiter(activeIP)
	for range 15 {
		active.Allow()
	}

	rl.AddIP(staleIP)

	rl.cleanupOnce()

	if _, ok := rl.ips.Load(activeIP); !ok {
		t.Error("expected active limiter to be preserved")
	}
	if _, ok := rl.ips.Load(staleIP); ok {
		t.Error("expected stale limiter to be deleted")
	}
}

func TestSetTrustedProxies_SkipsInvalidCIDR(t *testing.T) {
	resetTrustedProxies()

	// Mix of valid and invalid CIDRs; valid ones are applied even when some
	// are invalid, and the invalid ones are reported via the returned error.
	err := SetTrustedProxies([]string{"not-a-cidr", "10.0.0.0/8", "bad"})
	if err == nil {
		t.Fatal("expected a non-nil error reporting the invalid CIDRs")
	}
	if !strings.Contains(err.Error(), "not-a-cidr") || !strings.Contains(err.Error(), "bad") {
		t.Errorf("error %q should name both invalid CIDRs", err)
	}

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.RemoteAddr = "10.0.0.5:43210"
	req.Header.Set("X-Forwarded-For", "203.0.113.50")

	ip := GetIPFromRequest(req)
	if ip != "203.0.113.50" {
		t.Errorf("expected valid CIDR to be trusted, got %q", ip)
	}
}

func TestSetTrustedProxies_AllValidNoError(t *testing.T) {
	resetTrustedProxies()

	// All-valid input must return nil and apply the CIDRs.
	err := SetTrustedProxies([]string{"10.0.0.0/8", "172.16.0.0/12"})
	if err != nil {
		t.Fatalf("expected nil error for all-valid CIDRs, got %v", err)
	}

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.RemoteAddr = "172.16.5.5:43210"
	req.Header.Set("X-Forwarded-For", "203.0.113.99")
	if ip := GetIPFromRequest(req); ip != "203.0.113.99" {
		t.Errorf("expected valid CIDR to be trusted, got %q", ip)
	}
}

func TestSetTrustedProxies_OnlyOnce(t *testing.T) {
	resetTrustedProxies()

	// First call applies; second call is a no-op and returns nil (init model).
	if err := SetTrustedProxies([]string{"10.0.0.0/8"}); err != nil {
		t.Fatalf("first call: %v", err)
	}
	// A second call with invalid CIDRs must NOT error (it never runs).
	if err := SetTrustedProxies([]string{"not-a-cidr"}); err != nil {
		t.Errorf("second SetTrustedProxies call should be a no-op, got error: %v", err)
	}
}

// Benchmark for GetIPFromRequest with trusted proxy
func BenchmarkGetIPFromRequest_TrustedProxy(b *testing.B) {
	resetTrustedProxies()
	_ = SetTrustedProxies([]string{"10.0.0.0/8"})

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.RemoteAddr = "10.0.0.5:43210"
	req.Header.Set("X-Forwarded-For", "203.0.113.50")

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		GetIPFromRequest(req)
	}
}

// Benchmark for GetIPFromRequest without trusted proxy (default path)
func BenchmarkGetIPFromRequest_NoTrustedProxy(b *testing.B) {
	resetTrustedProxies()

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.RemoteAddr = "203.0.113.50:12345"
	req.Header.Set("X-Forwarded-For", "10.0.0.1")

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		GetIPFromRequest(req)
	}
}

func TestLoginAttemptTracker_StopTwice(t *testing.T) {
	tracker := NewLoginAttemptTracker(LoginAttemptConfig{})

	// Calling Stop() multiple times should not panic
	tracker.Stop()
	tracker.Stop()
}

// L2-024: the failure record and threshold check are one atomic step, so
// concurrent guesses cannot all pass below the threshold.
func TestFailAndCheckBoundsConcurrentOvershoot(t *testing.T) {
	tracker := NewLoginAttemptTracker(LoginAttemptConfig{Threshold: 10, Lockout: time.Minute})
	const workers = 50
	allowed := make(chan bool, workers)
	for range workers {
		go func() { allowed <- tracker.FailAndCheck("10.0.0.9") }()
	}
	granted := 0
	for range workers {
		if <-allowed {
			granted++
		}
	}
	if granted != 10 {
		t.Fatalf("answered failures = %d, want exactly the threshold 10", granted)
	}
}

func TestFailAndCheckExpiredLockoutStartsFreshThreshold(t *testing.T) {
	tracker := NewLoginAttemptTracker(LoginAttemptConfig{Threshold: 2, Lockout: time.Minute})
	t.Cleanup(tracker.Stop)
	const ip = "10.0.0.10"
	first := tracker.FailAndCheck(ip)
	second := tracker.FailAndCheck(ip)
	third := tracker.FailAndCheck(ip)
	if !first || !second || third {
		t.Fatal("initial failures did not lock the IP at the threshold")
	}

	tracker.mu.Lock()
	tracker.attempts[ip].lastFailAt = time.Now().Add(-2 * time.Minute)
	tracker.mu.Unlock()
	if !tracker.FailAndCheck(ip) {
		t.Fatal("first failure after expiry was not answered")
	}
	if !tracker.FailAndCheck(ip) {
		t.Fatal("second failure after expiry should start a fresh threshold")
	}
	if tracker.FailAndCheck(ip) {
		t.Fatal("third failure after expiry should lock the IP again")
	}
}

func TestFailAndCheckEvictsAtCap(t *testing.T) {
	tracker := NewLoginAttemptTracker(LoginAttemptConfig{Threshold: 2, Lockout: time.Minute})
	t.Cleanup(tracker.Stop)

	tracker.mu.Lock()
	for i := range maxTrackedLoginIPs {
		ip := fmt.Sprintf("192.0.2.%d", i)
		tracker.attempts[ip] = &loginAttempts{failures: 1, lastFailAt: time.Unix(int64(i), 0)}
	}
	tracker.mu.Unlock()

	if !tracker.FailAndCheck("198.51.100.1") {
		t.Fatal("first failure from a new IP was not answered")
	}

	tracker.mu.Lock()
	defer tracker.mu.Unlock()
	if got := len(tracker.attempts); got != maxTrackedLoginIPs {
		t.Fatalf("tracked IP count = %d, want cap %d", got, maxTrackedLoginIPs)
	}
	if got := tracker.attempts["198.51.100.1"]; got == nil || got.failures != 1 {
		t.Fatalf("new IP record = %#v, want one failure", got)
	}
}

// L2-004: the opt-in account budget spans source IPs; disabled by default.
func TestAccountBudgetTracker(t *testing.T) {
	disabled := NewAccountBudgetTracker(0, 0)
	for range 100 {
		if !disabled.Fail("Victim") {
			t.Fatal("disabled tracker refused a failure")
		}
	}
	enabled := NewAccountBudgetTracker(3, time.Hour)
	for i := range 2 {
		if !enabled.Fail(fmt.Sprintf("attacker-%d.example", i)) {
			t.Fatal("separate-name failures must not share the budget")
		}
		if !enabled.Fail("Victim") {
			t.Fatal("failure below the budget threshold was refused")
		}
	}
	if enabled.Fail("Victim") {
		t.Fatal("account budget did not span source IPs: a third failure against the same name was answered")
	}
	enabled.RecordSuccess("Victim")
	if !enabled.Fail("Victim") {
		t.Fatal("budget did not reset on successful login")
	}
}

func TestAccountBudgetTrackerPrunesExpiredEntries(t *testing.T) {
	const window = time.Hour
	tracker := NewAccountBudgetTracker(3, window)
	now := time.Now()
	tracker.accounts["expired"] = &accountBudget{failures: 1, firstSeen: now.Add(-2 * window)}
	tracker.accounts["active"] = &accountBudget{failures: 1, firstSeen: now}

	if !tracker.Fail("new") {
		t.Fatal("first failure for a new account was not answered")
	}
	if _, ok := tracker.accounts["expired"]; ok {
		t.Fatal("expired account record was retained")
	}
	if _, ok := tracker.accounts["active"]; !ok {
		t.Fatal("active account record was removed")
	}
	if got := len(tracker.accounts); got != 2 {
		t.Fatalf("tracked account count = %d, want 2", got)
	}
}

func TestAccountBudgetTrackerEvictsAtCap(t *testing.T) {
	tracker := NewAccountBudgetTracker(3, time.Hour)
	now := time.Now()
	for i := range maxTrackedAccountNames {
		name := fmt.Sprintf("account-%d", i)
		tracker.accounts[name] = &accountBudget{
			failures:  1,
			firstSeen: now.Add(-time.Duration(maxTrackedAccountNames-i) * time.Nanosecond),
		}
	}

	if !tracker.Fail("new-account") {
		t.Fatal("first failure for a new account was not answered")
	}
	if got := len(tracker.accounts); got != maxTrackedAccountNames {
		t.Fatalf("tracked account count = %d, want cap %d", got, maxTrackedAccountNames)
	}
	if _, ok := tracker.accounts["account-0"]; ok {
		t.Fatal("oldest active account record was retained")
	}
	if _, ok := tracker.accounts["new-account"]; !ok {
		t.Fatal("new account record was not added")
	}
}

func TestAccountBudgetTrackerConfigurationIsSynchronized(t *testing.T) {
	tracker := NewAccountBudgetTracker(1, time.Hour)
	const iterations = 5_000
	start := make(chan struct{})
	var workers sync.WaitGroup
	workers.Add(4)

	go func() {
		defer workers.Done()
		<-start
		for i := range iterations {
			threshold := i % 2
			tracker.Configure(threshold, time.Hour)
		}
	}()
	for worker := range 3 {
		go func(worker int) {
			defer workers.Done()
			<-start
			for i := range iterations {
				account := fmt.Sprintf("account-%d", i%7)
				switch worker {
				case 0:
					tracker.Fail(account)
				case 1:
					tracker.RecordSuccess(account)
				case 2:
					tracker.Rename(account, "renamed-"+account)
				}
			}
		}(worker)
	}

	close(start)
	workers.Wait()
}
