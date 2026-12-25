package replay

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"
	"unicode"

	"github.com/zax0rz/darkpawns/pkg/observer/wire"
)

type Cursor struct {
	Key  string
	ID   int64
	Mode string // next, previous, command+, command-, round+, round-, time, since, tick
	Fold bool   // show a harness's rounds of checks as one line each
}
type Line struct {
	Event                wire.Event
	Flag, Category, Note string
	Marked               bool
	Clock                int64
	From                 int64 // first event this line stands for
}
type View struct {
	Track                                  Track
	Lines                                  []Line
	ID, Clock, NextTick, StateID, VitalsID int64
	Sheet                                  *wire.Sheet
	Decision                               *wire.Decision
	Peers                                  []Peer
}
type (
	Peer struct {
		Key, Name string
		ID        int64
		HP, MaxHP int
	}
	Point struct {
		ID, Tick  int64
		HP, MaxHP int
		Kind      string
	}
	Filter struct {
		Key, Text, Category, Name string
		From, Until               int64
		Bookmarks                 bool
		Before                    int64
	}
	Hit struct {
		ID, At, Row                         int64
		Kind, Text, Note, Key, Name, Origin string
	}
)

const lineQuery = "SELECT e.data,e.flag,e.category,e.tick,m.note FROM events e LEFT JOIN marks m ON m.k=e.k AND m.id=e.id WHERE e.k=? AND e.id<=? ORDER BY e.id DESC LIMIT ?"

func decode(data []byte) (wire.Event, error) {
	var e wire.Event
	err := json.Unmarshal(data, &e)
	return e, err
}

func seek(ctx context.Context, r reader, t Track, c Cursor) (int64, error) {
	id := c.ID
	if c.Fold && strings.HasPrefix(c.Mode, "command") {
		return seekChoice(ctx, r, t.Key, id, c.Mode == "command+")
	}
	var q string
	switch c.Mode {
	case "time":
		q = "SELECT id FROM events WHERE k=? AND at<=? AND at>0 ORDER BY at DESC,id DESC LIMIT 1"
	case "since": // the first event a moment led to
		q = "SELECT id FROM events WHERE k=? AND at>=? ORDER BY at,id LIMIT 1"
	case "tick":
		q = "SELECT id FROM events WHERE k=? AND tick<=? ORDER BY tick DESC,id DESC LIMIT 1"
	case "next", "previous", "command+", "command-", "round+", "round-":
		cond := ""
		if strings.HasPrefix(c.Mode, "command") {
			cond = " AND kind IN ('executed','automation')"
		}
		if strings.HasPrefix(c.Mode, "round") {
			cond = " AND kind='round'"
		}
		if c.Mode == "previous" || strings.HasSuffix(c.Mode, "-") {
			q = "SELECT id FROM events WHERE k=? AND id<?" + cond + " ORDER BY id DESC LIMIT 1"
		} else {
			q = "SELECT id FROM events WHERE k=? AND id>?" + cond + " ORDER BY id LIMIT 1"
		}
	case "", "id", "closest":
		if id == 0 {
			return t.Last, nil
		}
		q = "SELECT id FROM events WHERE k=? AND id=?"
		if c.Mode == "closest" {
			q = "SELECT id FROM events WHERE k=? AND id<=? ORDER BY id DESC LIMIT 1"
		}
	default:
		return 0, errors.New("unknown seek mode")
	}
	err := r.QueryRowContext(ctx, q, t.Key, id).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		if c.Mode == "" || c.Mode == "id" {
			return 0, errors.New("event not present in retained history")
		}
		if c.Mode == "time" || c.Mode == "tick" || id < t.First {
			return 0, errors.New("before retained history")
		}
		return 0, errors.New("no matching event in that direction")
	}
	return id, err
}

