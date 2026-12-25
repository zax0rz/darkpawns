package mudclient

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
)

// maxTextLine bounds the unfinished line kept between reads.
const maxTextLine = 512

// departures are the endings of the lines that tell a room somebody is no
// longer in it: death (src/fight.c), walking and fleeing (src/act.movement.c)
// and recall (src/act.other.c).
var departures = []string{
	" is dead!  r.i.p.", " disappears.",
	" leaves north.", " leaves east.", " leaves south.", " leaves west.", " leaves up.", " leaves down.",
}

// trackDepartures takes whoever the text says died or left out of the room's
// entities. The server sends Room.Entities only when it renders a room, so
// without this they stay listed until the next look. Arrivals are not added:
// the line does not give the keyword that targets the newcomer.
// stateMu must be held.
func (c *Client) trackDepartures(seq uint64, text string) {
	c.lineTail += text
	end := strings.LastIndexByte(c.lineTail, '\n')
	lines := c.lineTail[:end+1]
	c.lineTail = c.lineTail[end+1:]
	if over := len(c.lineTail) - maxTextLine; over > 0 {
		c.lineTail = c.lineTail[over:]
	}
	for line := range strings.Lines(lines) {
		line = strings.ToLower(strings.TrimSpace(line))
		for _, ending := range departures {
			if who, ok := strings.CutSuffix(line, ending); ok {
				c.removeEntity(seq, who)
				break
			}
		}
	}
}

// removeEntity drops the player or mob that who names. The name may follow a
// prompt on the same line. When creatures share the name and the ones left
// would be numbered differently depending on which of them went, the list is
// marked stale instead.
// stateMu must be held.
func (c *Client) removeEntity(seq uint64, who string) {
	entities := &c.state.Entities
	if !entities.Known {
		return
	}
	named := func(name string) bool {
		name = strings.ToLower(name)
		return name != "" && (who == name || strings.HasSuffix(who, "> "+name))
	}
	// Copy on write: State() hands out the stored value, slices included.
	if i := slices.IndexFunc(entities.Value.Players, func(p RoomPlayer) bool { return named(p.Name) }); i >= 0 {
		entities.Value.Players = slices.Delete(slices.Clone(entities.Value.Players), i, i+1)
		entities.Seq = seq
		return
	}
	var left []RoomMob
	for i, mob := range entities.Value.Mobs {
		if !named(mob.Name) {
			continue
		}
		rest := renumberMobs(slices.Delete(slices.Clone(entities.Value.Mobs), i, i+1))
		if left != nil && !sameMobs(left, rest) {
			entities.Fresh = false
			return
		}
		left = rest
	}
	if left != nil {
		entities.Value.Mobs, entities.Seq = left, seq
	}
}

// renumberMobs rewrites the targets of mobs, in place, the way the server
// numbers them: guard, 2.guard, 3.guard in room order.
func renumberMobs(mobs []RoomMob) []RoomMob {
	seen := map[string]int{}
	for i := range mobs {
		keyword := mobs[i].Target
		if n, after, ok := strings.Cut(keyword, "."); ok && n != "" && strings.Trim(n, "0123456789") == "" {
			keyword = after
		}
		seen[keyword]++
		mobs[i].Target = keyword
		if n := seen[keyword]; n > 1 {
			mobs[i].Target = fmt.Sprintf("%d.%s", n, keyword)
		}
	}
	return mobs
}

// sameMobs reports whether a and b give every target the same name.
func sameMobs(a, b []RoomMob) bool {
	byTarget := func(mobs []RoomMob) []RoomMob {
		return slices.SortedFunc(slices.Values(mobs), func(x, y RoomMob) int { return cmp.Compare(x.Target, y.Target) })
	}
	return slices.EqualFunc(byTarget(a), byTarget(b), func(x, y RoomMob) bool { return x.Target == y.Target && x.Name == y.Name })
}
