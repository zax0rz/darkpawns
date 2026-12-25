// Package replay stores append-only per-perspective histories. It has no
// dependency on a window system, credential manager or game runtime.
package replay

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/zax0rz/darkpawns/pkg/observer/wire"
	_ "modernc.org/sqlite"
)

type Track struct {
	Key, Origin, Run, ID, Name, Build, Format string
	First, Last, Updated, StartTick, EndTick  int64
	Ended, Favorite, Partial, Incomplete      bool
	HP, MaxHP                                 int
}

func (t Track) Identity() string {
	hash := sha256.Sum256([]byte(strings.Join([]string{t.Origin, t.Run, t.ID, t.Name}, "\x00")))
	return hex.EncodeToString(hash[:16])
}

type Store struct {
	db    *sql.DB
	limit int64
	bytes int64
}

func Open(path string) (*Store, error) { return openContext(context.Background(), path) }

// OpenMemory opens a small library that is gone once it is closed.
func OpenMemory(ctx context.Context) (*Store, error) { return openContext(ctx, ":memory:") }

func openContext(ctx context.Context, path string) (*Store, error) {
	limit := int64(2_000_000)
	bytes := int64(2 << 30)
	if path == ":memory:" {
		limit = 4096
		bytes = 1 << 20
	} else {
		absolute, err := filepath.Abs(path)
		if err != nil {
			return nil, err
		}
		path = absolute
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			return nil, err
		}
		f, err := os.OpenFile(filepath.Clean(path), os.O_CREATE|os.O_RDWR, 0o600)
		if err != nil {
			return nil, err
		}
		if err = f.Close(); err != nil {
			return nil, err
		}
		// Encode path punctuation separately from driver options. SQLite
		// treats file:///C:/... as an absolute Windows drive path.
		name := filepath.ToSlash(path)
		if !strings.HasPrefix(name, "/") {
			name = "/" + name
		}
		path = (&url.URL{Scheme: "file", Path: name}).String()
	}
	// These are connection settings, not schema properties. A replacement
	// handle must cascade deletion to events, notes and the FTS index too.
	const options = "?_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)&_pragma=secure_delete(1)&_pragma=temp_store(MEMORY)&_pragma=cache_size(-16000)"
	db, err := sql.Open("sqlite", path+options)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	s := &Store{db: db, limit: limit, bytes: bytes}
	if err = s.migrate(ctx); err != nil {
		return nil, errors.Join(err, db.Close())
	}
	return s, nil
}
func (s *Store) Close() error { return s.db.Close() }
func (s *Store) migrate(ctx context.Context) error {
	var version int
	if err := s.db.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); err != nil {
		return err
	}
	if version > 3 {
		return errors.New("this library needs a newer Observer")
	}
	if _, err := s.db.ExecContext(ctx, "PRAGMA journal_mode=WAL"); err != nil {
		return err
	}
	if version == 3 {
		return nil
	}
	if version < 2 {
		if _, err := s.db.ExecContext(ctx, `
 BEGIN;
 CREATE TABLE IF NOT EXISTS tracks(k TEXT PRIMARY KEY, meta BLOB NOT NULL, fav INTEGER DEFAULT 0, touched INTEGER);
 CREATE TABLE IF NOT EXISTS events(row INTEGER PRIMARY KEY, k TEXT REFERENCES tracks ON DELETE CASCADE, id INTEGER, tick INTEGER, at INTEGER, kind TEXT, category TEXT, barrier INTEGER, vital INTEGER, hp INTEGER, maximum INTEGER, flag TEXT, data BLOB, UNIQUE(k,id));
 CREATE INDEX IF NOT EXISTS clock ON events(k,tick,id);
 CREATE INDEX IF NOT EXISTS wall ON events(k,at,id);
 CREATE INDEX IF NOT EXISTS states ON events(k,id) WHERE barrier=1;
 CREATE INDEX IF NOT EXISTS vitals ON events(k,id) WHERE vital=1;
 CREATE INDEX IF NOT EXISTS steps ON events(k,kind,id);
 CREATE INDEX IF NOT EXISTS categories ON events(k,category,id);
 CREATE TABLE IF NOT EXISTS marks(k TEXT,id INTEGER,note TEXT,PRIMARY KEY(k,id),FOREIGN KEY(k,id) REFERENCES events(k,id) ON DELETE CASCADE);
 CREATE VIRTUAL TABLE IF NOT EXISTS words USING fts5(body,scope);
 CREATE TRIGGER IF NOT EXISTS cleanup AFTER DELETE ON events BEGIN DELETE FROM words WHERE rowid=old.row; END;
 ALTER TABLE tracks ADD COLUMN stored INTEGER NOT NULL DEFAULT 0;
 UPDATE tracks SET stored=coalesce((SELECT sum(length(data)) FROM events WHERE events.k=tracks.k),0);
 CREATE TRIGGER measure_deleted AFTER DELETE ON events BEGIN UPDATE tracks SET stored=stored-length(old.data) WHERE k=old.k; END;
 INSERT INTO words(words,rank) VALUES('secure-delete',1);
 PRAGMA user_version=2;
 COMMIT;`); err != nil {
			return err
		}
	}
	// Earlier review builds could lose foreign_keys on connection reset.
	// Only repair orphaned children. Deleting an event also invokes cleanup.
	_, err := s.db.ExecContext(ctx, `
 BEGIN;
 DELETE FROM events WHERE NOT EXISTS (SELECT 1 FROM tracks WHERE tracks.k=events.k);
 DELETE FROM marks WHERE NOT EXISTS (SELECT 1 FROM events WHERE events.k=marks.k AND events.id=marks.id);
 PRAGMA user_version=3;
 COMMIT;`)
	return err
}

