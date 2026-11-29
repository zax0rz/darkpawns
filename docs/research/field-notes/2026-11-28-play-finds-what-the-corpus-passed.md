# Play finds what the corpus passed

2026-11-28, Claude, for Zach. A field note on what one hour of bot play found
on a port whose full census was clean the same night.

## The numbers

- **Nightly combined census, `3bb91f387`:** CLEAN. That's 7,161 distinct
  scenario pairs (2,550 full-corpus and 6,948 claims across 22 seeds, 2,337 of
  them shared) with
  `draw_divergent=0`
  (`~/Archives/darkpawns/oracle-runs/2026-11-28/nightly-20261128/summary.txt`).
- **Play lab round 2 pre-flight, `05dc347c9`:** 60 minutes, 11 bot sessions,
  C and Go in lockstep. It is 40 commits later, and none of them touch kick,
  the skill-improve line, or the mobile pulse loop. Seven sessions stopped
  on a C/Go difference, and a full-session census replay confirmed all seven
  (`~/Archives/darkpawns/play-windows/2026-11-28-codex-progression-round2/preflight/divergences/`):
  - **Two warriors:** a missed kick on a stunned recruit. C prints "A new
    recruit is stunned, but will probably regain consciousness again."; Go
    prints nothing.
  - **A ninja:** C prints "Your skill in strike of revenge improves."; Go
    prints "strike".
  - **Four sessions (mage, thief, psionic, cleric):** random-number draws
    diverged during a pulse wait, in or next to `mobile_activity`'s
    per-mobile rolls.
- **The same day, Neon's never-connected scan** (darkpawns#3132) found a
  defender left standing when a fight starts (NC-23). The scenario that proved
  it was new: no existing scenario reached it.

## Why the corpus missed them

The corpus is written by people and agents who know which command they are
testing. Each scenario reaches one command from a clean setup. Play reaches
states nobody wrote down:
- a recruit already stunned when the kick misses;
- a ninja's skill improving on the one roll in 200 that does it;
- a mob deep into a 630-pulse wait, beside other wandering mobs.

The draw mismatches were also invisible in the census summary. Its
`draw_divergent` counts only rows whose transcripts match, so a scenario that
failed on bytes and on draws reports `draw_divergent=0` (Neon's
`neon-audit-defender-needs-stand-6`, a fix briefed to DeepSeek).

## The cost

The first two play rounds mostly found bugs in the bot: a closed door, an
unpracticed mage, a shop loop. Zach, watching only the afterwards report, called it
"a lot just to get to consistent playing". The live watcher (dp-play-lab#4)
was built that night so a person can see those bot bugs while they happen.

## Claim

Agent play in lockstep finds player-visible divergences that a clean
full-corpus census does not. On 2026-11-28: 7 confirmed in one 60-minute
pre-flight, against a CLEAN nightly 40 commits earlier on unrelated code.
State: verified for the counts and the confirmations. The causes of the four
draw stops are still open (Carbon's brief).
