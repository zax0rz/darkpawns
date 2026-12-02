# It feels off

Field note, 2026-12-02. Claim: PF-201.

## What Zach said

Zach played the Go port on darkpawns.org through three characters to level 8.
Apart from the bugs he reported, he sometimes felt the game was not quite
the same game, and could not say why.

The day after the v1.0 gate window found s83, he connected the two. A
returning player, ten or more years away, would not consciously remember
that a looted corpse lists apart from the full ones. But a room that groups
its objects a little differently is the kind of thing that makes a place
feel wrong without any single line looking wrong.

## The divergence that prompted it

- **s83** (gate window `luna-v1-gate-2026-11-30.7bc56b3`, session
  `s00083-dwarf-warrior-progression`, seed 84, step 580, `look`). C's
  `list_obj_to_char` groups objects through `oc_onlist`, which compares
  weight as well as the description (`src/oc.c:64-80`). C's object weight
  includes contents, so a looted corpse no longer groups with full ones. Go
  keyed the grouping on the weight without contents. Fixed in #3239; the
  sibling weight checks (put, steal, mob carry) in #3242.
- Its neighbours from the same window are similar in kind: a resting mob
  that wanders off when C leaves it resting (s87, #3240), and a mob casting
  a spell C refuses (s89, #3241). None prints a wrong sentence. Each changes
  what a player sees around them.

## Why it matters for the paper

This is the player-side view of R1. Byte fidelity is not only about text a
player would quote. Much of what makes a world familiar is below recall:
grouping, timing, who moves, who stays. A port can be right in every
sentence a player remembers and still feel off. The 24h lockstep window is
the instrument that finds this class, because it plays long enough for
these states to come up.

The claim is partly an anecdote. Zach's unease predates the fixes and was
never tied to a specific divergence at the time, so it can't be traced to
s83 itself. What it supports is that the class exists and players register
it below the level of a bug report.
