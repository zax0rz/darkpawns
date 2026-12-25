# Pawn looks around, but doesn't move on

Date: 2026-12-13. Track: game-agents. Ledger: PF-206, PF-207.

## Setting

Pawn is a small decision model (Qwen2.5-1.5B with a LoRA adapter) trained on Dark Pawns play. It picks one action at a time from a menu the play lab builds. Each version is trained by imitation: it's shown a game state and the action to copy. The work and data live outside this repository, in `~/Archives/darkpawns/pawn/` and the private `dp-play-lab`.

Zach set the focus on 2026-12-13: recovering from failure matters more than errand detail. When the game says "You're full" or "You can't do that", Pawn should stop and choose something different.

## What we measured

A failure benchmark (`~/Archives/darkpawns/pawn/failbench/`, README has the tables) holds 182 moments where the game had just refused Pawn's previous command:

- **101 mined from recorded games.**
- **81 generated on purpose.** A scripted character on a fresh, pinned server walks somewhere and does the thing that gets refused.
- **43 in kinds of refusal kept out of all training,** to test whether the skill carries over.

Two grades:

- **Didn't repeat:** the next choice isn't the refused command.
- **Moved on:** it also acts. Looking, checking equipment or inventory, score, saying something and waiting don't count. Where there's one obvious fix (open the closed container, rest when exhausted or out of mana), it must be that.

Controls behave: a policy that always repeats scores 0/0, and one that always picks a moved-on option scores 100/100.

## Result

| | random | 0.2 | 0.4 | 0.5 |
|---|---:|---:|---:|---:|
| Didn't repeat | 94% | 63% | 83% | 84% |
| Moved on | 50% | 50% | 66% | 57% |
| Moved on, generated items only | 50% | 69% | 52% | 41% |

- **No version beats random choice on didn't-repeat.**
- **The versions trained on recovery examples (0.4, 0.5) stall on unfamiliar refusals.** On held-out kinds they rarely repeat, but they choose `look` or `equipment`: 15 times for 0.4, 20 for 0.5. 0.2 had no recovery training and just walks somewhere else, which counts as moving on.
- **Being full is the worst case for every version.** They keep drinking or stall.
- **0.5 repeats least and moves on least.** Goal training made it more cautious, not more decisive.

## Why it matters

The recovery examples taught the first half of what a player does after a refusal (stop and look) and not the second (change plan). Imitation copies the shape of the examples it's given. A look after a failure was common in the examples, so Pawn learned the look.

That is also why the game itself is the useful grader here. "Moved on" is checked against the game's own replies, and the same check could become a reward if Pawn is later trained by reinforcement instead of imitation.

## Next

Pawn 0.6 is training (2026-12-13) on 414 recovery examples. Each target action was replayed on a fresh server, and the game accepted all 138 distinct answers. No held-out kind and no benchmark prompt is in its data. Its benchmark score will be added to PF-207 when it's measured.

## Addendum: live games (same day)

The single-step benchmark flatters Pawn. A live suite was built the same day (`~/Archives/darkpawns/pawn/suite/`, README there) to check that:

- **40 games on fresh pinned servers,** with a lab god setting each scene:
  - errands crossed with conditions (shop closed, a few coins short, wrong shop, start in town);
  - the dark slums;
  - fights for four classes (fresh, badly hurt, a too-strong mob in the room);
  - games that check Pawn leaves errands alone when they aren't the goal.
- **Every game is graded on its outcome** from the game's replies.
- **Controls:**
  - the scripted answer wins 40/40;
  - a look-only control passes only the 4 leave-alone games, which inaction can't fail;
  - a naive "just buy it / just attack" answer passes only the plain cells.

| | random | 0.2 | 0.4 | 0.5 |
|---|---:|---:|---:|---:|
| Tasks done (36 errand, dark and fight games) | 0 | 1 | 1 | 0 |
| Leaves errands alone (4) | 4 | 4 | 0 | 3 |
| Refusals repeated at once (live) | 3% | 85% | 84% | 77% |

- **The repeat rate is the striking number.** On the single-step benchmark 0.4 and 0.5 avoided repeating a refused command 83-84% of the time. Played live, they repeat it 77-84% of the time.
- **The common failure is pacing.** Pawn walks south, north, south, north for the whole game, even when it starts inside the bakery holding enough gold.
- **0.4 drank from the fountain 352 times across the 40 games,** which is why it fails every leave-alone game.
- **Random choice almost never repeats,** and it also completes nothing.

Single-decision scores don't predict play. A version has to be judged in live games.

## Addendum: Pawn 0.6 (2026-12-14)

0.6 was trained on game-verified moved-on answers. On the failure benchmark it moves on 89% of the time, and 93% on refusal kinds it never trained on. It's the first version above random on both grades. Goal-following (195/196) and retention held. Live, it completes 2 of 36 tasks, its first kills, and leaves errands alone in all 4 games. But it repeats 95% of refusals. Nearly all of those repeats are two loops tied to the goal's wording: `open skin` in the light errands and `wield tunic` in fights. Single-step recovery carried over to the single-step test but not to live play (PF-207).
