package observer

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"

	"github.com/zax0rz/darkpawns/pkg/observer/wire"
)

type Grant struct {
	Hash    string
	Expires time.Time
	Players map[string]int
	Rights  wire.Rights
}
type grants map[string]Grant

type identity struct {
	name string
	id   int
}

// Reload builds the index off the game loop. Producers check a single
// immutable entry even when many spectators share one character.
type permissions struct {
	tokens  grants
	enabled map[identity]window
	serial  uint64
}

// One uninterrupted interval of permission to produce events. Preserve it
// across ordinary directory reloads and overlapping grants, but never reuse it
// after a lapse, even for a source whose first packet is still in the queue.
type window struct {
	until  time.Time
	serial uint64
}

func (h *Hub) install(g grants) {
	prev := h.access.Load()
	now := time.Now()
	p := &permissions{tokens: g, enabled: make(map[identity]window), serial: 1}
	if prev != nil {
		p.serial = prev.serial + 1
	}
	for _, grant := range g {
		if !grant.Rights.Live && !grant.Rights.History {
			continue
		}
		for name, id := range grant.Players {
			k := identity{name, id}
			if p.enabled[k].until.Before(grant.Expires) {
				v := window{until: grant.Expires, serial: p.serial}
				if prev != nil && now.Before(prev.enabled[k].until) {
					v.serial = prev.enabled[k].serial
				}
				p.enabled[k] = v
			}
		}
	}
	h.access.Store(p)
}

func Digest(secret string) string {
	d := sha256.Sum256([]byte(secret))
	return hex.EncodeToString(d[:])
}

var namePattern = regexp.MustCompile("^[a-zA-Z]{2,24}$")

func (g Grant) Validate() error {
	if b, err := hex.DecodeString(g.Hash); err != nil || len(b) != 32 || g.Expires.IsZero() || len(g.Players) == 0 {
		return errors.New("invalid grant")
	}
	for name, id := range g.Players {
		if !namePattern.MatchString(name) || id <= 0 {
			return errors.New("expected mortal name and positive player ID")
		}
	}
	return nil
}

// OpenToOthers reports whether the mode bits let another account in. Windows has
// none: Go reports 0777 for every folder and 0666 or 0444 for every file. Access
// there comes from the rules the folder inherits, which this does not check.
func OpenToOthers(info os.FileInfo) bool {
	return runtime.GOOS != "windows" && info.Mode().Perm()&0o077 != 0
}

func readGrants(dir string) (grants, error) {
	info, err := os.Stat(dir)
	if err != nil || !info.IsDir() || OpenToOthers(info) {
		return nil, errors.New("observer requires a private grants directory (0700)")
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	result := grants{}
	for _, e := range entries {
		if !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		fi, err := e.Info()
		if err != nil || !fi.Mode().IsRegular() || fi.Size() > 65536 || OpenToOthers(fi) {
			return nil, errors.New("invalid observer grant file or permissions (0600 required)")
		}
		data, err := os.ReadFile(filepath.Join(dir, e.Name()))
		var g Grant
		if err != nil || json.Unmarshal(data, &g) != nil || g.Validate() != nil {
			return nil, errors.New("invalid observer grant file")
		}
		if _, ok := result[g.Hash]; ok {
			return nil, errors.New("duplicate observer grant")
		}
		result[g.Hash] = g
	}
	return result, nil
}

func (g Grant) allows(name string, id int) bool {
	return id > 0 && g.Players[name] == id && time.Now().Before(g.Expires)
}
