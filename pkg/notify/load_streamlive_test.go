package notify

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// envConsented writes a settings file that holds a consent to stream
// announcements given while the Discord webhook came from the environment,
// and returns its path and the routing it records. Two unrelated choices
// are stored off their defaults, so that a load which moved them is seen.
func envConsented(t *testing.T, webhook string) (string, Config) {
	t.Helper()
	emptyEnv(t)
	t.Setenv("DP_NOTIFY_DISCORD_WEBHOOK", webhook)
	path := filepath.Join(t.TempDir(), "notifications.json")
	s, err := New(path)
	if err != nil {
		t.Fatal(err)
	}
	c := s.View().Config
	c.Discord = Destination{Enabled: true, Events: []string{Login, Level}}
	c.Pushover.Events = []string{Created}
	c.GossipNotice = false
	c.AnnounceStreamLive = true
	if err := s.Save(c); err != nil {
		t.Fatal(err)
	}
	return path, s.View().Config
}

// A consent in the file was given to the webhook in place when it was
// saved. A webhook the environment provides can be edited between runs and
// the file cannot tell, and a missing one carries nothing, so a load with
// either withdraws the consent: in memory, in the file, at a new revision.
// The rest of the routing is as it was, a body written before the restart
// is refused now and after the next restart, and the explicit opt-in at the
// current revision is what turns the route back on.
func TestStreamLiveConsentWithdrawnWhenWebhookIsNotSaved(t *testing.T) {
	for name, next := range map[string]struct {
		webhook string
		ready   bool
		source  string
	}{
		"webhook replaced in the environment between restarts":  {secondWebhook.URL, true, "environment"},
		"webhook removed from the environment between restarts": {"", false, "none"},
	} {
		t.Run(name, func(t *testing.T) {
			path, given := envConsented(t, firstWebhook.URL)
			t.Setenv("DP_NOTIFY_DISCORD_WEBHOOK", next.webhook)

			s, err := New(path)
			if err != nil {
				t.Fatal(err)
			}
			want := given
			want.Revision++
			want.AnnounceStreamLive = false
			after := s.View()
			if got := jsonOf(t, after.Config); got != jsonOf(t, want) {
				t.Fatalf("after the restart the routing is\n %s\nwant\n %s", got, jsonOf(t, want))
			}
			if s.StreamLiveEnabled() {
				t.Fatal("StreamLiveEnabled after the restart")
			}
			if st := after.Status[Discord]; st.Ready != next.ready || st.Source != next.source {
				t.Fatalf("after the restart the destination reports %+v, want ready %v from %q", st, next.ready, next.source)
			}
			// The same state is in the file, in its usual shape: no webhook
			// and nothing derived from one.
			raw, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if stored := storedConfig(t, path); jsonOf(t, stored) != jsonOf(t, want) {
				t.Fatalf("after the restart the settings file is\n %s\nwant\n %s", jsonOf(t, stored), jsonOf(t, want))
			}
			var shape diskConfig
			if err := json.Unmarshal(raw, &shape); err != nil || shape.Credentials != nil {
				t.Fatalf("the settings file gained credentials or lost its shape: %s (%v)", raw, err)
			}
			for _, secret := range []string{"first-synthetic", "second-synthetic"} {
				if strings.Contains(string(raw), secret) {
					t.Fatalf("the settings file holds %q", secret)
				}
			}

			// Routing for ordinary login alerts is unchanged. Publish queues
			// synchronously. Delivery readiness is checked separately above.
			s.Publish(Event{Login, "Avery", 0})
			select {
			case j := <-s.workers[Discord].jobs:
				if j.revision != want.Revision {
					t.Fatalf("login alert revision = %d, want %d", j.revision, want.Revision)
				}
			default:
				t.Fatal("login alert was not queued")
			}

			// A body written before the restart still carries the consent on
			// its old revision: refused now, and after another restart,
			// which loads the withdrawn file and moves nothing more.
			if err := s.Save(given); !errors.Is(err, ErrConflict) {
				t.Fatalf("a body written before the restart: %v, want ErrConflict", err)
			}
			again, err := New(path)
			if err != nil {
				t.Fatal(err)
			}
			if got := jsonOf(t, again.View().Config); got != jsonOf(t, want) {
				t.Fatalf("a second restart loaded\n %s\nwant\n %s", got, jsonOf(t, want))
			}
			if err := again.Save(given); !errors.Is(err, ErrConflict) {
				t.Fatalf("a body written before the first restart, after a second: %v, want ErrConflict", err)
			}
			if got := jsonOf(t, s.View().Config); got != jsonOf(t, want) {
				t.Fatalf("a refused stale body changed the routing to\n %s", got)
			}
			if s.PublishStreamLive("Walker", streamLiveWatchLink) || len(s.workers[Discord].jobs) != 0 {
				t.Fatal("an announcement was queued before a fresh opt-in")
			}

			// The fresh opt-in takes the destination as the restart left it.
			fresh := s.View().Config
			fresh.AnnounceStreamLive = true
			if !next.ready {
				if err := s.Save(fresh); !errors.Is(err, ErrNotReady) {
					t.Fatalf("consent without usable credentials: %v, want ErrNotReady", err)
				}
				return
			}
			if err := s.Save(fresh); err != nil {
				t.Fatalf("a fresh opt-in at the current revision: %v", err)
			}
			if !s.StreamLiveEnabled() || !storedConfig(t, path).AnnounceStreamLive {
				t.Fatal("the fresh opt-in was not saved")
			}
			if !s.PublishStreamLive("Walker", streamLiveWatchLink) {
				t.Fatal("the fresh opt-in did not let an announcement through")
			}
			if j := <-s.workers[Discord].jobs; j.revision != s.View().Config.Revision || j.message != "Walker is now live on Dark Pawns: "+streamLiveWatchLink {
				t.Fatalf("the fresh opt-in queued %+v", j)
			}
		})
	}
}