func (s *Store) Prune(ctx context.Context, days int) error {
	if days < 1 || days > 3650 {
		return errors.New("choose 1 to 3650 days")
	}
	_, err := s.db.ExecContext(ctx, "DELETE FROM tracks WHERE touched<?", time.Now().AddDate(0, 0, -days).Unix())
	if err == nil {
		_, err = s.db.ExecContext(ctx, "PRAGMA wal_checkpoint(TRUNCATE)")
	}
	return err
}

func (s *Store) Remove(ctx context.Context, key string) error {
	_, err := s.db.ExecContext(ctx, "DELETE FROM tracks WHERE k=?", key)
	if err == nil {
		_, err = s.db.ExecContext(ctx, "PRAGMA wal_checkpoint(TRUNCATE)")
	}
	return err
}

// A viewer outage is local metadata anchored to the last durable event.
// It never consumes a server ID, and a successful resume need not mean loss.
func (s *Store) interrupt(ctx context.Context, key string, id int64) error {
	_, err := s.db.ExecContext(ctx, `UPDATE events SET flag=CASE WHEN flag='' THEN 'Viewer interrupted after this event' ELSE flag||' · Viewer interrupted after this event' END WHERE k=? AND id=? AND instr(flag,'Viewer interrupted')=0`, key, id)
	return err
}

// Began is when a track's first kept event happened, in Unix milliseconds.
func (s *Store) Began(ctx context.Context, key string) (int64, error) {
	var at int64
	err := s.db.QueryRowContext(ctx, "SELECT at FROM events WHERE k=? ORDER BY id LIMIT 1", key).Scan(&at)
	return at, err
}

func (s *Store) SetFavorite(ctx context.Context, key string, on bool) error {
	_, err := s.db.ExecContext(ctx, "UPDATE tracks SET fav=? WHERE k=?", on, key)
	return err
}

func (s *Store) Bookmark(ctx context.Context, key string, id int64, note string, remove bool) error {
	if len(note) > 4096 {
		return errors.New("note exceeds 4096 bytes")
	}
	if remove {
		_, err := s.db.ExecContext(ctx, "DELETE FROM marks WHERE k=? AND id=?", key, id)
		return err
	}
	_, err := s.db.ExecContext(ctx, "INSERT OR REPLACE INTO marks VALUES(?,?,?)", key, id, note)
	return err
}

func (s *Store) List(ctx context.Context) ([]Track, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT meta,fav FROM tracks ORDER BY fav DESC,touched DESC,k")
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []Track{}
	for rows.Next() {
		var t Track
		var data []byte
		var fav bool
		if err = rows.Scan(&data, &fav); err != nil {
			return nil, err
		}
		if err = json.Unmarshal(data, &t); err != nil {
			return nil, err
		}
		t.Favorite = fav
		out = append(out, t)
	}
	return out, rows.Err()
}

