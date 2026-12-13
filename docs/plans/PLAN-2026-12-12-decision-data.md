# Plan: training data for Pawn, graded by the game

Written by Claude for Zach, 2026-12-12. Claude orchestrates; the squad builds.
Continues [the play-window plan](PLAN-2026-11-28-play-window-and-decision-data.md)
and [the decision-model plan](AGENT-DECISION-MODEL-PLAN.md). This page is the map.

## The goal

Collect decision rows good enough to train Pawn, the small model that makes
each step of play. A row is good when three things hold:

1. **The state is what the character saw.** Text the server sent, GMCP, and the
   lab's memory of earlier output. Never world knowledge the player lacked (R4).
2. **The choice is one of a list of legal options.** The lab already builds
   these lists and marks a choice outside the list (`ChoiceInOptions`).
3. **The label comes from the game.** Did the character eat, get home, gain
   experience, die? A teacher model saying "good move" is not a label.

## What already exists

- **dp-play-lab** (private, `master` at `2a3629c`). Canonical training row
  (`internal/row`, schema 1) with state, options, choice, outcome and source
  (`human`, `teacher`, `student`, `random`); a session-and-character
  holdout split (`row.Split`); option lists (`internal/agent/options.go`); a
  scripted teacher (`Directed`) and `Random`; frozen-clock local servers
  (`scripts/local-server.sh --frozen --seed N`, pulses on request). No policy
  that asks a language model yet.
- **Observer** (`codex/observer` at `911987c03`, review build). Captures what
  each character saw with ordered event IDs; replays offline.
- **The five-model pilot** (`~/Observer-review/pilot`, 2026-12-12). Five CLI
  backends wired (`players.py`): Claude, Kimi and GLM through pi, DeepSeek
  through Cline, Codex. 60 plans, 263 commands, no combat, no XP.
- **Determinism.** `DP_SEED` seeds the C-compatible random stream;
  `DP_CLOCK=1` freezes the pulse clock so the harness advances time itself.
  Together they make a session replayable byte for byte, RNG draws included.
  The census depends on this every night.

## What the pilot taught

Each model sent up to six commands without seeing any results, then waited
five minutes. A recorded "decision" was what the model meant, not what
happened: GLM's plan bought and ate bread; the game refused both. Rows like
that train a model to be confidently wrong. From here on, **one observation,
one decision, one command**, and the result comes back before the next choice.

## The phases

| # | Work | Who (suggested) | Brief |
|---|---|---|---|
| 1 | A `model` policy in dp-play-lab: the five subscription backends choose one option per step; rows tagged by model | Ember (Muse Code) | `BRIEF-2026-12-12-ember-model-policy.md` |
| 2 | Errand 1, "feed yourself": a game-checked grader and a fixture that starts a character hungry and thirsty | GLM (pi) | `BRIEF-2026-12-12-glm-errand-one-grader.md` |
| 3 | Replay and branch: replay a session prefix exactly on the Go engine, then fork it at a decision point | Neon (AGY over ACP) | `BRIEF-2026-12-12-neon-replay-branch-spike.md` |
| 4 | First trial: errand 1 for five model families × race/class pairs × seeds; success rates and graded rows | Claude runs it after 1 and 2 merge | later |
| 5 | Branch points: at each failure (and Stink's 5 HP moment), every model chooses, each branch plays forward, the game grades. Outcome-graded preference pairs | after 3 | later |
| 6 | Pawn-0: a small model trained on errand-1 rows, tested on held-out sessions and zones | after 4 | Pawn 0.1 targeted for 2026-12-13 (Zach): chat export from game-graded sessions (Kimi), Colab LoRA notebook and loopback server (DeepSeek), graded on errand 1 locally |

Phases 1–3 run in parallel; they touch different code. The briefs carry no
merge order: Claude reviews and merges in dp-play-lab.

## The errand ladder

Zach's curriculum (2026-11-29), each rung graded by the game:

1. Feed yourself for good.
2. Get somewhere outside Kir Drax'in and back.
3. The dark.
4. Invisibility.
5. Wandering mobs and getting lost.

Surveys for all five live in dp-play-lab `errands/`. Errand 4 is **stand
among the Bell Room bats while invisible** (Zach, 2026-12-12): four
aggressive level-2 bats with no detect-invisible in the Crystal Temple
(room 11736, 19 steps from the Temple Infirmary); a visible character is
attacked, an invisible one is not. Doable at level 4-5 with the mage
`invisibility` spell, or with the wand of invisibility #8053 sold in the
city. Candidate A in `errands/invisibility-survey.md`.

Errand 3's tier 3 (*kept lit*) passes on 24 MUD hours of holding a working
light, a torch's lifetime; a lantern held that long counts (Zach,
2026-12-12). Choosing the light that lasts is keeping it lit. The 3-coin
torch #8030 loads at 3%, so Emmet rarely stocks it and the 32-coin lantern
#8031 is the usual answer.

Errand 1's tier 1 (*fed once*) requires eating: the game's own eat message
during tier 1, as well as a `score` free of "You are hungry." and "You are
thirsty." (Zach, 2026-12-13). Water carries one point of fullness
(`src/constants.c:968`), and `score` drops "You are hungry." once fullness is
above zero (`src/act.informative.c:1362`), so a single drink after the hunger
setup used to pass. Pawn 0.1 passed seed 6 that way without eating. The
grader change is dp-play-lab PR #37; regrading the 19 recorded feed games
changed only that one, since every teacher pass ate.

Errand 5 is **the angry spectator in the Stadium stands** (Zach,
2026-12-12): 30 identical "In the Stands" rooms and a wandering, aggressive
level-5 spectator (#10021) that attacks visible characters; fleeing lands in an
unknown adjacent stand. Best at level 3-5; 14 steps from the Temple Infirmary.
Candidate C in `errands/lost-survey.md`.

Rung 1 first. It needs no combat, every model can attempt it, and its
finish line is in C's own output: `score` prints "You are hungry." and
"You are thirsty." when those conditions reach zero
(`src/act.informative.c:1362-1366`), and the hourly tick lowers them
(`src/limits.c:478-480`).

## Data rules

- All agent play runs on local, disposable servers. Never darkpawns.org;
  Classic stays human-only.
- The lab and the dataset stay in private `dp-play-lab`. Only reproducing
  scenarios and findings come to this repo.
- Every row carries its source, model, prompt version and server commit.
  Human play, model proposals, executed commands and verified outcomes stay
  separately identifiable.
- Split by character session, and hold out whole zones, so Pawn is tested on
  places it never saw (`row.Split` already does the first).
- Before any release: the teacher models' terms on training with outputs, the
  DikuMUD/CircleMUD licence for world text in the dataset, and the base
  model's licence.

## How the team runs

- Smaller models generate volume; larger ones take branch points and hard cases.
- The orchestrator paces the squad with `codexbar usage` (AGENTS.md, Handoffs).
- Claude writes briefs, verifies every claimed result against its files, and
  reports at milestones. The Classic fidelity work keeps its own track; the
  nightly census still guards it.

## What only Zach can do

- **Gold test set.** Play a few sessions under capture. Your play is the
  yardstick Pawn is measured against, not training volume.
- **A weekly look.** About 20 random decisions in Observer: are the rows what
  the character saw, and is the grade right?
- **Rulings** where the game's outcome doesn't settle whether a choice was good.

## First milestone

Errand 1 for all five model families, one command per step, game-graded:
which models can feed themselves in Kir Drax'in, with numbers that hold up.
