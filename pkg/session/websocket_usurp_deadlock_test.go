package session

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/zax0rz/darkpawns/pkg/game"
)

// A second browser login for a character that is still playing in the first
// browser is C's USURP (src/interpreter.c:1552-1560, 1642-1649).
// performDupeCheck holds playerLifecycleMu while it waits for the old writer,
// so the old writer must report its output flushed before its own teardown asks
// for that lock. It used to report afterwards: both sides waited forever, the
// next ExtractPendingChars stopped the game loop, and nobody could log in
// (production, 2026-12-23). Both ends here are real sockets on purpose: the
// other usurp tests install a drain func, which never runs writePump.
func TestWebSocketUsurpReleasesLifecycleLock(t *testing.T) {
	t.Setenv("JWT_SECRET", "entry-transport-test-jwt-secret-at-least-32")
	t.Cleanup(game.SetCharacterNowForTest(func() time.Time { return time.Unix(1700000000, 0) }))
	database := entryDatabase(t)
	entrySeed(t, database, "Aiko")
	manager := entryTransportManager(t, database)
	server := httptest.NewServer(http.HandlerFunc(manager.HandleWebSocket))
	t.Cleanup(server.Close)

	first := entryWebSocketDial(t, server.URL)
	t.Cleanup(func() { _ = first.Close() })
	entryWebSocketFreshJourney(t, first, "aiko", "oraclepass")
	old, ok := manager.GetSession("Aiko")
	if !ok {
		t.Fatal("first login did not register")
	}

	state := entryWebSocketReconnectJourney(t, server.URL, "aiko", "oraclepass")
	if got := strings.Join(state.Transcript, ""); !strings.Contains(got, "You take over your own body, already in use!\r\n") {
		t.Fatalf("new login output = %q, want the usurp line", got)
	}

	// The old browser still gets both of C's lines, then an orderly close.
	_ = first.SetReadDeadline(time.Now().Add(5 * time.Second))
	var told strings.Builder
	for {
		_, raw, err := first.ReadMessage()
		if err != nil {
			var closed *websocket.CloseError
			if !errors.As(err, &closed) || !websocket.IsCloseError(err, websocket.CloseNormalClosure, websocket.CloseNoStatusReceived) {
				t.Fatalf("old connection ended with %v, want an orderly close (got %q)", err, told.String())
			}
			break
		}
		var frame struct {
			Data struct {
				Text string `json:"text"`
			} `json:"data"`
		}
		if json.Unmarshal(raw, &frame) == nil {
			told.WriteString(frame.Data.Text)
		}
	}
	const want = "\r\nThis body has been usurped!\r\n\r\nMultiple login detected -- disconnecting.\r\n"
	if !strings.Contains(told.String(), want) {
		t.Fatalf("old connection output = %q, want %q", told.String(), want)
	}

	// The game loop takes this lock from ExtractPendingChars.
	unlocked := make(chan struct{})
	go func() {
		manager.playerLifecycleMu.Lock()
		defer manager.playerLifecycleMu.Unlock()
		close(unlocked)
	}()
	select {
	case <-unlocked:
	case <-time.After(5 * time.Second):
		t.Fatal("playerLifecycleMu is still held after the usurp")
	}

	// The old transport's teardown must not take the body from the new login.
	select {
	case <-old.writerDone:
	case <-time.After(5 * time.Second):
		t.Fatal("old writer never finished")
	}
	if got, ok := manager.GetSession("Aiko"); !ok || got == old {
		t.Fatal("the new login does not hold the character after the old transport closed")
	}
	if _, ok := manager.world.GetPlayer("Aiko"); !ok {
		t.Fatal("the usurped body left the world")
	}
}