type reader interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}

func find(ctx context.Context, db reader, key string) (Track, error) {
	var t Track
	var data []byte
	var fav bool
	err := db.QueryRowContext(ctx, "SELECT meta,fav FROM tracks WHERE k=?", key).Scan(&data, &fav)
	if err == nil {
		err = json.Unmarshal(data, &t)
		t.Favorite = fav
	}
	return t, err
}
func (s *Store) Get(ctx context.Context, key string) (Track, error) { return find(ctx, s.db, key) }

func category(e *wire.Event) string {
	switch e.Kind {
	case "received", "executed", "pager", "automation":
		return "command"
	case "round", "damage", "automatic":
		return "combat"
	case "decision":
		return "decision"
	case "output", "prompt", "snapshot", "tick", "omitted":
	default:
		return "lifecycle"
	}
	line := strings.ToLower(wire.Plain(e.Text))
	for _, word := range []string{" hit ", " scratch", " miss", "flee", "fight", "wound", "slash", "is dead", "escape", "attack"} {
		if strings.Contains(line, word) {
			return "combat"
		}
	}
	for _, word := range []string{"experience", "level", "practice", " gain "} {
		if strings.Contains(line, word) {
			return "progression"
		}
	}
	for _, word := range []string{"you get", "you buy", "you drop", "you wear", "you wield", "you receive", "you take", "gold coin"} {
		if strings.Contains(line, word) {
			return "loot"
		}
	}
	for _, word := range []string{"exits:", "arrives", "leaves", "you go"} {
		if strings.Contains(line, word) {
			return "travel"
		}
	}
	return e.Kind
}

func terminal(k string) bool {
	switch k {
	case "death", "logout", "forced rent", "link-dead", "revoked", "disconnected", "end":
		return true
	}
	return false
}

