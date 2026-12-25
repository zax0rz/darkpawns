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
| 6 | Pawn-0: a small model trained on errand-1 rows, tested on held-out sessions and zones | after 4 | Pawn 0.1 and 0.2 trained 2026-12-13; see *Where it stands* below |

Phases 1–3 run in parallel; they touch different code. The briefs carry no
merge order: Claude reviews and merges in dp-play-lab.

## Where it stands (2026-12-13)

Two Pawn versions trained in one day, both Qwen2.5-1.5B-Instruct with a LoRA
adapter on a Colab A100, both tested live on errand 1 (feed yourself), seeds
4 to 7. dp-play-lab PR numbers are in brackets.

| | Pawn 0.1 | Pawn 0.2 |
|---|---|---|
| Training rows | teacher games only | 15,700 (6,566 after balancing): teacher games plus Zach's captured play |
| Held-out choices matching the recorded player | 9.4% (baseline 7.8%) | 63.6% (baseline 38.5%) |
| Errand 1 tier 1 (ate and drank) | 1 of 3 games, step about 43 | 4 of 4, steps 7 to 12 |
| Refused moves retried | 87% | 98% |
| Worst loop | 61 drinks from an empty skin | 61 drinks from an empty skin, every game |

Pawn 0.2 eats and drinks well, then gets stuck on an empty skin. Tier 2
(carry food and a filled container) has never been reached by any model.

**What got built**

