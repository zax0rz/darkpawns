package session

import (
	"strings"
	"sync"
	"testing"
)

// An active stream follows only the broadcaster's own body while the
// descriptor switches and returns under it.
func TestMUDcastActiveStreamConcurrentSwitch(t *testing.T) {
	hub := newMockMUDcastHub(t, 1)
	t.Cleanup(func() { SetMUDcastConfig(MUDcastConfig{}) })
	SetMUDcastConfig(MUDcastConfig{HubURL: hub.server.URL})
	m, s, h := switchGateFixture(t)
	s.send = make(chan []byte, 10000)
	h.send = make(chan []byte, 10000)
	t.Cleanup(s.closeMUDcast)
	own := s.player
	s.EnableGMCP()
	drainQueued(t, s)
	s.HandleGMCP("MUDcast.Pair", `{}`)
	waitForGMCP(t, s, "MUDcast.PairCode")
	waitForGMCP(t, s, "MUDcast.Status")

	borrowed := lifecycleRoomView()
	borrowed.Name = "Borrowed Secret"
	var wg sync.WaitGroup
	wg.Go(func() {
		for range 100 {
			m.world.MovementLook(h.player)
			s.captureMUDcastRoomView(h.player, borrowed)
			s.captureMUDcastRoomView(own, lifecycleRoomView())
		}
	})
	for range 100 {
		if err := cmdSwitch(s, []string{"Borrowed"}); err != nil {
			t.Fatal(err)
		}
		if err := cmdReturn(s, nil); err != nil {
			t.Fatal(err)
		}
	}
	wg.Wait()

	// A sync that a whole switch and return overlaps may have read the
	// borrowed body, so none of its payloads reach the stream.
	release := s.stampMUDcastSource()
	if err := cmdSwitch(s, []string{"Borrowed"}); err != nil {
		t.Fatal(err)
	}
	if err := cmdReturn(s, nil); err != nil {
		t.Fatal(err)
	}
	s.forwardMUDcastGMCP("Char.Vitals", `{"hp":666}`)
	release()

	// The stream is still live for the original body. The marker is queued
	// last, so every earlier frame has reached the hub when it arrives.
	marker := lifecycleRoomView()
	marker.Name = "Final Marker"
	waitUntilMUDcast(t, "final own-body frame", func() bool {
		s.captureMUDcastRoomView(own, marker)
		for _, f := range hub.framesSnapshot() {
			if strings.Contains(string(f.Data), "Final Marker") {
				return true
			}
		}
		return false
	})
	for _, f := range hub.framesSnapshot() {
		data := string(f.Data)
		if strings.Contains(data, "Borrowed Secret") || strings.Contains(data, "Room B") || strings.Contains(data, "666") {
			t.Fatalf("borrowed body reached the stream: %s", data)
		}
	}
}
