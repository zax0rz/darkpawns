package replay

import (
	"context"
	"errors"
	"strings"

	"github.com/zax0rz/darkpawns/pkg/observer/wire"
)

// A harness looks around before every choice: always these commands, in this
// order. The last is left out where the game is too dark for it.
var checkRound = []string{"look", "exits", "inventory", "score", "look in "}

// Before it pays, the harness looks once more, without the exits.
var shortRound = []string{"look", "inventory", "score"}

const (
	pageLines  = 140
	foldedScan = 1400 // events read to fill one folded page
)

func isCheck(cmd string, step int) bool {
	cmd = strings.ToLower(strings.TrimSpace(cmd))
	if step == len(checkRound)-1 {
		return strings.HasPrefix(cmd, checkRound[step])
	}
	return cmd == checkRound[step]
}

// checkRounds marks the commands that belong to a round of checks. A look on
// its own, or any other order, is somebody's choice and stays. The list can be
// a window: cutStart and cutEnd accept a round that runs over that edge.
func checkRounds(cmds []string, cutStart, cutEnd bool) []bool {
	marks := make([]bool, len(cmds))
	for i := 0; i < len(cmds); {
		n, step := 0, 0
		if i == 0 && cutStart {
			for step < len(checkRound)-1 && !isCheck(cmds[0], step) {
				step++
			}
		}
		for i+n < len(cmds) && step+n < len(checkRound) && isCheck(cmds[i+n], step+n) {
			n++
		}
		if short := shortCheck(cmds[i:], cutEnd); short > n {
			step, n = len(checkRound)-short, short
		}
		whole := step+n >= len(checkRound)-1 && (n > 0)
		if whole || cutEnd && n > 0 && i+n == len(cmds) {
			for j := range n {
				marks[i+j] = true
			}
			i += n
		} else {
			i++
		}
	}
	return marks
}

// shortCheck counts the leading commands that form a short round. One that the
// end of the window cuts off counts only if cutEnd allows it.
func shortCheck(cmds []string, cutEnd bool) int {
	n := 0
	for n < len(cmds) && n < len(shortRound) && strings.EqualFold(strings.TrimSpace(cmds[n]), shortRound[n]) {
		n++
	}
	if n == len(shortRound) || cutEnd && n == len(cmds) {
		return n
	}
	return 0
}

// happening reports a line that arrived during a check without answering it.
// A fight goes on while a character looks around, so it must stay visible.
func happening(l *Line) bool {
	return l.Category == "lifecycle" || l.Category == "combat" && strings.Count(strings.TrimSpace(l.Event.Text), "\n") < 3
}

// fold replaces rounds of checks and the game's answers with one line each.
// Lines are in order, oldest first. The newest event always keeps a line. next
// holds the commands after the page, so a lone look at its end is not mistaken
// for a round. It is short only where the recording ends.
func fold(lines []Line, cutStart bool, next []string) []Line {
	var cmds []string
	for i := range lines {
		if lines[i].Event.Kind == "received" {
			cmds = append(cmds, lines[i].Event.Text)
		}
	}
	marks := checkRounds(append(cmds, next...), cutStart, len(next) < len(checkRound))
	out := make([]Line, 0, len(lines))
	var names []string
	n, inside, open := -1, false, false
	for i := range lines {
		l := lines[i]
		l.From = l.Event.ID
		if l.Event.Kind == "received" {
			n++
			inside = marks[n]
			if inside && !open {
				names = nil
			}
		}
		if !inside || happening(&l) {
			out = append(out, l)
			open = false
			names = nil
			continue
		}
		if l.Event.Kind == "received" {
			names = append(names, strings.ToLower(strings.TrimSpace(l.Event.Text)))
		}
		if l.Event.Kind == "prompt" {
			inside = false // anything later in this block came on its own
		}
		row := l
		row.Category = "checks"
		row.Event = wire.Event{ID: l.Event.ID, At: l.Event.At, Tick: l.Event.Tick, Pulse: l.Event.Pulse, Kind: "checks", Source: l.Event.Source}
		if open {
			last := &out[len(out)-1]
			row.From = last.From
			if row.Flag == "" {
				row.Flag = last.Flag
			}
			if !row.Marked {
				row.Marked, row.Note = last.Marked, ""
			}
			out = out[:len(out)-1]
		}
		row.Event.Text = summary(names)
		out = append(out, row)
		open = true
	}
	return out
}

func summary(names []string) string {
	seen := map[string]bool{}
	var parts []string
	for _, n := range names {
		if !seen[n] {
			seen[n] = true
			parts = append(parts, n)
		}
	}
	return strings.Join(parts, ", ")
}

// commandsAfter reads the few commands that tell a round from a lone look.
func commandsAfter(ctx context.Context, r reader, key string, id int64) ([]string, error) {
	rows, err := r.QueryContext(ctx, "SELECT data FROM events WHERE k=? AND kind='received' AND id>? ORDER BY id LIMIT ?", key, id, len(checkRound))
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var cmds []string
	for rows.Next() {
		var data []byte
		if err = rows.Scan(&data); err != nil {
			return nil, err
		}
		e, err := decode(data)
		if err != nil {
			return nil, err
		}
		cmds = append(cmds, e.Text)
	}
	return cmds, rows.Err()
}

// seekChoice steps between commands and passes over rounds of checks.
func seekChoice(ctx context.Context, r reader, key string, id int64, forward bool) (int64, error) {
	// Read a little past the current event on the other side too, so a round
	// already under way is recognized.
	before, after := 400, 2*len(checkRound)
	if forward {
		before, after = after, before
	}
	const one = "SELECT id,data FROM events WHERE k=?1 AND kind IN ('executed','automation') AND id"
	rows, err := r.QueryContext(ctx, "SELECT id,data FROM (SELECT * FROM ("+one+"<=?2 ORDER BY id DESC LIMIT ?3) UNION ALL SELECT * FROM ("+one+">?2 ORDER BY id LIMIT ?4)) ORDER BY id", key, id, before, after)
	if err != nil {
		return 0, err
	}
	defer func() { _ = rows.Close() }()
	var ids []int64
	var cmds []string
	for rows.Next() {
		var at int64
		var data []byte
		if err = rows.Scan(&at, &data); err != nil {
			return 0, err
		}
		e, err := decode(data)
		if err != nil {
			return 0, err
		}
		ids, cmds = append(ids, at), append(cmds, e.Text)
	}
	if err = rows.Err(); err != nil {
		return 0, err
	}
	marks := checkRounds(cmds, true, true)
	found := int64(0)
	for i, at := range ids {
		if marks[i] || forward && at <= id || !forward && at >= id {
			continue
		}
		found = at
		if forward {
			break
		}
	}
	if found == 0 {
		return 0, errors.New("no matching event in that direction")
	}
	return found, nil
}
