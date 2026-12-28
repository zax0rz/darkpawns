package session

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/zax0rz/darkpawns/pkg/game"
)

// TestMUDcastRealHubNativeReference uses a real local hub and the game's GMCP
// dispatcher. Only the player session, observations and browser approval are synthetic.
func TestMUDcastRealHubNativeReference(t *testing.T) {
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
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, "-addr", addr, "-data-dir", t.TempDir(), "-require-auth")
	cmd.Env = []string{"PATH=" + os.Getenv("PATH")}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { cancel(); _ = cmd.Wait() }()
	client := &http.Client{Timeout: 2 * time.Second}
	for until := time.Now().Add(5 * time.Second); ; {
		resp, err := client.Get(origin + "/readyz")
		if err == nil {
			resp.Body.Close()
			if resp.StatusCode == 204 {
				break
			}
		}
		if time.Now().After(until) {
			t.Fatal("loopback hub did not become ready")
		}
		time.Sleep(50 * time.Millisecond)
	}
	old := getMUDcastConfig()
	defer SetMUDcastConfig(old)
	SetMUDcastConfig(MUDcastConfig{HubURL: origin, MinDelaySec: 2})
	s := newGMCPSession(t)
	defer s.closeMUDcast()
	s.EnableGMCP()
	drainQueued(t, s)
	s.HandleGMCP("MUDcast.Pair", `{"title":"Local native test","allow_clips":true}`)
	var code mudcastPairCode
	if json.Unmarshal([]byte(waitForGMCP(t, s, "MUDcast.PairCode")), &code) != nil || code.Code == "" {
		t.Fatal("missing code")
	}
	body, _ := json.Marshal(map[string]string{"user_code": code.Code, "broadcaster": "tester"})
	req, err := http.NewRequestWithContext(ctx, "POST", origin+"/v1/device/approve", strings.NewReader(string(body)))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Origin", origin)
	res, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != 200 {
		t.Fatalf("approval status %d", res.StatusCode)
	}
	status := func() mudcastStatus {
		t.Helper()
		var st mudcastStatus
		if err := json.Unmarshal([]byte(waitForGMCP(t, s, "MUDcast.Status")), &st); err != nil {
			t.Fatal(err)
		}
		return st
	}
	live := status()
	if live.State != "live" || live.StreamID == "" || live.EffectiveDelaySec != 2 {
		t.Fatalf("unexpected live status %+v", live)
	}
	room := func(name string) {
		t.Helper()
		if err := s.sendObservationForPlayer(game.ObservationResult{Room: &game.RoomView{Name: name, VNum: 123}}, "", s.player); err != nil {
			t.Fatal(err)
		}
	}
	snapshot := func() string {
		t.Helper()
		conn, r, err := websocket.Dial(ctx, "ws://"+addr+"/v1/watch/"+url.PathEscape(live.StreamID), nil)
		if err != nil {
			if r != nil && r.StatusCode == 404 {
				return ""
			}
			t.Fatal(err)
		}
		defer conn.CloseNow()
		_, msg, err := conn.Read(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return string(msg)
	}
	waitForRoom := func(name string) {
		t.Helper()
		for until := time.Now().Add(6 * time.Second); ; {
			got := snapshot()
			for _, private := range []string{"PRIVATE_SENTINEL", "MASKED_SENTINEL", "PURGED_SENTINEL"} {
				if strings.Contains(got, private) {
					t.Fatalf("unexpected publication of %s", private)
				}
			}
			if strings.Contains(got, name) {
				return
			}
			if time.Now().After(until) {
				t.Fatalf("no viewer snapshot containing %s", name)
			}
			time.Sleep(250 * time.Millisecond)
		}
	}
	s.Send("Someone tells you, 'PRIVATE_SENTINEL'\r\n")
	room("FIRST_ROOM")
	if strings.Contains(snapshot(), "FIRST_ROOM") {
		t.Fatal("early publication")
	}
	waitForRoom("FIRST_ROOM")
	s.HandleGMCP("MUDcast.Mask", `{"mode":"map"}`)
	if status().Mask != "map" {
		t.Fatal("mask not confirmed")
	}
	room("MASKED_SENTINEL")
	s.HandleGMCP("MUDcast.Mask", `{"mode":"none"}`)
	if status().Mask != "none" {
		t.Fatal("unmask not confirmed")
	}
	room("SECOND_ROOM")
	waitForRoom("SECOND_ROOM")
	room("PURGED_SENTINEL")
	time.Sleep(250 * time.Millisecond)
	s.HandleGMCP("MUDcast.Panic", "{}")
	if status().Mask != "blackout" {
		t.Fatal("panic not confirmed")
	}
	s.HandleGMCP("MUDcast.Mask", `{"mode":"none"}`)
	if status().Mask != "none" {
		t.Fatal("recovery failed")
	}
	room("RECOVERED_ROOM")
	waitForRoom("RECOVERED_ROOM")
	s.HandleGMCP("MUDcast.Stop", "{}")
	if status().State != "stopped" {
		t.Fatal("stop failed")
	}
}
