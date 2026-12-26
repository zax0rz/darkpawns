package telnet

import (
	"bufio"
	"bytes"
	"maps"
	"net"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/zax0rz/darkpawns/pkg/game"
	"github.com/zax0rz/darkpawns/pkg/parser"
	"github.com/zax0rz/darkpawns/pkg/session"
)

// parseMSSP decodes an MSSP subnegotiation frame (IAC SB MSSP ... IAC SE)
// into its VAR/VAL pairs.
func parseMSSP(t *testing.T, data []byte) map[string]string {
	t.Helper()
	if len(data) < 5 || data[0] != IAC || data[1] != SB || data[2] != OPT_MSSP {
		t.Fatalf("MSSP frame header = %v, want IAC SB OPT_MSSP", data[:min(3, len(data))])
	}
	fields := map[string]string{}
	var name, value strings.Builder
	inValue := false
	for i := 3; i < len(data); i++ {
		b := data[i]
		switch b {
		case IAC:
			// IAC SE terminates the frame.
			if name.Len() > 0 {
				fields[name.String()] = value.String()
			}
			return fields
		case MSSP_VAR:
			if name.Len() > 0 {
				fields[name.String()] = value.String()
			}
			name.Reset()
			value.Reset()
			inValue = false
		case MSSP_VAL:
			inValue = true
		default:
			if inValue {
				value.WriteByte(b)
			} else {
				name.WriteByte(b)
			}
		}
	}
	t.Fatalf("MSSP frame not terminated: %q", data)
	return nil
}