// StateAt reads only the last complete sheet or invalidation barrier, then
// the last subsequent vitality sample. No query can see a future event.
func stateAt(ctx context.Context, r reader, key string, id int64) (*wire.Sheet, int64, int64, error) {
	var data []byte
	var base, delta wire.Event
	err := r.QueryRowContext(ctx, "SELECT data FROM events WHERE k=? AND id<=? AND barrier=1 ORDER BY id DESC LIMIT 1", key, id).Scan(&data)
	if err == nil {
		err = json.Unmarshal(data, &base)
	}
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, 0, 0, err
	}
	sheet := base.State
	var full, vital int64
	if sheet != nil {
		full = base.ID
		if base.SheetID > 0 && base.SheetID <= base.ID {
			full = base.SheetID
		}
		if sheet.Vitals != nil {
			vital = base.ID
		}
	}
	err = r.QueryRowContext(ctx, "SELECT data FROM events WHERE k=? AND id<=? AND id>=? AND vital=1 ORDER BY id DESC LIMIT 1", key, id, base.ID).Scan(&data)
	if err == nil {
		if err = json.Unmarshal(data, &delta); err != nil {
			return nil, 0, 0, err
		}
		if delta.Vitals != nil {
			if sheet == nil {
				sheet = &wire.Sheet{}
			}
			sheet.Vitals = delta.Vitals
			vital = delta.ID
		}
	} else if !errors.Is(err, sql.ErrNoRows) {
		return nil, 0, 0, err
	}
	return sheet, full, vital, nil
}

func (s *Store) View(ctx context.Context, c Cursor) (View, error) {
	var v View
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return v, err
	}
	defer rollback(tx)
	t, err := find(ctx, tx, c.Key)
	if err != nil {
		return v, err
	}
	v.Track = t
	v.ID, err = seek(ctx, tx, t, c)
	if err != nil {
		return v, err
	}
	limit := pageLines
	if c.Fold {
		limit = foldedScan
	}
	rows, err := tx.QueryContext(ctx, lineQuery, c.Key, v.ID, limit)
	if err != nil {
		return v, err
	}
	defer func() { _ = rows.Close() }()
	bytes := 0
	for rows.Next() {
		var l Line
		var data []byte
		var note sql.NullString
		if err = rows.Scan(&data, &l.Flag, &l.Category, &l.Clock, &note); err != nil {
			return v, err
		}
		if err = json.Unmarshal(data, &l.Event); err != nil {
			return v, err
		}
		if len(v.Lines) == 0 {
			v.Clock = l.Clock
			v.Decision = l.Event.Decision
		}
		l.Event.State = nil
		l.Event.Decision = nil
		l.Note = note.String
		l.Marked = note.Valid
		l.From = l.Event.ID
		v.Lines = append(v.Lines, l)
		bytes += len(l.Event.Text)
		if bytes >= 192<<10 {
			break
		}
	}
	if err = rows.Err(); err != nil {
		return v, err
	}
	if err = rows.Close(); err != nil {
		return v, err
	}
	if c.Mode == "tick" {
		// Keep the shared clock even when this perspective's latest event
		// precedes it. Switching back must not walk the party into the past.
		v.Clock = c.ID
	}
	for i, j := 0, len(v.Lines)-1; i < j; i, j = i+1, j-1 {
		v.Lines[i], v.Lines[j] = v.Lines[j], v.Lines[i]
	}
	if c.Fold {
		next, err := commandsAfter(ctx, tx, c.Key, v.ID)
		if err != nil {
			return v, err
		}
		v.Lines = fold(v.Lines, len(v.Lines) > 0 && v.Lines[0].Event.ID > t.First, next)
		v.Lines = v.Lines[max(0, len(v.Lines)-pageLines):]
	}
	if v.ID < t.Last {
		err = tx.QueryRowContext(ctx, "SELECT tick FROM events WHERE k=? AND id>? ORDER BY id LIMIT 1", c.Key, v.ID).Scan(&v.NextTick)
		if err != nil {
			return v, err
		}
	}
	v.Sheet, v.StateID, v.VitalsID, err = stateAt(ctx, tx, c.Key, v.ID)
	if err != nil {
		return v, err
	}
	// The roster carries current HP. A cursor response must never return
	// those future values as the historical character's HP.
	v.Track.HP, v.Track.MaxHP = 0, 0
	if v.Sheet != nil && v.Sheet.Vitals != nil {
		v.Track.HP, v.Track.MaxHP = v.Sheet.Vitals.HP, v.Sheet.Vitals.MaxHP
	}
	if v.Sheet != nil && v.Sheet.Party != "" && v.Clock > 0 {
		if err = party(ctx, tx, &v); err != nil {
			return v, err
		}
	}
	return v, nil
}

