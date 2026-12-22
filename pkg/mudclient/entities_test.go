package mudclient

import (
	"slices"
	"testing"
)

const zooEntities = `{"num":1,"players":[{"name":"Walker","position":"standing","fighting":false}],"mobs":[` +
	`{"name":"a lizard","target":"lizard","fighting":false},` +
	`{"name":"a church guard","target":"guard","fighting":false},` +
	`{"name":"a lizard","target":"2.lizard","fighting":false},` +
	`{"name":"a city guard","target":"2.guard","fighting":false},` +
	`{"name":"the Zoomaster","target":"zoomaster","fighting":false}],"items":[]}`

func zooClient() *Client {
	c := &Client{buf: NewEventBuffer(64)}
	c.handleGMCP("Room.Info", `{"num":1,"name":"The Zoo","exits":{}}`)
	c.handleGMCP("Room.Entities", zooEntities)
	return c
}

func mobTargets(c *Client) []string {
	out := []string{}
	for _, m := range c.State().Entities.Value.Mobs {
		out = append(out, m.Name+"="+m.Target)
	}
	return out
}

// Room.Entities is sent only when a room is rendered, so a creature that dies
// or walks out has to leave the list when the text says it did.
func TestEntitiesFollowDeathsAndDepartures(t *testing.T) {
	all := []string{"a lizard=lizard", "a church guard=guard", "a lizard=2.lizard", "a city guard=2.guard", "the Zoomaster=zoomaster"}
	for name, tc := range map[string]struct {
		text []string
		want []string
	}{
		"death":              {[]string{"The Zoomaster is dead!  R.I.P.\r\n"}, all[:4]},
		"departure":          {[]string{"\r\nThe Zoomaster leaves east.\r\n"}, all[:4]},
		"after a prompt":     {[]string{"22H 100M 31V > The Zoomaster leaves up.\r\n"}, all[:4]},
		"split across reads": {[]string{"The Zoo", "master leaves ea", "st.\r", "\n22H 100M 31V > "}, all[:4]},
		// Creatures with the same name are the same to the player: the ones
		// left are renumbered from the front, as the game counts them.
		"one of a pair":   {[]string{"A lizard is dead!  R.I.P.\r\n"}, []string{all[0], all[1], all[3], all[4]}},
		"both of a pair":  {[]string{"A lizard is dead!  R.I.P.\r\nA lizard leaves west.\r\n"}, []string{all[1], all[3], all[4]}},
		"shared keyword":  {[]string{"A church guard leaves south.\r\n"}, []string{all[0], all[2], "a city guard=guard", all[4]}},
		"not a departure": {[]string{"The Zoomaster leaves you alone.\r\n", "The Zoomaster arrives from the east.\r\n"}, all},
		"speech":          {[]string{"Walker says, 'The Zoomaster is dead!  R.I.P.'\r\n"}, all},
		"longer name":     {[]string{"Friend of the Zoomaster leaves east.\r\n"}, all},
		"unfinished line": {[]string{"The Zoomaster leaves east."}, all},
		"unknown":         {[]string{"A crow leaves east.\r\n"}, all},
	} {
		t.Run(name, func(t *testing.T) {
			c := zooClient()
			before := c.State().Entities.Value.Mobs
			for _, s := range tc.text {
				c.handleText(s)
			}
			if got := mobTargets(c); !slices.Equal(got, tc.want) {
				t.Errorf("mobs = %v, want %v", got, tc.want)
			}
			if !c.State().Entities.Fresh {
				t.Error("list went stale, want it kept current")
			}
			if len(before) != 5 || before[4].Name != "the Zoomaster" || before[3].Target != "2.guard" {
				t.Errorf("a state already handed out was changed: %+v", before)
			}
		})
	}
}

func TestPlayersLeaveTheList(t *testing.T) {
	c := zooClient()
	c.handleText("Walker leaves north.\r\n")
	if p := c.State().Entities.Value.Players; len(p) != 0 {
		t.Errorf("players = %+v, want none", p)
	}
	if got := c.State().Entities.Value.Mobs; len(got) != 5 {
		t.Errorf("mobs = %+v, want all five", got)
	}
}

// Two of three guards share a name and the third stands between them, so the
// line does not say which numbers are left. The list must not guess.
func TestAmbiguousDepartureMarksTheListStale(t *testing.T) {
	c := zooClient()
	c.handleGMCP("Room.Entities", `{"num":1,"players":[],"mobs":[{"name":"a guard","target":"guard"},{"name":"a tall guard","target":"2.guard"},{"name":"a guard","target":"3.guard"}],"items":[]}`)
	c.handleText("A guard leaves east.\r\n")
	if e := c.State().Entities; e.Fresh || !e.Known {
		t.Errorf("entities known=%v fresh=%v, want known and stale", e.Known, e.Fresh)
	}
}

func TestDepartureNeverRefreshesAStaleList(t *testing.T) {
	c := zooClient()
	c.markRoomStale()
	c.handleText("The Zoomaster leaves east.\r\n")
	if c.State().Entities.Fresh {
		t.Error("a stale list became fresh")
	}
}
