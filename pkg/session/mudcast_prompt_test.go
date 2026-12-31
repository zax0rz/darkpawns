package session

import (
	"testing"
	"time"

	mudcast "github.com/mudcast/mudcast/sdk/go"
)

// TestMUDcastPromptNeedsStreamedOutput: a stream prompt follows only a flush
// that included output the stream carried. A tell alone, a trigger consumed by
// an earlier pass, and a trigger from before a mask change or switch send none.
func TestMUDcastPromptNeedsStreamedOutput(t *testing.T) {
	hub := newMockMUDcastHub(t, 1)
	SetMUDcastConfig(MUDcastConfig{HubURL: hub.server.URL, MinDelaySec: 0})
	t.Cleanup(func() { SetMUDcastConfig(MUDcastConfig{}) })
	s := startLiveMUDcastPrivacySession(t, hub)
	s.mudcast.mu.Lock()
	s.mudcast.sharing = MUDcastSharing{Combat: true, Prompt: true}
	s.mudcast.mu.Unlock()

	sent := 0
	wait := func() {
		t.Helper()
		deadline := time.Now().Add(2 * time.Second)
		for hub.countCode(mudcast.CodeOutput) < sent {
			if time.Now().After(deadline) {
				t.Fatalf("stream has %d output frames, want %d", hub.countCode(mudcast.CodeOutput), sent)
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
	// flush runs a prompt pass with pending player output and requires it to
	// publish exactly want more output frames (the stream prompt, or none).
	flush := func(want int, why string) {
		t.Helper()
		s.notePlayerOutput()
		s.sendPromptNow()
		drainQueued(t, s)
		sent += want
		wait()
		time.Sleep(200 * time.Millisecond)
		if got := hub.countCode(mudcast.CodeOutput); got != sent {
			t.Fatalf("%s: stream has %d output frames, want %d", why, got, sent)
		}
	}
	// event queues one eligible combat line and waits for it to publish.
	event := func() {
		t.Helper()
		s.captureMUDcastEvent(s.player, MUDcastEventCombat, "You hit the rat.")
		sent++
		wait()
	}

	flush(0, "private text alone")

	// A prompt queued independently must not trigger another on private output.
	s.captureMUDcastStatsPrompt(s.player, true)
	sent++
	wait()
	flush(0, "private text after an independent prompt")

	event()
	flush(1, "combat then prompt")
	flush(0, "tell after the prompt consumed the trigger")

	s.captureMUDcastRoomView(s.player, syntheticRoomView())
	sent++
	wait()
	flush(1, "room look then prompt")

	event()
	s.mudcast.mu.Lock()
	s.mudcast.maskEpoch++ // what mask, panic, stop and a new stream all do
	s.mudcast.mu.Unlock()
	flush(0, "trigger from an earlier mask epoch")

	event()
	s.manager.mu.Lock()
	s.switchedStartTime = time.Now() // switched and returned since
	s.manager.mu.Unlock()
	flush(0, "trigger from before a switch")

	event()
	s.sendPromptNow() // no pending player output: consumes, sends nothing
	drainQueued(t, s)
	flush(0, "trigger consumed by a bare prompt pass")
}
