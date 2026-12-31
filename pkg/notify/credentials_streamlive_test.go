package notify

import (
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// Two synthetic webhooks, shaped as the server's validation requires. Every
// credentials test in this file moves between them; neither exists.
var (
	firstWebhook  = Credentials{URL: "https://discord.com/api/webhooks/123/first-synthetic"}
	secondWebhook = Credentials{URL: "https://discord.com/api/webhooks/456/second-synthetic"}
)

// consentedService is a service whose Discord destination is enabled with
// credentials saved through the vault, and whose operator consented to
// stream announcements. Two unrelated choices are stored with it, off their
// defaults, so that a change which moved them would be seen.
func consentedService(t *testing.T) *Service {
	t.Helper()
	emptyEnv(t)
	s, err := New(filepath.Join(t.TempDir(), "notifications.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SaveCredentials(Discord, 1, &firstWebhook); err != nil {
		t.Fatal(err)
	}
	c := s.View().Config
	c.Discord = Destination{Enabled: true, Events: []string{Login, Level}}
	c.Pushover = Destination{Enabled: false, Events: []string{Created}}
	c.GossipNotice = false
	c.AnnounceStreamLive = true
	if err := s.Save(c); err != nil {
		t.Fatal(err)
	}
	if !s.StreamLiveEnabled() {
		t.Fatal("the fixture did not consent to stream announcements")
	}
	return s
}

// storedConfig is what the settings file on disk says, read as the server
// reads it at startup.
func storedConfig(t *testing.T, path string) Config {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var stored diskConfig
	if err := json.Unmarshal(raw, &stored); err != nil {
		t.Fatalf("settings file does not parse: %v", err)
	}
	return stored.Config
}

func jsonOf(t *testing.T, v any) string {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

// Consent to stream announcements belongs to the Discord destination as it
// is set up. Either way of changing its credentials withdraws it, and the
// withdrawal is written in the same save as the credentials: neither a
// restart nor a body written before the change gives it back. A removal
// alone moves the destination's switch. Only a save that sets the consent
// again, at the revision the change left behind, turns it back on, and the
// saves after that keep it.
func TestStreamLiveConsentFollowsDiscordCredentials(t *testing.T) {
	for name, change := range map[string]struct {
		apply   func(t *testing.T, s *Service)
		enabled bool
		inUse   Credentials
	}{
		"replacement": {func(t *testing.T, s *Service) {
			c := secondWebhook
			if err := s.SaveCredentials(Discord, s.View().Config.Revision, &c); err != nil {
				t.Fatal(err)
			}
		}, true, secondWebhook},
		"removal": {func(t *testing.T, s *Service) {
			if err := s.SaveCredentials(Discord, s.View().Config.Revision, nil); err != nil {
				t.Fatal(err)
			}
		}, false, Credentials{}},
	} {
		t.Run(name, func(t *testing.T) {
			s := consentedService(t)
			before := s.View().Config
			// Control for what this test reads off disk: the file said yes first.
			if stored := storedConfig(t, s.path); !stored.AnnounceStreamLive {
				t.Fatalf("the settings file did not record the consent before the %s: %+v", name, stored)
			}

			change.apply(t, s)

			// The routing afterwards: the consent and the revision, the
			// destination's switch for a removal, and nothing else.
			after := s.View()
			want := before
			want.Revision++
			want.AnnounceStreamLive = false
			want.Discord.Enabled = change.enabled
			if got := jsonOf(t, after.Config); got != jsonOf(t, want) {
				t.Fatalf("after the %s the routing is\n %s\nwant\n %s", name, got, jsonOf(t, want))
			}
			if s.StreamLiveEnabled() {
				t.Fatalf("StreamLiveEnabled after the %s", name)
			}
			if after.Status[Discord].Ready != change.enabled || (change.enabled && after.Status[Discord].Source != "admin") {
				t.Fatalf("after the %s the destination reports %+v", name, after.Status[Discord])
			}
			// On disk, and what a restart loads from it.
			if stored := storedConfig(t, s.path); stored.AnnounceStreamLive || jsonOf(t, stored) != jsonOf(t, want) {
				t.Fatalf("after the %s the settings file is\n %s\nwant\n %s", name, jsonOf(t, stored), jsonOf(t, want))
			}
			restarted, err := New(s.path)
			if err != nil {
				t.Fatal(err)
			}
			if got := jsonOf(t, restarted.View().Config); got != jsonOf(t, want) || restarted.StreamLiveEnabled() {
				t.Fatalf("a restart loaded\n %s\nand reports StreamLiveEnabled %v", got, restarted.StreamLiveEnabled())
			}
			if inUse := restarted.vault.snapshot.Load().values[Discord]; inUse != change.inUse {
				t.Fatalf("after a restart the destination in use is %+v, want %+v", inUse, change.inUse)
			}

			// A body written before the change, still carrying the consent
			// on its old revision, is refused and changes nothing.
			if err := s.Save(before); !errors.Is(err, ErrConflict) {
				t.Fatalf("a stale body carrying the consent: %v, want ErrConflict", err)
			}
			if got := jsonOf(t, s.View().Config); got != jsonOf(t, want) {
				t.Fatalf("a refused stale body changed the routing to\n %s", got)
			}
			// Nothing can be queued while the consent stands withdrawn.
			if s.PublishStreamLive("Walker", streamLiveWatchLink) || len(s.workers[Discord].jobs) != 0 {
				t.Fatalf("an announcement was queued after the %s and before a fresh opt-in", name)
			}

			if !change.enabled {
				// After a removal the consent still takes the destination
				// first, and new credentials restore neither it nor the switch.
				fresh := s.View().Config
				fresh.AnnounceStreamLive = true
				if err := s.Save(fresh); !errors.Is(err, ErrStreamLiveUnavailable) {
					t.Fatalf("consent on a destination whose credentials were removed: %v, want ErrStreamLiveUnavailable", err)
				}
				c := secondWebhook
				if err := s.SaveCredentials(Discord, s.View().Config.Revision, &c); err != nil {
					t.Fatal(err)
				}
				if s.View().Config.Discord.Enabled || s.View().Config.AnnounceStreamLive {
					t.Fatalf("new credentials restored the switch or the consent: %+v", s.View().Config)
				}
				enabled := s.View().Config
				enabled.Discord.Enabled = true
				if err := s.Save(enabled); err != nil {
					t.Fatal(err)
				}
				if s.View().Config.AnnounceStreamLive || s.StreamLiveEnabled() {
					t.Fatalf("enabling the destination restored the consent: %+v", s.View().Config)
				}
			}

			// The fresh opt-in is a save that says so, at the revision the
			// change left behind.
			fresh := s.View().Config
			fresh.AnnounceStreamLive = true
			if err := s.Save(fresh); err != nil {
				t.Fatalf("a fresh opt-in at the current revision: %v", err)
			}
			if !s.StreamLiveEnabled() || !storedConfig(t, s.path).AnnounceStreamLive {
				t.Fatal("the fresh opt-in was not saved")
			}
			if !s.PublishStreamLive("Walker", streamLiveWatchLink) {
				t.Fatal("the fresh opt-in did not let an announcement through")
			}
			if j := <-s.workers[Discord].jobs; j.revision != s.View().Config.Revision {
				t.Fatalf("the announcement was queued under revision %d, want the current %d", j.revision, s.View().Config.Revision)
			}
			// The saves after that keep it, as any save does which leaves the
			// switch alone: another channel, another flag, this destination's
			// own events, and no change at all.
			for _, edit := range []struct {
				name  string
				apply func(c *Config)
			}{
				{"another channel's events", func(c *Config) { c.Pushover.Events = []string{Death, Created} }},
				{"another flag", func(c *Config) { c.GossipNotice = true }},
				{"this destination's events", func(c *Config) { c.Discord.Events = []string{Login} }},
				{"no change", func(*Config) {}},
			} {
				next := s.View().Config
				edit.apply(&next)
				if err := s.Save(next); err != nil {
					t.Fatalf("%s: %v", edit.name, err)
				}
				if !s.View().Config.AnnounceStreamLive || !s.StreamLiveEnabled() {
					t.Fatalf("an ordinary save (%s) withdrew consent to stream announcements: %+v", edit.name, s.View().Config)
				}
			}
		})
	}
}

// Only the Discord credentials carry the consent. The same two operations
// on every other destination leave the routing exactly as it was, revision
// aside.
func TestStreamLiveConsentIgnoresOtherCredentials(t *testing.T) {
	s := consentedService(t)
	before := s.View().Config
	pushover := Credentials{Token: strings.Repeat("a", 30), User: strings.Repeat("b", 30)}
	gossip := Credentials{URL: "https://discord.com/api/webhooks/789/gossip-synthetic"}
	heartbeat := Credentials{URL: "https://hc-ping.com/12345678-1234-1234-1234-123456789abc"}
	for _, step := range []struct {
		name        string
		id          string
		credentials *Credentials
	}{
		{"pushover replaced", Pushover, &pushover},
		{"pushover removed", Pushover, nil},
		{"gossip replaced", Gossip, &gossip},
		{"gossip removed", Gossip, nil},
		{"heartbeat replaced", Heartbeat, &heartbeat},
		{"heartbeat removed", Heartbeat, nil},
	} {
		if err := s.SaveCredentials(step.id, s.View().Config.Revision, step.credentials); err != nil {
			t.Fatalf("%s: %v", step.name, err)
		}
		after := s.View().Config
		if !after.AnnounceStreamLive || !s.StreamLiveEnabled() {
			t.Fatalf("%s withdrew consent to stream announcements", step.name)
		}
		want := before
		want.Revision = after.Revision
		if got := jsonOf(t, after); got != jsonOf(t, want) {
			t.Fatalf("%s left the routing as\n %s\nwant\n %s", step.name, got, jsonOf(t, want))
		}
	}
}

// A replacement that does not take changes nothing. One the disk refuses
// leaves the consent with the credentials it was given to, in memory as in
// the file; one the server refuses before that, for its shape or its
// revision, is not a change at all.
func TestStreamLiveConsentUnchangedWhenCredentialSaveFails(t *testing.T) {
	s := consentedService(t)
	path := s.path
	before := s.View().Config

	invalid := Credentials{URL: "https://evil.example/api/webhooks/1/not-discord"}
	if err := s.SaveCredentials(Discord, before.Revision, &invalid); !errors.Is(err, ErrCredentials) {
		t.Fatalf("an invalid replacement: %v, want ErrCredentials", err)
	}
	c := secondWebhook
	if err := s.SaveCredentials(Discord, before.Revision+1, &c); !errors.Is(err, ErrConflict) {
		t.Fatalf("a replacement at a revision that is not current: %v, want ErrConflict", err)
	}
	s.path = filepath.Join(s.path, "impossible.json")
	if err := s.SaveCredentials(Discord, before.Revision, &c); err == nil {
		t.Fatal("a replacement that could not be written was accepted")
	}
	s.path = path

	after := s.View()
	if got := jsonOf(t, after.Config); got != jsonOf(t, before) {
		t.Fatalf("a refused replacement changed the routing to\n %s", got)
	}
	if !s.StreamLiveEnabled() {
		t.Fatal("a refused replacement withdrew consent")
	}
	if inUse := s.vault.snapshot.Load().values[Discord]; inUse != firstWebhook {
		t.Fatalf("a refused replacement changed the destination in use to %+v", inUse)
	}
	if stored := storedConfig(t, path); jsonOf(t, stored) != jsonOf(t, before) {
		t.Fatalf("a refused replacement changed the settings file to\n %s", jsonOf(t, stored))
	}
}

// A destination can be left enabled with the consent on and no usable
// credentials: the file kept both while the webhook came from the
// environment, and the environment then stopped providing it. The restart
// withdraws the consent and writes that (load_streamlive_test.go), so the
// destination is left enabled and unproven and nothing is announced.
// Saving new credentials does not arm it either: that changes the
// credentials, so it withdraws like any other, and the operator is asked
// once more.
func TestStreamLiveConsentAsksAgainWhenCredentialsAreRestored(t *testing.T) {
	emptyEnv(t)
	t.Setenv("DP_NOTIFY_DISCORD_WEBHOOK", firstWebhook.URL)
	path := filepath.Join(t.TempDir(), "notifications.json")
	s, err := New(path)
	if err != nil {
		t.Fatal(err)
	}
	c := s.View().Config
	c.Discord = Destination{Enabled: true}
	c.AnnounceStreamLive = true
	if err := s.Save(c); err != nil {
		t.Fatal(err)
	}
	given := s.View().Config

	// The environment stops providing the webhook, and the server restarts.
	t.Setenv("DP_NOTIFY_DISCORD_WEBHOOK", "")
	s, err = New(path)
	if err != nil {
		t.Fatal(err)
	}
	before := s.View()
	if before.Status[Discord].Ready || !before.Config.Discord.Enabled || before.Config.AnnounceStreamLive || before.Config.Revision != given.Revision+1 || s.StreamLiveEnabled() {
		t.Fatalf("not in the state this test assumes (enabled, consent withdrawn by the restart, no usable credentials): %+v %+v", before.Config, before.Status[Discord])
	}
	if storedConfig(t, path).AnnounceStreamLive {
		t.Fatal("the restart did not write the withdrawal to the settings file")
	}
	if err := s.Save(given); !errors.Is(err, ErrConflict) {
		t.Fatalf("a body written before the restart: %v, want ErrConflict", err)
	}
	if s.PublishStreamLive("Walker", streamLiveWatchLink) {
		t.Fatal("announced without usable credentials")
	}

	if err := s.SaveCredentials(Discord, before.Config.Revision, &secondWebhook); err != nil {
		t.Fatal(err)
	}
	after := s.View()
	want := before.Config
	want.Revision++
	want.AnnounceStreamLive = false
	if got := jsonOf(t, after.Config); got != jsonOf(t, want) || after.Status[Discord].Ready != true || s.StreamLiveEnabled() {
		t.Fatalf("restoring the credentials armed the consent again, or moved something else:\n %s\nwant\n %s\nStreamLiveEnabled %v", got, jsonOf(t, want), s.StreamLiveEnabled())
	}
	fresh := s.View().Config
	fresh.AnnounceStreamLive = true
	if err := s.Save(fresh); err != nil {
		t.Fatalf("a fresh opt-in at the current revision: %v", err)
	}
	if !s.StreamLiveEnabled() {
		t.Fatal("the fresh opt-in was not saved")
	}
}

// End to end through the delivery worker, with a fake transport: nothing is
// sent anywhere. From the moment the webhook is replaced, Discord receives
// nothing from a stream: not the announcement queued under the old webhook,
// not a stream that reaches its horizon while the consent stands withdrawn.
// The operator's next explicit opt-in is what lets one through, and it goes
// to the webhook saved now. Neither webhook reaches a log or the status.
func TestStreamLiveAnnouncementWaitsForFreshOptInAfterReplacement(t *testing.T) {
	var logs strings.Builder
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
	t.Cleanup(func() { slog.SetDefault(previous) })

	emptyEnv(t)
	s, err := New(filepath.Join(t.TempDir(), "notifications.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SaveCredentials(Discord, 1, &firstWebhook); err != nil {
		t.Fatal(err)
	}
	c := s.View().Config
	c.Discord = Destination{Enabled: true}
	c.AnnounceStreamLive = true
	if err := s.Save(c); err != nil {
		t.Fatal(err)
	}

	var mu sync.Mutex
	var deliveries []string
	original := providerClient.Transport
	t.Cleanup(func() { providerClient.Transport = original })
	providerClient.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		raw, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
		}
		mu.Lock()
		deliveries = append(deliveries, r.Method+" "+r.URL.String()+"\n"+string(raw))
		mu.Unlock()
		return &http.Response{StatusCode: http.StatusNoContent, Body: io.NopCloser(strings.NewReader("")), Header: http.Header{}}, nil
	})
	sent := func() []string {
		mu.Lock()
		defer mu.Unlock()
		return append([]string(nil), deliveries...)
	}
	// The worker is idle between jobs, so a quiet interval after the count
	// is reached says the queue in front of the marker was drained, not slept past.
	settled := func(count int) []string {
		deadline := time.Now().Add(2 * time.Second)
		for len(sent()) < count && time.Now().Before(deadline) {
			time.Sleep(2 * time.Millisecond)
		}
		time.Sleep(50 * time.Millisecond)
		return sent()
	}

	// An announcement is waiting under the first webhook when the webhook is
	// replaced. No worker has run yet.
	if !s.PublishStreamLive("Walker", streamLiveWatchLink) {
		t.Fatal("the consented service did not queue the announcement")
	}
	if err := s.SaveCredentials(Discord, s.View().Config.Revision, &secondWebhook); err != nil {
		t.Fatal(err)
	}

	s.Run(t.Context(), nil)
	// Streams that reach their horizon while the consent stands withdrawn.
	for _, who := range []string{"Avery", "Avery", "Casey"} {
		if s.PublishStreamLive(who, "https://hub.example/?stream="+strings.ToLower(who)+"-1") {
			t.Fatalf("%s was announced after the webhook was replaced and before a fresh opt-in", who)
		}
	}
	// A test send is the marker: the worker reaches it only after whatever
	// was queued ahead of it was dropped, and it is delivered.
	if err := s.Test(Discord); err != nil {
		t.Fatal(err)
	}
	waitStatus(t, s, func(st Status) bool { return st.LastSuccess != nil })
	got := settled(1)
	if len(got) != 1 {
		t.Fatalf("Discord received %d requests while the consent stood withdrawn, want only the test send:\n%s", len(got), strings.Join(got, "\n"))
	}
	if want := "POST https://discord.com/api/webhooks/456/second-synthetic?wait=true\n"; !strings.HasPrefix(got[0], want) {
		t.Fatalf("the test send did not go to the webhook saved now:\n%s", got[0])
	}
	if !strings.Contains(got[0], "Test notification.") || strings.Contains(got[0], "is now live") {
		t.Fatalf("the one request that passed was not the test line:\n%s", got[0])
	}
	if q, _ := streamLiveStatus(t, s); q != 0 {
		t.Fatalf("stream_live = %d while the consent stood withdrawn, want 0", q)
	}

	// The explicit opt-in, at the revision the replacement left behind. The
	// stream announced now is one that was never queued.
	c = s.View().Config
	c.AnnounceStreamLive = true
	if err := s.Save(c); err != nil {
		t.Fatal(err)
	}
	if !s.PublishStreamLive("Casey", "https://hub.example/?stream=casey-1") {
		t.Fatal("a fresh opt-in did not let the announcement through")
	}
	waitStatus(t, s, func(st Status) bool { return st.StreamLive == 1 })
	got = settled(2)
	if len(got) != 2 {
		t.Fatalf("Discord received %d requests in all, want the test send and the one announcement:\n%s", len(got), strings.Join(got, "\n"))
	}
	want := "POST https://discord.com/api/webhooks/456/second-synthetic?wait=true\n" +
		`{"content":"Casey is now live on Dark Pawns: https://hub.example/?stream=casey-1","allowed_mentions":{"parse":[]}}`
	if got[1] != want {
		t.Fatalf("the announcement on the wire is\n%s\nwant\n%s", got[1], want)
	}

	for _, text := range []string{logs.String(), s.View().Status[Discord].LastError, s.View().Status[Discord].Source} {
		for _, secret := range []string{"first-synthetic", "second-synthetic", "discord.com/api/webhooks"} {
			if strings.Contains(text, secret) {
				t.Fatalf("credential reached a log or the status: %q", text)
			}
		}
	}
}
