package oraclediff

// scenario_sp_marker_test.go — <SP> expansion guards.
//
// The parser's step-line trim would otherwise make trailing spaces
// un-sendable (R5i: a silenced surface with no scenario to unsilence
// it). <SP> restores them inside steps only. The expansion is a
// strings.ReplaceAll on step lines, so a marker-free line is untouched;
// that was proved once when the marker landed (darkpawns#3122: the whole
// corpus hashed to dc326b21...ab16 under the old and new parsers) rather
// than pinned here, because a pinned corpus digest fails whenever any
// scenario is added.

import (
	"strings"
	"testing"
)

func TestSpaceMarkerExpansion(t *testing.T) {
	text := `[fixture]
empty-players
quiet-mobs

[setup:oracle]
Hero
Y
oraclepass
oraclepass
N
M
H
W
K
Y
<ENTER>
1

[setup:port]
Hero
y
oraclepass
oraclepass
N
M
H
W
K
Y
<ENTER>
1

[probe]
say tail<SP><SP><SP>
say hi<SP><SP>there
say plain
  say indented
<ENTER>
`
	sc, err := ParseScenario("marker-expansion", strings.NewReader(text))
	if err != nil {
		t.Fatalf("ParseScenario: %v", err)
	}
	want := []string{"say tail   ", "say hi  there", "say plain", "say indented", ""}
	if len(sc.Probe) != len(want) {
		t.Fatalf("probe = %q, want %q", sc.Probe, want)
	}
	for i, step := range want {
		if sc.Probe[i] != step {
			t.Fatalf("probe[%d] = %q, want %q", i, sc.Probe[i], step)
		}
	}
}