- Human capture in darkpawns-lab: Zach played a thief, cleric and mage party
  (Stink, Stonk, Stank) on a local server, about 1,450 commands. Aliases are
  recorded after expansion and abbreviations resolve in C's `cmd_info` order,
  so `cls` became `cast 'cure light' stink` [#39].
- Menu: heal, assist and backstab, with other players as targets [#44].
- More refusal markers ("It's empty.", the guild practice refusal, "You don't
  seem to have") [#43]; recovery rows and a loop metric, `dp-play loops`
  [#42]; per-source label balancing [#41].
- Backend failures (a model out of quota) score as `backend_failure`, not as
  a lost game [#40].
- Errand 4, invisible among the Bell Room bats, built by Luna with four
  controls that pass and fail as designed [#46].
- Scripted demonstrations: a script that picks from the real menu each step,
  in two styles from Zach's advice for a newbie in town (go drink at the
  Market Square fountain; or drink the skin until "It's empty.", then go to
  the fountain and refill). Both pass tier 1 in 7 to 11 steps.

**What the overnight teacher games showed.** GLM 5.3 Flash and Kimi played
travel, the dark and invisibility on eight seeds each. Every travel and dark
game ended at tier 0; GLM reached tier 1 on invisibility twice. Kimi ran out
of quota, so its invisibility games are backend failures.

## Lessons from the first two Pawns

1. **Check what the model can see before training on it.** Pawn's loop was
   not stubbornness. After every step the runner sends its own probes
   (`inventory`, `look in skin`, `look in backpack`), and each replaced the
   prompt's "Most recent game output". After a failed drink the model saw
   "backpack (carried): Nothing." and never "It's empty." Every errand game
   recorded before #48, teachers included, has this blind prompt. Render the
   exact prompt for a stuck step before believing any explanation.
2. **A good held-out score is not good play.** 63.6% matching looked like a
   big step while the model could not see a single refusal. Only live games
   graded by the server show whether it works.
3. **A model can't learn a move nobody made.** No teacher and no human ever
   typed `fill`, and no teacher reached tier 2. Pawn 0.2 hit exactly its
   teachers' ceiling.
4. **The test bench needs its own tests.** Three harness bugs hid behind green
   suites: every model travel game in the overnight run ended before its
   first move, because the loop stopped on a grade the grader gives before
   any play [#45]; the room parser named the Market Square fountain
   `marble`, so the menu never offered `drink fountain` there and Zach's
   fountain drinks were dropped [#47]; and the blind prompt [#48]. Each fix
   now has a test that fails on the old code.
5. **Measure the class, not the case.** The fountain was one symptom: the
   object-keyword rule was wrong for 448 of 1,605 world objects whose
   description contains a keyword. The new rule gets 160 wrong. It was tuned
   on that same list, so expect less on unseen text.
6. **Player commands can be ambiguous in C.** `drink water` drinks from a
   carried water skin before the room's fountain (`src/act.item.c:909-911`;
   the skin's keywords are `water skin`), and "You drink the water." doesn't
   say which. Those 18 captured rows stay out rather than be guessed.
7. **Human play and harness play differ.** Captured sessions have no probes
   between commands, so their prompts showed refusals all along. Mixing the
   two sources hid the gap.

## Mistakes made

- **The split put every "It's empty." in holdout.** All 63 examples came from
  Stonk's party session, which was moved to holdout whole. Pawn 0.2 never saw
  one in training. Check that each behaviour you care about appears in both
  splits.
- **Demonstrations on evaluation seeds.** Three scripted demos ran on seeds 4
  to 6, Pawn's live test seeds. They are kept out of training. Seeds 4 to 7
  are reserved for evaluation from here on.
- **The first demo script looped too.** It never saw its own success message
  (the runner's `score` probe came last) and looked in the backpack 55 times.
  Discarded; the scripts are tested on one seed before a batch now.
- **The option cap drops rows silently.** Training keeps at most 20 options
  (`TrainingOptionLimit`); 33 backstab rows fell past it. Undecided.
- **Smaller slips:** two background launches raced their own `cd` or
  `chmod`; one stop hit the wrong process ID after `setsid`; a mutation was
  undone with `git checkout`, which also reverted real edits (restore from a
  file copy instead); and Claude told Zach to run `claude login`, which
  starts a session with "login" as its prompt (`claude auth login` is right).

## Proposals

**Make each round mostly automatic, with Zach as the reviewer.** One command
runs a round: play games (scripted demos, teachers, the current Pawn), export
and balance, train on Colab, download and verify, play the reserved
evaluation seeds, and write a one-page report: tiers, loops, retry rate,
held-out accuracy, and the steps where Pawn got stuck, each with the exact
prompt it saw. Zach reads it, about ten minutes a round, and either approves
the next round or says what the character should have done. That sentence
becomes the next script.

**Cheaper data, in the order to try it:**

1. **Habits as scripts.** Zach states a habit in one sentence; a short script
   plays it across many seeds, choosing only from the menu. The thirst demos
   are the first.
2. **Corrections at stuck points.** Run Pawn, find the step where it gets
   stuck, and have a script or a teacher label what it should have done in
   exactly that state. A few of these rows are worth hundreds of ordinary
   ones (the method is known as DAgger).
3. **Keep only graded wins.** Let Pawn play many seeds and train on the games
   the server graded as passed. This needs no labels at all.

**Next concrete steps**

- Pawn 0.3: the scripted thirst demos, Zach's captures re-exported with #47,
  and "It's empty." present in both splits.
- Rerun the teacher games with the fixed prompt; the earlier ones taught
  retrying blind.
- Turn on the rolling history (`-context-bytes`) so the model sees more than
  the last reply.
- Tier 2 needs money (sell the starting weapon, buy bread when the bakery is
  open, 06 to 18). Script it as the next habit, or decide whether tier 2
  should ask for it.
- Decide the 20-option cap: raise it, or rank options before cutting.
- Write the field note and evidence-ledger row for the blind-prompt finding.

**For Zach (open):** the Go port prints the spell names under "Spells
affecting you:" in `score` plain, where C prints them cyan
(`src/act.informative.c:1405-1406`). Luna found it while building errand 4;
it is an R1 difference in the public port.

## The errand ladder

Zach's curriculum (2026-11-29), each rung graded by the game:

1. Feed yourself for good.
2. Get somewhere outside Kir Drax'in and back.
3. The dark.
4. Invisibility.
5. Wandering mobs and getting lost.

Surveys for all five live in dp-play-lab `errands/`. Errand 4 is **stand
among the Bell Room bats while invisible** (built 2026-12-13, dp-play-lab #46) (Zach, 2026-12-12): four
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