func party(ctx context.Context, tx *sql.Tx, v *View) error {
	rows, err := tx.QueryContext(ctx, "SELECT meta FROM tracks WHERE k<>? AND json_extract(CAST(meta AS TEXT),'$.Run')=? AND json_extract(CAST(meta AS TEXT),'$.Origin')=? ORDER BY k", v.Track.Key, v.Track.Run, v.Track.Origin)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	var others []Track
	for rows.Next() {
		var b []byte
		var t Track
		if err = rows.Scan(&b); err != nil {
			return err
		}
		if err = json.Unmarshal(b, &t); err != nil {
			return err
		}
		others = append(others, t)
	}
	if err = rows.Err(); err != nil {
		return err
	}
	for i := range others {
		t := &others[i]
		if t.StartTick > v.Clock || t.Ended && t.EndTick < v.Clock {
			continue
		}
		id, err := seek(ctx, tx, *t, Cursor{Mode: "tick", ID: v.Clock})
		if err != nil {
			return err
		}
		sheet, _, _, err := stateAt(ctx, tx, t.Key, id)
		if err != nil {
			return err
		}
		if sheet == nil || sheet.Party != v.Sheet.Party {
			continue
		}
		p := Peer{Key: t.Key, Name: t.Name, ID: id}
		if sheet.Vitals != nil {
			p.HP = sheet.Vitals.HP
			p.MaxHP = sheet.Vitals.MaxHP
		}
		v.Peers = append(v.Peers, p)
	}
	return nil
}

// Trace performs at most 180 indexed samples even on a multi-day recording.
func (s *Store) Trace(ctx context.Context, key string) ([]Point, error) {
	t, err := s.Get(ctx, key)
	if err != nil {
		return nil, err
	}
	count := min(int64(180), t.Last-t.First+1)
	q := `WITH RECURSIVE bins(n) AS (SELECT 0 UNION ALL SELECT n+1 FROM bins WHERE n+1<?)
 SELECT DISTINCT id,tick,hp,maximum,kind FROM bins JOIN events e ON e.row=(SELECT row FROM events WHERE k=? AND id<=?+n*?/? ORDER BY id DESC LIMIT 1) ORDER BY id`
	rows, err := s.db.QueryContext(ctx, q, count, key, t.First, t.Last-t.First, max(int64(1), count-1))
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	result := []Point{}
	for rows.Next() {
		var p Point
		if err = rows.Scan(&p.ID, &p.Tick, &p.HP, &p.MaxHP, &p.Kind); err != nil {
			return nil, err
		}
		result = append(result, p)
	}
	return result, rows.Err()
}