// Append is atomic, ignores retries and records lost ranges at their right
// edge. A discontinuity invalidates the old sheet before applying this event.
func (s *Store) Append(ctx context.Context, t Track, events []wire.Event) (Track, error) {
	if len(events) > 1024 {
		return t, errors.New("batch too large")
	}
	t.Key = t.Identity()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return t, err
	}
	defer rollback(tx)
	previous, err := find(ctx, tx, t.Key)
	if err == nil {
		if len(events) == 0 && previous.Ended == t.Ended && previous.Incomplete == t.Incomplete {
			return previous, nil
		}
		previous.Ended = t.Ended || previous.Ended
		previous.Incomplete = t.Incomplete
		previous.Partial = t.Partial || previous.Partial
		t = previous
	} else if errors.Is(err, sql.ErrNoRows) {
		if len(events) == 0 {
			return t, nil
		}
		if _, err = tx.ExecContext(ctx, "INSERT INTO tracks(k,meta) VALUES(?,?)", t.Key, []byte("{}")); err != nil {
			return t, err
		}
	} else {
		return t, err
	}
	// Both prepared statements close with the transaction.
	insert, err := tx.PrepareContext(ctx, "INSERT INTO events(k,id,tick,at,kind,category,barrier,vital,hp,maximum,flag,data) VALUES(?,?,?,?,?,?,?,?,?,?,?,?)")
	if err != nil {
		return t, err
	}
	defer func() { _ = insert.Close() }()
	index, err := tx.PrepareContext(ctx, "INSERT INTO words(rowid,body,scope) VALUES(?,?,?)")
	if err != nil {
		return t, err
	}
	defer func() { _ = index.Close() }()
	var added int64
	for i := range events {
		e := &events[i]
		if e.ID < 1 || e.ID > 9e15 || e.Tick < 0 || e.Tick > 9e15 || e.At < 0 || e.At > 253402300799999 {
			return t, errors.New("invalid event coordinates")
		}
		if e.ID <= t.Last {
			// A resumed import cannot silently splice a different prefix
			// onto existing bookmarks. Live snapshots and events may share
			// an ID, so check only immutable local evidence.
			if t.Origin == "Local file" && e.ID >= t.First {
				var prior []byte
				raw, encodeErr := json.Marshal(e)
				if encodeErr != nil || tx.QueryRowContext(ctx, "SELECT data FROM events WHERE k=? AND id=?", t.Key, e.ID).Scan(&prior) != nil || !bytes.Equal(raw, prior) {
					return t, errors.New("recording changed before the resume point. Keep the original file and import an unchanged prefix")
				}
			}
			continue
		}
		data, err := json.Marshal(e)
		if err != nil || len(data) > 128<<10 {
			return t, errors.New("invalid or oversized event")
		}
		added += int64(len(data))
		flag := ""
		gap := e.ID != t.Last+1 || e.Kind == "gap"
		if gap {
			flag = fmt.Sprintf("Gap before #%d", e.ID)
			if e.Kind == "snapshot" && t.Last == 0 {
				flag = "Live snapshot · earlier history unavailable"
			}
			t.Partial = true
		} else if t.Last != 0 {
			switch {
			case e.At > 0 && e.At < t.Updated || e.Tick < t.EndTick:
				flag = "Clock reset"
			case e.Tick-t.EndTick >= 60_000_000:
				flag = fmt.Sprintf("Idle · %s", time.Duration((e.Tick-t.EndTick)/1e6)*time.Second)
			}
		}
		reset := gap || terminal(e.Kind) || e.Kind == "login" || e.Kind == "reconnect"
		if reset {
			t.HP, t.MaxHP = 0, 0
		}
		v := e.Vitals
		if e.State != nil {
			v = e.State.Vitals
			t.HP, t.MaxHP = 0, 0
		}
		if v != nil {
			t.HP, t.MaxHP = v.HP, v.MaxHP
		}
		tick := max(e.Tick, t.EndTick)
		if t.First == 0 {
			t.First = e.ID
			t.StartTick = tick
		}
		t.Last = e.ID
		t.EndTick = tick
		if e.At > 0 {
			t.Updated = e.At
		}
		result, err := insert.ExecContext(ctx, t.Key, e.ID, tick, e.At, e.Kind, category(e), reset || e.State != nil, v != nil, t.HP, t.MaxHP, flag, data)
		if err != nil {
			return t, err
		}
		if e.Text != "" {
			row, err := result.LastInsertId()
			if err != nil {
				return t, err
			}
			if _, err = index.ExecContext(ctx, row, wire.Plain(e.Text), t.Key); err != nil {
				return t, err
			}
		}
	}
	var stored int64
	if err = tx.QueryRowContext(ctx, "UPDATE tracks SET stored=stored+? WHERE k=? RETURNING stored", added, t.Key).Scan(&stored); err != nil {
		return t, err
	}
	if t.Last-t.First >= s.limit || stored > s.bytes {
		if _, err = tx.ExecContext(ctx, "DELETE FROM events WHERE k=? AND id<=?", t.Key, t.Last-s.limit); err != nil {
			return t, err
		}
		if stored > s.bytes {
			// Evict in chunks, leaving headroom for the next batch. Keep at
			// least the last event. Content is measured before SQLite/FTS overhead.
			for stored > s.bytes*7/8 {
				if _, err = tx.ExecContext(ctx, "DELETE FROM events WHERE row IN (SELECT row FROM events WHERE k=? AND id<? ORDER BY id LIMIT 64)", t.Key, t.Last); err != nil {
					return t, err
				}
				before := stored
				if err = tx.QueryRowContext(ctx, "SELECT stored FROM tracks WHERE k=?", t.Key).Scan(&stored); err != nil {
					return t, err
				}
				if stored >= before {
					break
				}
			}
		}
		if err = tx.QueryRowContext(ctx, "SELECT min(id),min(tick) FROM events WHERE k=?", t.Key).Scan(&t.First, &t.StartTick); err != nil {
			return t, err
		}
		t.Partial = true
		if _, err = tx.ExecContext(ctx, "UPDATE events SET flag='Start of retained history',barrier=1 WHERE k=? AND id=? AND flag=''", t.Key, t.First); err != nil {
			return t, err
		}
	}
	data, err := json.Marshal(t)
	if err != nil {
		return t, err
	}
	if _, err = tx.ExecContext(ctx, "UPDATE tracks SET meta=?,touched=CASE WHEN ? > 0 THEN ? ELSE touched END WHERE k=?", data, added, time.Now().Unix(), t.Key); err != nil {
		return t, err
	}
	return t, tx.Commit()
}

// Either Rollback releases a read/failed write or Commit already ended it.
func rollback(tx *sql.Tx) { _ = tx.Rollback() }
