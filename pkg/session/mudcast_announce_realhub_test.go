package session

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/zax0rz/darkpawns/pkg/notify"
)

// startRealHub runs a hub binary on loopback until the test ends and returns
// its origin. The binary is the one MUDCAST_TEST_HUB names, so this is the
// hub's real directory and watch link, not the mock's idea of them.
func startRealHub(t *testing.T, args ...string) string {
	t.Helper()
	bin := os.Getenv("MUDCAST_TEST_HUB")
	if bin == "" {
		t.Skip("set MUDCAST_TEST_HUB to a mudcast-server binary")
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := l.Addr().String()
	l.Close()
	origin := "http://" + addr
	ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
	cmd := exec.CommandContext(ctx, bin, append([]string{"-addr", addr, "-data-dir", t.TempDir(), "-require-auth"}, args...)...)
	cmd.Env = []string{"PATH=" + os.Getenv("PATH")}
	if err := cmd.Start(); err != nil {
		cancel()
		t.Fatal(err)
	}
	t.Cleanup(func() { cancel(); _ = cmd.Wait() })
	client := &http.Client{Timeout: 2 * time.Second}
	for until := time.Now().Add(5 * time.Second); ; {
		resp, err := client.Get(origin + "/readyz")
		if err == nil {
			resp.Body.Close()
			if resp.StatusCode == http.StatusNoContent {
				break
			}
		}
		if time.Now().After(until) {
			t.Fatal("loopback hub did not become ready")
		}
		time.Sleep(50 * time.Millisecond)
	}
	return origin
}

// pairRealHubStream pairs, on the real hub, a stream that asked for a Discord
// announcement with a two second delay, and returns the status that
// announced it live.
func pairRealHubStream(t *testing.T, s *Session, origin string) mudcastStatus {
	t.Helper()
	s.HandleGMCP("MUDcast.Pair", `{"title":"Local native test","delay_sec":2,"announce_discord":true}`)
	var code mudcastPairCode
	if json.Unmarshal([]byte(waitForGMCP(t, s, "MUDcast.PairCode")), &code) != nil || code.Code == "" {
		t.Fatal("missing pairing code")
	}
	body, _ := json.Marshal(map[string]string{"user_code": code.Code, "broadcaster": "tester"})
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, origin+"/v1/device/approve", strings.NewReader(string(body)))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Origin", origin)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("approval status %d", res.StatusCode)
	}
	raw := waitForGMCP(t, s, "MUDcast.Status")
	var live mudcastStatus
	if err := json.Unmarshal([]byte(raw), &live); err != nil {
		t.Fatal(err)
	}
	if live.State != "live" || live.StreamID == "" || live.EffectiveDelaySec != 2 {
		t.Fatalf("unexpected live status %s", raw)
	}
	return live
}

// realHubDirectoryEntry is the stream's entry in the hub's directory as the
// hub wrote it, key by key, so a test can pin both what the watcher reads
// and what the directory does not carry.
func realHubDirectoryEntry(t *testing.T, origin, streamID string) (map[string]json.RawMessage, bool) {
	t.Helper()
	resp, err := http.Get(origin + "/v1/streams") // #nosec G703 -- the loopback test hub startRealHub launched
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("directory status %d", resp.StatusCode)
	}
	var listing []map[string]json.RawMessage
	if err := json.NewDecoder(resp.Body).Decode(&listing); err != nil {
		t.Fatalf("the hub's directory is not a JSON array of entries: %v", err)
	}
	for _, item := range listing {
		var id string
		if json.Unmarshal(item["stream_id"], &id) == nil && id == streamID {
			return item, true
		}
	}
	return nil, false
}

// realHubDirectoryField is one string field of a directory entry.
func realHubDirectoryField(t *testing.T, entry map[string]json.RawMessage, key string) string {
	t.Helper()
	raw, ok := entry[key]
	if !ok {
		t.Fatalf("the hub's directory entry has no %q key: %v", key, entry)
	}
	var value string
	if err := json.Unmarshal(raw, &value); err != nil {
		t.Fatalf("the hub's directory entry has a %q key that is not a string: %s", key, raw)
	}
	return value
}

