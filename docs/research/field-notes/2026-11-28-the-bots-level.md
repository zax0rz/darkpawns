# The bots level

2026-11-28, Claude, for Zach. The first time a play-lab bot leveled in Dark
Pawns: four of six classes reached level 3, with no deaths.

## What happened

Play lab round 2 (`zax0rz/dp-play-lab#3`, merged 2026-11-28). The
bot is a hand-written heuristic progression policy, not a trained model.
Each class ran 1,000 decisions against a local Go server
(`~/Archives/darkpawns/play-windows/2026-11-28-codex-progression-round2/fast-loop-stats.json`):

| Class | Level | XP | Fights | Wins | Wimp-outs |
|---|---:|---:|---:|---:|---:|
| Warrior | 3 | 3,246 | 42 | 27 | 10 |
| Mage | 3 | 5,392 | 61 | 57 | 4 |
| Cleric | 3 | 3,708 | 33 | 33 | 0 |
| Thief | 2 | 2,387 | 33 | 20 | 11 |
| Psionic | 3 | 4,727 | 47 | 43 | 2 |
| Ninja | 2 | 2,944 | 36 | 25 | 7 |

- No deaths. Every class still gained XP in its last 300 decisions.
- Wimp-outs: 34 of 252 fights (13.5%).
- Claude recomputed the mage row from the raw step log
  (`measured-retry/mage.jsonl`): level 3, 5,392 XP, +864 XP in the last 300
  steps.
- Level 2 needs 1,500 XP and level 3 needs 3,000 (`src/class.c:1131-1140`).

The same night, a 60-minute lockstep window with C and Go side by side
(darkpawns `05dc347c9`) showed XP gains in all seven progression sessions.
Its seven C/Go stops were confirmed by full-session replay (PF-194).

## How it got there

Round 1 (`b00e03e`) never leveled. Carbon's autopsy found six bot bugs, none
of them in the port:
- nobody visited the guild at level 1, so the mage fought with a dagger and
  no spells;
- class powers stopped after the opening blow;
- `consider` rejected every level-2 mob, because the brief misread C's
  arithmetic;
- one loss banned a keyword ("trainee") everywhere;
- the bot never wore its starting tunic or looted;
- a model stub typed `list` 582 times at a non-shop.

Round 2 fixed all six and added sleep, looting, and C's real `consider`
arithmetic. It became the first round to meet its bar: four of six classes,
including warrior and mage, at level 3.

## Why it matters

- **For the decision model (Pawn):** a policy that reliably progresses is
  the floor for useful training data. Before round 2, a session's data showed
  a bot failing to start.
- **For the port:** sessions that last long enough to level reach states no
  scenario reaches, and that is where PF-194's divergences came from.
- **For the method:** every bot bug in round 1 was found after a 20-60 minute
  run. The live watcher (`dp-play-lab#4`) now lets a person see them as they
  happen.

## Open

- The thief wimps out of a third of its fights, and the thief and ninja stay
  at level 2 (round 3).
- Kir Drax'in for progression and model sessions (round 3).
- Human play capture for the gold set (next).
