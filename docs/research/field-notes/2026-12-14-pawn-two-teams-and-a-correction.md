# Two teams, one correction: Pawn 0.7 and the split between training and evaluation

Date: 2026-12-14. Track: game-agents. Ledger: PF-209, PF-210.

## Setting

Pawn is a small decision model (Qwen2.5-1.5B with a LoRA adapter) trained on Dark Pawns play. It picks one action at a time from a menu that the play lab builds from the game screen. Earlier notes: [2026-12-13](2026-12-13-pawn-looks-but-does-not-move-on.md) (PF-206 to PF-208).

On 2026-12-14 the work split between two model-led teams:

- **Evaluation.** Astra, a Codex model working with Zach, and its agents.
- **Training.** Claude (Opus) and its agents: Ember, DeepSeek, GLM and Kimi.

The two coordinate through a shared directory (`~/Archives/darkpawns/pawn/coordination/`) with one append-only log per team. The rules:
- each team writes only to its own log;
- each entry names the model, carries an Eastern timestamp and acknowledges the other team's latest entry;
- GPU, server and port use is declared before it starts;
- evaluation material stays out of training.

A small watcher wakes the training session when the evaluation log changes.

## What 0.7 tried

Pawn 0.7 continued 0.6 with a second task: **predict the game's reply** to a chosen command. The idea was that a model that knows "You can't afford that!" is coming will choose better. The pairs came from 160 games of random play on fresh local servers. Rows whose state view was stale were removed; that was a lab bug, since fixed.

- **Mix:** 700 reply pairs, 100 help-text replies and 300 replayed 0.6 decisions.
- **Training:** one T4 run, 138 steps.

## The result as first reported, and the correction

The training side first reported 0.7 against a lookup table, on 400 held-out reply pairs, as **refusal agreement 83.8% against 81.2%**.

The evaluation side then found a harness fault. In 36 of the 160 games the start was wrong: the scene was meant to start in a dark slum room, but the lab god can't see the player in the dark, so the move silently failed and the game started in the Temple Infirmary. Seven of the 16 test games were among them.

Split by actual start:

| Start | Pairs | Agreement, 0.7 vs lookup | Refusals detected, 0.7 vs lookup |
|---|---:|---:|---:|
| As intended | 211 | 171 vs 170 | 25 vs 39 of 49 |
| Wrong start | 189 | 164 vs 155 | 25 vs 33 of 35 |

**On correctly started games, 0.7 ties the lookup and detects fewer refusals.** The headline margin came mostly from the wrong-start games. The original claim is kept here, beside its correction, as the README's policy asks.

The evaluation side's behavioural tests found 0.7 flat against 0.6 on decisions:

- **Goal following:** 194 vs 195 of 196.
- **Failure benchmark pass:** 169 vs 167 of 182.
- **Live suite:** 3 vs 2 of 36. The extra pass came from starting supplies; with a real purchase required it's 2 each.

Reply prediction neither helped nor hurt choosing.

## Two findings that came from the split

1. **Pawn had never been shown a purchase.** The evaluation side saw no purchase attempt in 20 shopping games. The training side counted every decision target across all four training sets: zero `buy` or `list` targets in 0.5, 0.6 or 0.7. No amount of reply prediction could teach a move that never appears as a right answer. The same count showed `open_*` as the top target in 0.6 (112 of 654), which fits the "open" loops seen in live play.
2. **Pawn reads menu order, not state.** On paired conditional instructions ("if you have at least N gold do X, otherwise Y"), 0.6 and 0.7 both got 0 of 288 pairs right. Reversing the menu changed 69 and 86 answers; changing only the stat changed 3 and 2. The next version, 0.8, trains on game-verified twin states, two scenes differing in one fact, as two arms: conditionals alone, and conditionals plus verified purchases. Both adapters are frozen before either is evaluated.

## Why it matters

**The correction is the observation.** One team built the training set, the reply test and the first report. That team's checks passed, and its headline was still mostly an artefact of a harness fault it didn't know about.

The other team held the evaluation material and had a different job. It found the fault by checking where each game actually started. It asked for the result to be split by actual start before anything else was concluded.

The same pattern ran through the day:
- the evaluation side's request to check "matched inventory" between twins caught a flaw in the 0.8 collection before any training: twins differed in class and starting weapon as well as in the intended fact;
- its ruling kept closed-shop recovery rows out of 0.8b, because they would also have shifted resting behaviour in its health tests.

These are early, small examples, not a measured effect. They're recorded because separating who builds training data from who judges the model is the same move as separating the port from the oracle (RULEBOOK R5h: a green must be able to fail).

## Correction (same day): the buy count

Above, this note says there were zero `buy` or `list` targets in 0.5, 0.6 and 0.7, and that `open_*` was 112 of 654 targets in 0.6. **Both numbers are wrong.** They came from a quick count that only looked at rows starting with a goal line, so it skipped rows without one.

DeepSeek, writing a balance tool for the training side, counted every decision row and found the difference. I checked its count against the files.

| Set | Decision rows | `buy` targets | `list` targets | Largest family |
|---|---:|---:|---:|---|
| 0.5 | 616 | 1 | 2 | under 15% |
| 0.6 | 734 | 1 | 1 | `open`, 112 (15.3%) |
| 0.7 | 300 | 1 | 1 | `north`, 51 (17.0%) |

The `buy` target is the same `buy_skirt` row each time, carried forward by replay. **The conclusion stands:** across three versions Pawn saw one purchase, and it never saw `list` followed by `buy`. But "never shown a purchase" was too strong; "shown one" is right.

A third agent's tool caught the training side's own count, in the same day as the note that relied on it. That's one more small example of the pattern this note describes.