// The announcement against a real hub, which is the whole chain the mock hub
// can only stand in for:
//
//   - the hub's welcome carries the watch link the builder trusts;
//   - inside the publication delay the hub's own directory does not list the
//     stream, and nothing is queued;
//   - once the delay has passed the directory lists it, live, under the
//     identity this server produced, and the watcher queues exactly one
//     announcement;
//   - after a stop the hub ends the stream at its own horizon, and nothing
//     further is queued.
//
// This is also the split deployment the link rule allows: the server reaches
// the hub on one address (here loopback) and the public watches on another.
func TestMUDcastRealHubAnnounceAfterPublicationHorizon(t *testing.T) {
	const public = "https://hub.example"
	origin := startRealHub(t, "-public-url", public)
	shortenMUDcastAnnounce(t)
	t.Cleanup(func() { SetMUDcastConfig(MUDcastConfig{}) })
	t.Setenv("DP_NOTIFY_DISCORD_WEBHOOK", "https://discord.com/api/webhooks/123456/test-token")
	svc, err := notify.New(filepath.Join(t.TempDir(), "notify.json"))
	if err != nil {
		t.Fatal(err)
	}
	c := svc.View().Config
	c.Discord = notify.Destination{Enabled: true, Events: []string{notify.Login}}
	c.AnnounceStreamLive = true
	if err := svc.Save(c); err != nil {
		t.Fatal(err)
	}
	SetMUDcastConfig(MUDcastConfig{HubURL: origin, PublicURL: public, MinDelaySec: 2})
	s := newGMCPSession(t)
	// Stop the stream before the hub goes away, then wait for its watcher:
	// it reads the timing vars an earlier cleanup restores.
	t.Cleanup(func() {
		done := s.mudcastAnnounceDone()
		s.closeMUDcast()
		if done != nil {
			select {
			case <-done:
			case <-time.After(5 * time.Second):
				t.Error("the announcement watcher outlived its stream")
			}
		}
	})
	s.manager.SetNotifications(svc)
	s.EnableGMCP()
	drainQueued(t, s)
	live := pairRealHubStream(t, s, origin)
	rig := &announceRig{s: s, svc: svc, stream: live.StreamID, public: public}
	done := rig.waitWatcherStarted(t)
	ctx := t.Context()
	client := mudcastAnnounceClient(nil)
	want := mudcastDirectoryStream{streamID: live.StreamID, charName: s.player.GetName(), mud: "darkpawns"}

	// The hub's own link is the one the builder would post, byte for byte.
	if live.URL != public+"/?stream="+live.StreamID {
		t.Fatalf("the hub's watch link is %q, want %q", live.URL, public+"/?stream="+live.StreamID)
	}
	if link, ok := mudcastAnnounceLink(public, live.StreamID, live.URL); !ok || link != live.URL {
		t.Fatalf("the builder answered (%q, %v) for the hub's own link %q", link, ok, live.URL)
	}

	// Inside the delay the hub's directory is readable and does not list the
	// stream: the listing is the evidence, and there is none yet.
	listed, err := mudcastDirectoryListsLive(ctx, client, origin, want)
	if err != nil {
		t.Fatalf("the hub's directory could not be read: %v", err)
	}
	if listed {
		t.Fatal("the hub's directory listed a stream that is inside its publication delay")
	}
	if _, present := realHubDirectoryEntry(t, origin, live.StreamID); present {
		t.Fatal("the hub's directory carries the stream inside its publication delay")
	}
	if st := rig.discordStatus(t); st.Queued != 0 || st.StreamLive != 0 {
		t.Fatalf("Discord received something inside the stream's delay: %+v", st)
	}

	// Past the horizon the hub lists it, live, as this character's human
	// stream on this MUD. The entry carries no mask: that gap is why the
	// watcher reads the mask from this server's hub-confirmed state. Should
	// the hub start publishing one, this fails and the watcher is due a
	// second look.
	waitUntilMUDcast(t, "the hub's directory to list the stream past its horizon", func() bool {
		listed, err = mudcastDirectoryListsLive(ctx, client, origin, want)
		return err == nil && listed
	})
	if err != nil {
		t.Fatalf("the hub's directory could not be read past the horizon: %v", err)
	}
	entry, present := realHubDirectoryEntry(t, origin, live.StreamID)
	if !present {
		t.Fatal("the directory reader vouched for a stream the hub's directory does not carry")
	}
	for key, value := range map[string]string{
		"state": mudcastAnnounceStateLive, "character": s.player.GetName(), "mud": "darkpawns", "broadcaster_type": "human",
	} {
		if got := realHubDirectoryField(t, entry, key); got != value {
			t.Fatalf("the hub lists %s = %q, want %q: %v", key, got, value, entry)
		}
	}
	if mask, has := entry["mask"]; has {
		t.Fatalf("the hub's directory now carries a mask (%s): the watcher reads the mask locally and must be revisited", mask)
	}

	// The watcher, reading that directory, queues exactly one announcement.
	deadline := time.Now().Add(5 * time.Second)
	for rig.discordStatus(t).StreamLive != 1 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if st := rig.discordStatus(t); st.StreamLive != 1 || st.Queued != 1 {
		t.Fatalf("the listed stream was not announced once: %+v", st)
	}
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the announcement watcher did not exit after announcing")
	}

	// A stop: this server's stream is gone at once. The hub ends it when its
	// own horizon passes, until then it still says live. Nothing further is
	// queued either way.
	s.HandleGMCP("MUDcast.Stop", `{}`)
	if st := rig.discordStatus(t); st.StreamLive != 1 || st.Queued != 1 {
		t.Fatalf("stopping the stream changed what Discord was queued: %+v", st)
	}
	waitUntilMUDcast(t, "the hub's directory to stop listing the stream as live", func() bool {
		got, err := mudcastDirectoryListsLive(ctx, client, origin, want)
		return err == nil && !got
	})
	if entry, present := realHubDirectoryEntry(t, origin, live.StreamID); present {
		if state := realHubDirectoryField(t, entry, "state"); state == mudcastAnnounceStateLive {
			t.Fatalf("the directory reader refused a stream the hub still lists live: %v", entry)
		}
	}
	if st := rig.discordStatus(t); st.StreamLive != 1 || st.Queued != 1 {
		t.Fatalf("a stopped stream was announced: %+v", st)
	}
}
