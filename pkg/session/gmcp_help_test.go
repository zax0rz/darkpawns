package session

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestHelpTopicOptIn(t *testing.T) {
	for _, tc := range []struct {
		name, topic, support string
		want                 bool
	}{
		{"default", "say", "", false},
		{"other", "say", "Room 1", false},
		{"missing", "nowhere", "Help.Topic 1", false},
		{"restricted", "secret", "Help.Topic 1", false},
		{"bare", "", "Help.Topic 1", false},
		{"mixed case", "saY", "Help.Topic 1", true},
		{"parent", "say", "Help 1", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := makeCommandTestSession(t, makeHelpTestManager(t), "helpee", 1, 1001)
			s.EnableGMCP()
			if tc.support != "" {
				s.HandleGMCP("Core.Supports.Set", `["`+tc.support+`"]`)
			}
			drainQueued(t, s)
			if err := cmdHelpText(s, tc.topic); err != nil {
				t.Fatal(err)
			}
			entries := drainQueued(t, s)
			count := 0
			for i, e := range entries {
				if e.pkg != "Help.Topic" {
					continue
				}
				count++
				var msg struct {
					Topic, Text string
					More        bool
				}
				if i == 0 || i != len(entries)-1 || json.Unmarshal([]byte(e.payload), &msg) != nil || msg.Topic != "SAY" || msg.More || !strings.HasPrefix(msg.Text, "Usage: say") {
					t.Fatalf("bad help event %d: %s", i, e.payload)
				}
			}
			if (count == 1) != tc.want || count > 1 {
				t.Fatalf("got %d help events, want event=%v", count, tc.want)
			}
		})
	}
}

func TestHelpTopicPagerAndRemove(t *testing.T) {
	m := makeHelpTestManager(t)
	m.world.HelpTable[0].Entry = "MOVE\r\n" + strings.Repeat("first page\r\n", 30) + "last line\r\n"
	s := makeCommandTestSession(t, m, "helpee", 1, 1001)
	s.EnableGMCP()
	s.HandleGMCP("Core.Supports.Add", `["Help.Topic 1"]`)
	drainQueued(t, s)
	if err := cmdHelpText(s, "move"); err != nil {
		t.Fatal(err)
	}
	entries := drainQueued(t, s)
	if !s.IsPaging() || len(entries) == 0 {
		t.Fatal("expected a paged hit")
	}
	e := entries[len(entries)-1]
	var msg struct {
		Topic, Text string
		More        bool
	}
	if e.pkg != "Help.Topic" || json.Unmarshal([]byte(e.payload), &msg) != nil || !msg.More || msg.Topic != "MOVE" || msg.Text != string(s.pagerPages[0]) || strings.Contains(msg.Text, "last line") {
		t.Fatalf("not the visible page: %+v", e)
	}
	s.exitPager()
	s.HandleGMCP("Core.Supports.Remove", `["Help.Topic"]`)
	if err := cmdHelpText(s, "say"); err != nil {
		t.Fatal(err)
	}
	if got := gmcpPackages(drainQueued(t, s)); len(got) != 0 {
		t.Fatalf("after remove: %v", got)
	}
}