// Check 7: sendMSSP reports CREATED from the site's history source and
// the standard field set, with world-shape counts computed from the
// loaded test world and PLAYERS counting mortal-visible playing
// characters rather than raw sessions.
func TestSendMSSP(t *testing.T) {
	pw := &parser.World{
		Zones: []parser.Zone{{Number: 1, Name: "Zone One"}, {Number: 2, Name: "Zone Two"}},
		Rooms: []parser.Room{{VNum: 100}, {VNum: 101}, {VNum: 102}},
		Mobs:  []parser.Mob{{VNum: 100}},
		Objs:  []parser.Obj{{VNum: 100}, {VNum: 101}},
	}
	world, err := game.NewWorld(pw)
	if err != nil {
		t.Fatalf("NewWorld: %v", err)
	}
	world.HelpTable = make([]game.HelpEntry, 4)

	visible := game.NewCharacterWithStats(0, "Visible", game.ClassWarrior, game.RaceHuman, 0,
		game.CharStats{Str: 10, Int: 10, Wis: 10, Dex: 10, Con: 10, Cha: 10})
	visible.Level = 5
	if err := world.AddPlayer(visible); err != nil {
		t.Fatalf("AddPlayer visible: %v", err)
	}
	hidden := game.NewCharacterWithStats(0, "Hidden", game.ClassWarrior, game.RaceHuman, 0,
		game.CharStats{Str: 10, Int: 10, Wis: 10, Dex: 10, Con: 10, Cha: 10})
	hidden.Level = game.LVL_IMPL
	hidden.InvisLevel = game.LVL_IMPL
	if err := world.AddPlayer(hidden); err != nil {
		t.Fatalf("AddPlayer hidden: %v", err)
	}

	manager := session.NewManager(world, listenerEntryDatabase(t))

	run := func(t *testing.T) map[string]string {
		client, server := net.Pipe()
		defer func() { _ = client.Close() }()
		defer func() { _ = server.Close() }()
		tc := &telnetConn{
			Conn:    server,
			br:      bufio.NewReader(server),
			wmu:     make(chan struct{}, 1),
			manager: manager,
		}
		var mu sync.Mutex
		var buf bytes.Buffer
		go func() {
			tmp := make([]byte, 4096)
			for {
				n, err := client.Read(tmp)
				if n > 0 {
					mu.Lock()
					buf.Write(tmp[:n])
					mu.Unlock()
				}
				if err != nil {
					return
				}
			}
		}()
		tc.sendMSSP()
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			mu.Lock()
			ready := bytes.Contains(buf.Bytes(), []byte{IAC, SE})
			mu.Unlock()
			if ready {
				break
			}
			time.Sleep(5 * time.Millisecond)
		}
		mu.Lock()
		defer mu.Unlock()
		return parseMSSP(t, buf.Bytes())
	}

	wantCommon := map[string]string{
		"NAME":          "Dark Pawns",
		"PLAYERS":       "1", // only the visible mortal; wizinvis immortal hidden, no sessions exist
		"CREATED":       "1994",
		"DESCRIPTION":   "Dark Pawns is a dark-fantasy MUD first opened in September 1994, faithfully restored in Go from the surviving CircleMUD 3.0 C source and world files.",
		"GENRE":         "Fantasy",
		"GAMEPLAY":      "Hack and Slash",
		"STATUS":        "Live",
		"CRAWL DELAY":   "-1",
		"CHARSET":       "ISO-8859-1",
		"AREAS":         "2",
		"ROOMS":         "3",
		"MOBILES":       "1",
		"OBJECTS":       "2",
		"HELPFILES":     "4",
		"LEVELS":        strconv.Itoa(game.LVL_IMPL),
		"CLASSES":       strconv.Itoa(len(game.ClassNames)),
		"RACES":         strconv.Itoa(len(game.RaceNames)),
		"UTF-8":         "0",
		"MSDP":          "0",
		"MXP":           "0",
		"MSP":           "0",
		"PAY TO PLAY":   "0",
		"PAY FOR PERKS": "0",
	}

	t.Cleanup(func() { msspIdentity.Store(nil) })
	check := func(t *testing.T, fields, want map[string]string) {
		t.Helper()
		for name, value := range want {
			if got := fields[name]; got != value {
				t.Errorf("MSSP %s = %q, want %q", name, got, value)
			}
		}
	}
	operatorFields := []string{"WEBSITE", "CONTACT", "DISCORD", "ICON", "LOCATION"}
	checkAbsent := func(t *testing.T, fields map[string]string, names ...string) {
		t.Helper()
		for _, name := range names {
			if got, ok := fields[name]; ok {
				t.Errorf("MSSP %s = %q, want the field omitted", name, got)
			}
		}
	}

	// A self-hosted server that configured nothing must not describe itself
	// with the official server's details. PORT is absent because no listener
	// runs here; TestMSSPAdvertisesTLSPort covers the bound port.
	t.Run("unconfigured", func(t *testing.T) {
		msspIdentity.Store(nil)
		fields := run(t)
		check(t, fields, wantCommon)
		checkAbsent(t, fields, append(operatorFields, "PORT")...)
		for name, value := range fields {
			if strings.Contains(value, "@") || strings.Contains(value, "darkpawns.org") {
				t.Errorf("unconfigured MSSP %s = %q names the official server", name, value)
			}
		}
	})

	t.Run("configured", func(t *testing.T) {
		SetMSSPIdentity(MSSPIdentity{
			Name:        "Example Pawns",
			Description: "An example world.",
			Website:     "https://mud.example.invalid",
			Contact:     "admin@example.invalid",
			Discord:     "https://discord.example.invalid/invite",
			Icon:        "https://mud.example.invalid/icon.png",
			Location:    "Canada",
		})
		want := maps.Clone(wantCommon)
		maps.Copy(want, map[string]string{
			"NAME":        "Example Pawns",
			"DESCRIPTION": "An example world.",
			"WEBSITE":     "https://mud.example.invalid",
			"CONTACT":     "admin@example.invalid",
			"DISCORD":     "https://discord.example.invalid/invite",
			"ICON":        "https://mud.example.invalid/icon.png",
			"LOCATION":    "Canada",
		})
		check(t, run(t), want)
	})

	// The standalone server reads these from its environment unvalidated, so a
	// value that would forge a field or end the frame is dropped here.
	t.Run("frame-breaking values are dropped", func(t *testing.T) {
		SetMSSPIdentity(MSSPIdentity{
			Name:     "Forged\x01PLAYERS\x02999",
			Contact:  "a\xff\xf0b",
			Location: "Canada",
		})
		fields := run(t)
		check(t, fields, wantCommon)
		check(t, fields, map[string]string{"LOCATION": "Canada"})
		checkAbsent(t, fields, "CONTACT")
	})

	t.Run("legacy relay environment does not change MSSP", func(t *testing.T) {
		msspIdentity.Store(nil)
		t.Setenv("GRAPEVINE_MODE", "full")
		t.Setenv("GRAPEVINE_URL", "wss://legacy.invalid/socket")
		t.Setenv("GRAPEVINE_CLIENT_ID", "legacy-client")
		t.Setenv("GRAPEVINE_CLIENT_SECRET", "legacy-secret")
		fields := run(t)
		check(t, fields, wantCommon)
		checkAbsent(t, fields, "INTERMUD")
	})
}