// The other way round: a webhook saved from the console is the same one
// after a restart, so its consent is loaded as it was written, at the
// revision it was written, and the file is not touched. An environment that
// names another webhook does not change that: the saved one is in use.
func TestStreamLiveConsentSurvivesRestartWithSavedWebhook(t *testing.T) {
	s := consentedService(t)
	before := s.View()
	raw, err := os.ReadFile(s.path)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("DP_NOTIFY_DISCORD_WEBHOOK", secondWebhook.URL)
	for range 2 {
		loaded, err := New(s.path)
		if err != nil {
			t.Fatal(err)
		}
		if got := jsonOf(t, loaded.View().Config); got != jsonOf(t, before.Config) || !loaded.StreamLiveEnabled() {
			t.Fatalf("a restart loaded\n %s\nwant\n %s\nStreamLiveEnabled %v", got, jsonOf(t, before.Config), loaded.StreamLiveEnabled())
		}
		if got, want := jsonOf(t, loaded.View().Status[Discord]), jsonOf(t, before.Status[Discord]); got != want {
			t.Fatalf("after a restart the destination reports %s, want %s", got, want)
		}
		if inUse := loaded.vault.snapshot.Load().values[Discord]; inUse != firstWebhook {
			t.Fatalf("after a restart the destination in use is %+v, want the saved %+v", inUse, firstWebhook)
		}
		if !loaded.PublishStreamLive("Walker", streamLiveWatchLink) {
			t.Fatal("a restart withdrew the consent")
		}
	}
	if now, err := os.ReadFile(s.path); err != nil || !bytes.Equal(now, raw) {
		t.Fatalf("a restart rewrote the settings file: %v\n%s", err, now)
	}
}

// A file that holds no consent is loaded as it is, whatever the environment
// says: restarts move neither the revision nor the file.
func TestStreamLiveRestartWithoutConsentRewritesNothing(t *testing.T) {
	emptyEnv(t)
	t.Setenv("DP_NOTIFY_DISCORD_WEBHOOK", firstWebhook.URL)
	path := filepath.Join(t.TempDir(), "notifications.json")
	s, err := New(path)
	if err != nil {
		t.Fatal(err)
	}
	c := s.View().Config
	c.Discord = Destination{Enabled: true, Events: []string{Login}}
	if err := s.Save(c); err != nil {
		t.Fatal(err)
	}
	before := s.View().Config
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("DP_NOTIFY_DISCORD_WEBHOOK", secondWebhook.URL)
	loaded, err := New(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := jsonOf(t, loaded.View().Config); got != jsonOf(t, before) {
		t.Fatalf("a restart without a consent to withdraw loaded\n %s\nwant\n %s", got, jsonOf(t, before))
	}
	if now, err := os.ReadFile(path); err != nil || !bytes.Equal(now, raw) {
		t.Fatalf("a restart without a consent to withdraw rewrote the settings file: %v\n%s", err, now)
	}
}

// The withdrawal is written before the server serves with the consent
// withdrawn, so no later restart can load the consent again. A file that
// cannot be written fails the load, as a malformed one does, and is left as
// it was.
func TestStreamLiveConsentWithdrawalNeedsAWritableFile(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("directory write permissions cannot be removed with chmod on Windows")
	}
	if os.Geteuid() == 0 {
		t.Skip("root is not stopped by a read-only directory")
	}
	path, given := envConsented(t, firstWebhook.URL)
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Dir(path)
	info, err := os.Stat(dir)
	if err != nil {
		t.Fatal(err)
	}
	mode := info.Mode().Perm()
	t.Cleanup(func() { _ = os.Chmod(dir, mode) })
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Setenv("DP_NOTIFY_DISCORD_WEBHOOK", secondWebhook.URL)
	if _, err := New(path); err == nil {
		t.Fatal("the server loaded with a consent it could not withdraw")
	}
	if now, err := os.ReadFile(path); err != nil || !bytes.Equal(now, raw) {
		t.Fatalf("the refused load left the settings file changed: %v\n%s", err, now)
	}
	if err := os.Chmod(dir, mode); err != nil {
		t.Fatal(err)
	}
	s, err := New(path)
	if err != nil {
		t.Fatal(err)
	}
	want := given
	want.Revision++
	want.AnnounceStreamLive = false
	if got := jsonOf(t, s.View().Config); got != jsonOf(t, want) || s.StreamLiveEnabled() {
		t.Fatalf("once the file can be written the load left\n %s\nwant\n %s\nStreamLiveEnabled %v", got, jsonOf(t, want), s.StreamLiveEnabled())
	}
}
