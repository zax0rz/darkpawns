package session

import (
	"bytes"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/zax0rz/darkpawns/pkg/db"
	"github.com/zax0rz/darkpawns/pkg/game"
	"github.com/zax0rz/darkpawns/pkg/parser"
	"github.com/zax0rz/darkpawns/pkg/testutil"
)

// slowSave is longer than the one second shutdown used to allow each player.
const slowSave = 1500 * time.Millisecond

// slowSaveStore delays every save, and never finishes the save of stuck until
// the test releases it.
type slowSaveStore struct {
	db.GameStore
	delay   time.Duration
	stuck   string
	started chan struct{} // receives once per save that begins, when set
	release chan struct{}

	mu    sync.Mutex
	saved map[string]bool
}

func (d *slowSaveStore) SavePlayer(rec *db.PlayerRecord) error {
	if d.started != nil {
		d.started <- struct{}{}
	}
	if rec.Name == d.stuck {
		<-d.release
		return nil
	}
	time.Sleep(d.delay)
	if err := d.GameStore.SavePlayer(rec); err != nil {
		return err
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	d.saved[rec.Name] = true
	return nil
}

func (d *slowSaveStore) hasSaved(name string) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.saved[name]
}

func shutdownSaveFixture(t *testing.T, store *slowSaveStore, names ...string) (*Manager, map[string]*Session) {
	t.Helper()
	store.GameStore = testutil.NewMockDatabase()
	store.saved = make(map[string]bool)
	store.release = make(chan struct{})
	t.Cleanup(func() { close(store.release) })
	world := testutil.NewTestWorld()
	t.Cleanup(world.StopAITicker)
	m := newTestManager(t, world, store)
	sessions := make(map[string]*Session)
	for i, name := range names {
		s := makeTestSession(t, m, name, 8004, true)
		s.player.ID = i + 1
		s.transportDone = make(chan struct{})
		registerTestSession(t, m, s, name)
		sessions[name] = s
	}
	return m, sessions
}

// syncBuffer is a log sink that a cleanup goroutine may still be writing to
// when the test reads it.
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func captureServerLog(t *testing.T) *syncBuffer {
	t.Helper()
	buf := &syncBuffer{}
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(buf, nil)))
	t.Cleanup(func() { slog.SetDefault(previous) })
	return buf
}

// timedOutPlayers returns the log lines that report an abandoned cleanup.
func timedOutPlayers(log string) []string {
	var lines []string
	for line := range strings.Lines(log) {
		if strings.Contains(line, "session cleanup timed out") {
			lines = append(lines, line)
		}
	}
	return lines
}

// The process exits soon after shutdown returns, so a save still running then
// is lost. Both entry points must wait for every player.
func TestShutdownWaitsForEverySlowSave(t *testing.T) {
	for _, tc := range []struct {
		name     string
		shutdown func(*Manager, time.Duration)
	}{
		{"signal", (*Manager).ShutdownGracefully},
		{"command", (*Manager).ShutdownGracefullyWithoutNotice},
	} {
		t.Run(tc.name, func(t *testing.T) {
			log := captureServerLog(t)
			names := []string{"Slowone", "Slowtwo", "Slowthree", "Slowfour"}
			store := &slowSaveStore{delay: slowSave}
			m, sessions := shutdownSaveFixture(t, store, names...)

			// One after another the saves would need six seconds.
			tc.shutdown(m, 5*time.Second)

			for _, name := range names {
				if !store.hasSaved(name) {
					t.Errorf("%s was not saved when shutdown returned", name)
				}
				if !sessions[name].SendClosed() {
					t.Errorf("%s's session was left open", name)
				}
			}
			if count := m.world.GetPlayerCount(); count != 0 {
				t.Errorf("%d bodies left in the world", count)
			}
			if lines := timedOutPlayers(log.String()); len(lines) != 0 {
				t.Errorf("shutdown reported abandoned cleanups: %q", lines)
			}
		})
	}
}