func (s *Store) Search(ctx context.Context, f Filter) ([]Hit, error) {
	if len(f.Text) > 256 {
		return nil, errors.New("search is limited to 256 bytes")
	}
	// Empty key searches the local, permitted library across recordings.
	// Local row numbers paginate that result only. A moment link always
	// contains the stable perspective key and server event ID.
	var args []any
	phrase := strings.TrimSpace(f.Text)
	payload := "e.data"
	if phrase != "" {
		// Let FTS find the matching passage even for accents, punctuation
		// and runs of whitespace that differ from the query.
		payload = "snippet(words,0,'','','…',32)"
	}
	query := "SELECT e.row,e.k,e.id,e.at,e.kind," + payload + ",coalesce(m.note,''),json_extract(CAST(t.meta AS TEXT),'$.Name'),json_extract(CAST(t.meta AS TEXT),'$.Origin') FROM "
	if phrase != "" {
		// Drive the query in reverse FTS row order. Append accepts only
		// increasing IDs within a track, so this also returns the newest
		// matching IDs in that track without sorting an entire day of hits.
		query += "words CROSS JOIN events e ON e.row=words.rowid"
	} else {
		query += "events e"
	}
	query += " JOIN tracks t ON t.k=e.k LEFT JOIN marks m ON e.k=m.k AND e.id=m.id WHERE 1"
	order := "e.id"
	if f.Key != "" {
		query += " AND e.k=?"
		args = append(args, f.Key)
	} else {
		order = "e.row"
		if phrase == "" && !f.Bookmarks {
			return []Hit{}, nil
		}
		if f.Name != "" {
			query += " AND json_extract(CAST(t.meta AS TEXT),'$.Name')=?"
			args = append(args, f.Name)
		}
	}
	if f.Bookmarks {
		query += " AND m.id IS NOT NULL"
	}
	if f.Category != "" {
		if f.Category == "lifecycle" {
			query += " AND (e.category='lifecycle' OR e.flag<>'')"
		} else {
			query += " AND e.category=?"
			args = append(args, f.Category)
		}
	}
	if f.From > 0 {
		query += " AND e.at>=?"
		args = append(args, f.From)
	}
	if f.Until > 0 {
		query += " AND e.at<=?"
		args = append(args, f.Until)
	}
	if f.Before > 0 {
		query += " AND " + order + "<?"
		args = append(args, f.Before)
	}
	if phrase != "" {
		if !strings.ContainsFunc(f.Text, func(r rune) bool { return unicode.IsLetter(r) || unicode.IsNumber(r) }) {
			return []Hit{}, nil
		}
		match := `body:"` + strings.ReplaceAll(phrase, `"`, `""`) + `"*`
		if f.Key != "" {
			match = `scope:"` + strings.ReplaceAll(f.Key, `"`, `""`) + `" AND ` + match
		}
		query += " AND words MATCH ?"
		order = "words.rowid"
		args = append(args, match)
	}
	rows, err := s.db.QueryContext(ctx, query+" ORDER BY "+order+" DESC LIMIT 50", args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	result := []Hit{}
	for rows.Next() {
		var hit Hit
		var b []byte
		var e wire.Event
		if err = rows.Scan(&hit.Row, &hit.Key, &hit.ID, &hit.At, &hit.Kind, &b, &hit.Note, &hit.Name, &hit.Origin); err != nil {
			return nil, err
		}
		if phrase == "" {
			if err = json.Unmarshal(b, &e); err != nil {
				return nil, err
			}
			b = []byte(wire.Plain(e.Text))
		}
		hit.Text = strings.ToValidUTF8(string(b[:min(len(b), 1024)]), "")
		result = append(result, hit)
	}
	return result, rows.Err()
}

// An untrusted file or remote can put prose in a nominally technical
// field. Export only the vocabulary emitted by our adapters and v1 server.
var (
	exportID     = regexp.MustCompile(`^([a-f0-9]{32}(-[0-9]+)?|synthetic-[0-9]+|sample-[0-9]+)$`)
	exportBuild  = regexp.MustCompile(`^([a-f0-9]{3,64}|unknown|development|synthetic-v[0-9]+)( / ([a-f0-9]{3,64}|unknown))?$`)
	exportRef    = regexp.MustCompile(`^([0-9]+|step [0-9]+( · through [0-9]+)?|seq [0-9]+ · (step|wait) [0-9]+)$`)
	exportSource = regexp.MustCompile(`^(server|terminal|client|alias|interpreter|capture|policy|oracle|play window)$`)
	exportKind   = regexp.MustCompile(`^(start|login|reconnect|link-dead|death|forced rent|logout|revoked|disconnected|gap|end|tick|round|damage|automatic|automation|pulse|received|executed|pager|decision|prompt|output|snapshot|omitted)$`)
)

// Export is deliberately narrower than playback. Keep provenance, event IDs,
// command verbs and vital samples. Exclude prose, names, notes and decisions.
func (s *Store) Export(ctx context.Context, key string, lo, hi int64, build string, w io.Writer) error {
	t, err := s.Get(ctx, key)
	if err != nil {
		return err
	}
	if lo < t.First || hi > t.Last || hi < lo {
		return errors.New("choose an interval within retained history")
	}
	enc := json.NewEncoder(w)
	if err = enc.Encode(map[string]any{
		"observer": wire.Version, "build": build, "sourceBuild": exportBuild.FindString(t.Build),
		"run": exportID.FindString(t.Run), "session": exportID.FindString(t.ID), "track": t.Key,
		"first": lo, "last": hi, "partial": t.Partial, "incomplete": t.Incomplete,
	}); err != nil {
		return err
	}
	rows, err := s.db.QueryContext(ctx, "SELECT data,flag FROM events WHERE k=? AND id BETWEEN ? AND ? ORDER BY id", key, lo, hi)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var data []byte
		var flag string
		var e wire.Event
		if err = rows.Scan(&data, &flag); err != nil {
			return err
		}
		if err = json.Unmarshal(data, &e); err != nil {
			return err
		}
		if e.State != nil {
			e.Vitals = e.State.Vitals
		}
		verb := ""
		if category(&e) == "command" || e.Kind == "automatic" {
			verb, _, _ = strings.Cut(wire.Action(e.Text), " ")
		}
		if err = enc.Encode(map[string]any{
			"id": e.ID, "ref": exportRef.FindString(e.Ref), "at": e.At, "tick": e.Tick, "pulse": e.Pulse,
			"source": exportSource.FindString(e.Source), "kind": exportKind.FindString(e.Kind),
			"flag": flag, "verb": verb, "vitals": e.Vitals,
		}); err != nil {
			return fmt.Errorf("write redacted events: %w", err)
		}
	}
	return rows.Err()
}
