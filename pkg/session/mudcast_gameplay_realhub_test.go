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

// TestMUDcastRealHubGameplayTypedOutput drives the integrated typed-output
// lane (captureMUDcastEvent: combat, prompt, say_self) through a real local
// MUDcast hub with its delay enforced, across device pairing with an
// explicit sharing scope, the map mask, and panic blackout. Only the
// session, the typed lines and the browser approval are synthetic; the hub
// binary is the real thing (MUDCAST_TEST_HUB, as in
// mudcast_realhub_test.go). Raw player text is sent as a negative control
// and must never appear in a viewer snapshot: no blanket raw capture.
//
// Room views through sendObservationForPlayer act as fences: a snapshot
// proving a fence room arrived also proves everything captured before it
// was published (or, for suppressed markers, was not published at all).
func TestMUDcastRealHubGameplayTypedOutput(t *testing.T) {
	bin := os.Getenv("MUDCAST_TEST_HUB")
	if bin == "" {
		t.Skip("set MUDCAST_TEST_HUB to a mudcast-server binary")
	}
	if _, err := os.Stat(bin); err != nil {
		t.Fatalf("MUDCAST_TEST_HUB %q: %v", bin, err)
	}

	// Isolate the process-wide policy store from policy-store tests: no
	// store installed means the contract defaults (combat/prompt on,
	// say=mine, channels off) and MinDelaySec as the delay floor.
	if err := LoadMUDcastPolicy(""); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = LoadMUDcastPolicy("") }()

	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := l.Addr().String()
	l.Close()
	origin := "http://" + addr
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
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
	// A two-second floor keeps the run inside the time budget while still
	// proving the hub delays publication.
	SetMUDcastConfig(MUDcastConfig{HubURL: origin, MinDelaySec: 2})

	s := newGMCPSession(t)
	defer s.closeMUDcast()
	s.EnableGMCP()
	drainQueued(t, s)

	// Pair with an explicit sharing scope. Channels are requested true on
	// purpose: the default policy narrows them off, and say_other has no
	// lane at all, so both negative sentinels below must stay private.
	s.HandleGMCP("MUDcast.Pair", `{"title":"Gameplay typed-output test","allow_clips":true,`+
		`"sharing":{"combat":true,"prompt":true,"equipment":true,"socials":true,`+
		`"score":"standard","say":"mine","channels":true}}`)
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
	if live.Sharing == nil || !live.Sharing.Combat || !live.Sharing.Prompt ||
		live.Sharing.Say != MUDcastSayMine || live.Sharing.Channels {
		t.Fatalf("unexpected granted sharing scope %+v", live.Sharing)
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
	// waitForFence polls viewer snapshots until one contains fence. Every
	// snapshot seen on the way is also checked against forbidden, so a
	// suppressed marker fails the test even if it surfaces early.
	waitForFence := func(fence string, forbidden ...string) string {
		t.Helper()
		for until := time.Now().Add(10 * time.Second); ; {
			got := snapshot()
			for _, bad := range forbidden {
				if strings.Contains(got, bad) {
					t.Fatalf("viewer snapshot published forbidden %s", bad)
				}
			}
			if strings.Contains(got, fence) {
				return got
			}
			if time.Now().After(until) {
				t.Fatalf("no viewer snapshot containing fence %s", fence)
			}
			time.Sleep(250 * time.Millisecond)
		}
	}
	mustContain := func(got, marker string) {
		t.Helper()
		if !strings.Contains(got, marker) {
			t.Fatalf("viewer snapshot missing %s", marker)
		}
	}

	// Phase A: typed combat/prompt/say_self publish after the delay;
	// raw tells, other players' speech and channel text never do.
	s.Send("Someone tells you, 'GAMEPLAY_PRIVATE_TELL'\r\n")
	s.captureMUDcastEvent(s.player, MUDcastEventSayOther, "Someone says, 'GAMEPLAY_SAY_OTHER'\r\n")
	s.captureMUDcastEvent(s.player, MUDcastEventChannels, "Carol gossips, 'GAMEPLAY_CHANNEL'\r\n")
	s.captureMUDcastEvent(s.player, MUDcastEventCombat, "a rat bites you for 3 damage. GAMEPLAY_COMBAT_A\r\n")
	s.captureMUDcastEvent(s.player, MUDcastEventPrompt, "H:42/50 M:10/10 V:20/20 GAMEPLAY_PROMPT_A >\r\n")
	s.captureMUDcastEvent(s.player, MUDcastEventSaySelf, "You say, 'GAMEPLAY_SAY_A'\r\n")
	room("GAMEPLAY_ROOM_A")
	if got := snapshot(); strings.Contains(got, "GAMEPLAY_ROOM_A") ||
		strings.Contains(got, "GAMEPLAY_COMBAT_A") {
		t.Fatal("early publication before the hub delay elapsed")
	}
	got := waitForFence("GAMEPLAY_ROOM_A",
		"GAMEPLAY_PRIVATE_TELL", "GAMEPLAY_SAY_OTHER", "GAMEPLAY_CHANNEL")
	mustContain(got, "GAMEPLAY_COMBAT_A")
	mustContain(got, "GAMEPLAY_PROMPT_A")
	mustContain(got, "GAMEPLAY_SAY_A")

	// Phase B: under the map mask nothing captures — no room, and no
	// typed combat/prompt/say either. After unmasking, the same lanes
	// publish again (the fence proves the suppression was the mask).
	s.HandleGMCP("MUDcast.Mask", `{"mode":"map"}`)
	if status().Mask != "map" {
		t.Fatal("map mask not confirmed")
	}
	room("GAMEPLAY_ROOM_MASKED")
	s.captureMUDcastEvent(s.player, MUDcastEventCombat, "GAMEPLAY_COMBAT_MASKED\r\n")
	s.captureMUDcastEvent(s.player, MUDcastEventPrompt, "GAMEPLAY_PROMPT_MASKED\r\n")
	s.captureMUDcastEvent(s.player, MUDcastEventSaySelf, "You say, 'GAMEPLAY_SAY_MASKED'\r\n")
	s.HandleGMCP("MUDcast.Mask", `{"mode":"none"}`)
	if status().Mask != "none" {
		t.Fatal("unmask not confirmed")
	}
	s.captureMUDcastEvent(s.player, MUDcastEventCombat, "GAMEPLAY_COMBAT_B\r\n")
	room("GAMEPLAY_ROOM_B")
	got = waitForFence("GAMEPLAY_ROOM_B",
		"GAMEPLAY_ROOM_MASKED", "GAMEPLAY_COMBAT_MASKED",
		"GAMEPLAY_PROMPT_MASKED", "GAMEPLAY_SAY_MASKED",
		"GAMEPLAY_PRIVATE_TELL", "GAMEPLAY_SAY_OTHER", "GAMEPLAY_CHANNEL")
	mustContain(got, "GAMEPLAY_COMBAT_B")

	// Phase C: panic purges what is still inside the hub's delay window
	// and blackout captures nothing; after recovery the lanes flow again.
	s.captureMUDcastEvent(s.player, MUDcastEventCombat, "GAMEPLAY_COMBAT_PURGED\r\n")
	time.Sleep(250 * time.Millisecond) // let the frame reach the hub buffer
	s.HandleGMCP("MUDcast.Panic", "{}")
	if status().Mask != "blackout" {
		t.Fatal("panic not confirmed")
	}
	room("GAMEPLAY_ROOM_BLACKOUT")
	s.captureMUDcastEvent(s.player, MUDcastEventCombat, "GAMEPLAY_COMBAT_BLACKOUT\r\n")
	s.captureMUDcastEvent(s.player, MUDcastEventPrompt, "GAMEPLAY_PROMPT_BLACKOUT\r\n")
	s.captureMUDcastEvent(s.player, MUDcastEventSaySelf, "You say, 'GAMEPLAY_SAY_BLACKOUT'\r\n")
	s.HandleGMCP("MUDcast.Mask", `{"mode":"none"}`)
	if status().Mask != "none" {
		t.Fatal("recovery failed")
	}
	s.captureMUDcastEvent(s.player, MUDcastEventCombat, "GAMEPLAY_COMBAT_C\r\n")
	room("GAMEPLAY_ROOM_C")
	got = waitForFence("GAMEPLAY_ROOM_C",
		"GAMEPLAY_COMBAT_PURGED", "GAMEPLAY_ROOM_BLACKOUT",
		"GAMEPLAY_COMBAT_BLACKOUT", "GAMEPLAY_PROMPT_BLACKOUT", "GAMEPLAY_SAY_BLACKOUT",
		"GAMEPLAY_PRIVATE_TELL", "GAMEPLAY_SAY_OTHER", "GAMEPLAY_CHANNEL")
	mustContain(got, "GAMEPLAY_COMBAT_C")

	s.HandleGMCP("MUDcast.Stop", "{}")
	if status().State != "stopped" {
		t.Fatal("stop failed")
	}
}