func assertOnlyStuckLost(t *testing.T, log string, store *slowSaveStore, stuck string, others []string) {
	t.Helper()
	for _, name := range others {
		if !store.hasSaved(name) {
			t.Errorf("%s was not saved because %s was stuck", name, stuck)
		}
	}
	lines := timedOutPlayers(log)
	if len(lines) != 1 || !strings.Contains(lines[0], "level=ERROR") || !strings.Contains(lines[0], "player="+stuck) {
		t.Errorf("abandoned cleanups = %q, want one error naming %s", lines, stuck)
	}
}

func TestShutdownStuckSaveDoesNotLoseOtherPlayers(t *testing.T) {
	log := captureServerLog(t)
	others := []string{"Slowone", "Slowtwo", "Slowthree"}
	store := &slowSaveStore{delay: slowSave, stuck: "Stuck"}
	m, _ := shutdownSaveFixture(t, store, append([]string{"Stuck"}, others...)...)

	const timeout = 3 * time.Second
	start := time.Now()
	m.ShutdownGracefullyWithoutNotice(timeout)
	if elapsed := time.Since(start); elapsed < timeout || elapsed > timeout+2*time.Second {
		t.Errorf("shutdown took %s, want one overall %s deadline", elapsed, timeout)
	}
	assertOnlyStuckLost(t, log.String(), store, "Stuck", others)
}

// A command that never returns can hold its own session's editor lock, which
// stops that session's cleanup before it reaches the save.
func TestShutdownStuckEditorDoesNotLoseOtherPlayers(t *testing.T) {
	log := captureServerLog(t)
	others := []string{"Slowone", "Slowtwo", "Slowthree"}
	store := &slowSaveStore{delay: slowSave}
	m, sessions := shutdownSaveFixture(t, store, append([]string{"Stuck"}, others...)...)
	sessions["Stuck"].textEditMu.Lock()
	defer sessions["Stuck"].textEditMu.Unlock()

	m.ShutdownGracefullyWithoutNotice(3 * time.Second)
	assertOnlyStuckLost(t, log.String(), store, "Stuck", others)
}

// A player who quits just before shutdown has already left the session map,
// but their save still has to finish.
func TestShutdownWaitsForSaveAlreadyInProgress(t *testing.T) {
	store := &slowSaveStore{delay: slowSave, started: make(chan struct{}, 1)}
	m, sessions := shutdownSaveFixture(t, store, "Leaving")
	left := make(chan struct{})
	go func() {
		defer close(left)
		m.UnregisterSession(sessions["Leaving"])
	}()
	<-store.started

	m.ShutdownGracefully(5 * time.Second)
	if !store.hasSaved("Leaving") {
		t.Error("shutdown returned while a departing player's save was running")
	}
	<-left
}

// A record that cannot be built skips the save, which must not be silent.
func TestSkippedSaveIsLogged(t *testing.T) {
	for _, tc := range []struct {
		name   string
		depart func(*Manager, *Session)
		want   string
	}{
		{"cleanup", (*Manager).UnregisterSession, "DB save error"},
		{"lost link", func(m *Manager, s *Session) { m.HandleTransportDisconnect(s) }, "linkdead save error"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			log := captureServerLog(t)
			store := &slowSaveStore{}
			m, sessions := shutdownSaveFixture(t, store, "Unsavable")
			s := sessions["Unsavable"]
			item := game.NewObjectInstance(&parser.Obj{VNum: 1}, 8004)
			item.CustomData["unencodable"] = make(chan int)
			s.player.Inventory.RestoreItem(item)

			tc.depart(m, s)
			if store.hasSaved("Unsavable") {
				t.Fatal("fixture record was saved; the test needs one that cannot be built")
			}
			got := log.String()
			if !strings.Contains(got, tc.want) || !strings.Contains(got, "player=Unsavable") {
				t.Errorf("log = %q, want %q naming the player", got, tc.want)
			}
		})
	}
}
