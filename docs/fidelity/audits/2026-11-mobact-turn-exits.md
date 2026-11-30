# `mobile_activity` turn exits — 2026-11

Every point in C's per-mobile loop body that can end a mobile's pulse, or skip
one of its two unconditional draws, audited by hand against the Go port. Audit
only: **no game code was changed**. Brief:
`docs/briefs/BRIEF-2026-11-29-deepseek-mobact-sweep.md`, which finishes step 4
of `BRIEF-2026-11-28-carbon-psionic-mob-draw.md` after `darkpawns#3137`.

The window is `src/mobact.c:68` (the `for (ch = character_list…)` loop) through
`src/mobact.c:177` (`check_dead`), and the calls inside it that can move, kill
or extract the mobile. Two draws inside that window dominate the pulse-wait
stops: the wander roll `number(0,18)` (`:120`) and the sound roll
`number(0,15)` (`:146`). Anything that ends the pulse between them is a draw
asymmetry waiting to happen, and anything that ends it before `:120` removes
both.

## 1. The warrior stop is gone on `origin/main`

Round 3 pre-flight, `s00000-human-warrior-progression`, step 103
(`~dpclock pulse 22`), seed 501, failed on `0f88b1565` with
`c=Number(0,18) = 10 go=Number(0,15) = 9` at stream 267777.

The shrunk scenario was copied into `cmd/dp-oracle-diff/scenarios/` from
`~/Archives/darkpawns/play-windows/2026-11-28-codex-progression-round3/preflight-final/divergences/`
and replayed on `origin/main` `034f4c36f` at the finding's own seed. (The full and
shrunk files turned out to be byte-identical, so `06d5d6e9` kept one copy;
the run below was recorded while both were still in the tree.)

```
$ ORACLE_REGRESSION_SEED=501 scripts/census.sh start --name deepseek-mobact-warrior-replay \
    --scenarios play-lab-div-full-s00000-human-warrior-progression,play-lab-div-shrunk-s00000-human-warrior-progression \
    --draw-parity
oracle-regression: scenarios=2 passed=2 expected=0 unpinnable=0 stale=0 failed=0 infra=0
  timed_out=0 unstable=0 hollow_scenarios=0 hollow_steps=0 probe_setup_refusal_scenarios=0
  probe_setup_refusal_steps=0 elapsed=76.990s verdict=CLEAN
oracle-draw-parity: scenarios=2 draw_divergent=0 draw_divergent_failed=0
   (retained attempt log: draw-parity MATCH entries=234350 stream=268237)
```

Run directory:
`~/Archives/darkpawns/oracle-runs/2026-11-29/deepseek-mobact-warrior-replay`.
`#3137`'s three fixes cover it: the content transcripts match and the draw
stream matches over 234 350 draw entries, so there is no mobile to name and
nothing to fix.

## 2. Every exit in the loop body

"Same in Go?" is about the *effect*: whether the port ends the pulse, or skips
the draw, at the same point with the same side effects. Every C line below was
read at that line in `src/mobact.c` (R5g); the Go sites are from the tree at
`034f4c36f`.

| C line | What ends or skips | Go site | Same in Go? | Evidence |
|---|---|---|---|---|
| `:71-72` | Outer gate: `!IS_MOB(ch) \|\| FIGHTING(ch) \|\| !AWAKE(ch)` -> `continue`. Neither draw has happened. | `pkg/game/mobact.go:146-160`, `:172-174` | yes | `TestMobileActivityWalksNewestMobFirst` |
| `:74-77` | `hunt_victim(ch)`, first of two: a full `perform_move` (greet, entry prog, followers) plus a swing at its prey. | `pkg/game/mobact.go:178-180` -> `w.huntVictim` (`pkg/game/graph.go:471`) | yes | `damage-melee-attacker-hunter-depth`, `ambush-lost-prey` |
| `:78-81` | `hunt_victim(ch)`, second step, same guard repeated. | `pkg/game/mobact.go:181-183` | yes | same vehicles |
| `:83-91` | Special procedure: its own draws and acts happen, then a TRUE return `continue`s, so the mob burns no scavenger, wander or sound draw. | `pkg/game/mobact.go:187-192`, nil-proto gate `:156` | yes | `TestSpecButler_AutonomousRegisteredDispatch`, `TestJanitorAutonomousAssignedDispatch` |
| `:84-88` | Special procedure missing (`func == NULL`): C removes `MOB_SPEC` and falls through without a `continue`. | `pkg/game/mobact.go:188`; Go never clears the flag | same bytes; C mutates a flag once, Go re-checks a nil lookup each pulse | none (no draw, no output) |
| `:96-99` | "Waking up sleeper'd mobs": dead code, because the gate at `:71` already required `AWAKE(ch)`. | `pkg/game/mobact.go:198-200`, same dead shape | yes (both unreachable) | none (unreachable in C too) |
| `:104` | Scavenger draw `number(0,10)`, short-circuited on room contents. | `pkg/game/mobact.go:206-208` -> `:520` | yes | `TestMobileActivityEmptyScavengerRoomSkipsScavengeDraw`, `TestMobileActivityScavengerDrawPrecedesMovementWhenRoomHasContents`, `mobact-scavenger-money-cost-draw` |
| `:120` | **Wander roll `number(0,18)`**, drawn for every mobile past the gate, before the SENTINEL, position, exit, zone and sector checks. | `pkg/game/mobact.go:213-214` | yes | `TestMobileActivitySentinelBurnsMovementAndSoundDraws`, `TestMobileActivityStandingMobBurnsSameTwoDraws` |
| `:130-132` | Destination `SECT_WATER_SWIM` and `!CAN_SWIM(ch)` -> `continue`: the pulse ends before greet, sound and aggression. | `pkg/game/ai.go:101-105` (`return true`) | yes | `TestMobileActivityWaterAndFlyingSectorGates`, `TestMobileActivityBlockedSectorSkipsAggression`, `mob-wander-arrival-swim-matrix-depth` |
| `:133-135` | Destination `SECT_WATER_NOSWIM` and no boat -> `continue`. | `pkg/game/ai.go:101-105` | yes | `movement-water-boat`, `TestMobileActivityWaterAndFlyingSectorGates` |
| `:136-138` | Destination `SECT_FLYING` and `!IS_FLYING(ch)` -> `continue`. | `pkg/game/ai.go:106-110` | yes | `mob-wander-flying`, `mob-wander-arrival-fly-matrix-depth` |
| `:139-140` | `!ch || ch->in_room < 0` -> `continue`: whatever moved the mobile already killed or extracted it. | `pkg/game/ai.go:115-117` | yes | `mobact-post-move-death-mpsound-draw` |
| `:141-142` | `!ch->desc` -> `perform_move(ch, door, 1)`. A mobile with a switched descriptor does **not** walk, but its pulse continues to the sound draw. | `pkg/game/ai.go:118-120` | yes | `switched-body-door-depth` |
| `act.movement.c:115-116` | `special(ch, dir+1, "")` refuses the **step**; `perform_move` returns 0 and the rest of the pulse still runs. | `pkg/game/ai.go:132-134` (`movementSpecialBlocksMob`) | yes | `mobact-wander-guard-special-draw`, `spec-npc-guard-depth` |
| `act.movement.c:119-125` | Charmed body refuses to leave its master's room. | `pkg/game/ai.go:136-140` | yes | `charm-stop-follower-depth`, `order-charmed-depth` |
| `act.movement.c:126-132` | Boat needed by the destination **or the source** room (`SECT_WATER_NOSWIM`). | `pkg/game/ai.go:144-148` | yes | `movement-water-boat` |
| `act.movement.c:142-176` | Mount arms: a riderless mount is unmounted where it stands; a rider-bearing mount is refused when not standing or short of the step's cost. | `pkg/game/ai.go:153-168` | yes | `mount-ridden-depth`, `movement-mounted` |
| `act.movement.c:177-182` | `ROOM_TUNNEL` admits one body. | `pkg/game/ai.go:171-173` | yes | `movement-tunnel`, `switched-body-mobile-tunnel-refusal-depth` |
| `act.movement.c:184-189` | A mount cannot be ridden indoors. | `pkg/game/ai.go:176-178` | yes | `mount-indoors-depth`, `switched-body-mount-indoors-refusal-depth` |
| `act.movement.c:265-268` | `entry_prog`; an extraction there makes `do_simple_move` return 0 and the pulse still reaches the sound draw. | `pkg/game/ai.go:244-246` | yes | `entry-prog-citizen-depth`, `entry-prog-salute-guard-depth` |
| `act.movement.c:273-282` | `mp_greet`: `number(0,5)` per dog in the destination room, then each room mob's greet script. A shopkeeper's `hit(tch, who)` can kill the arriving dog here, so the mover is dead **before** the sound draw and C still draws it. | `pkg/game/ai.go:249-262`, `pkg/game/mobprogs.go` (`MpGreetActor`, `runMobGreetScripts`) | yes | `mp-greet-arrival-depth`, `mobact-post-move-death-mpsound-draw`, `mobprog-greet-article-name-depth` |
| `act.movement.c:288-301` | Death trap on arrival. Unreachable from the wander path: `src/mobact.c:124-125` already refuses a `ROOM_DEATH` destination. | `pkg/game/ai.go:260-267` (kept; unreachable) | yes (both unreachable) | none |
| `act.movement.c:305` | Room `enter` script for the arriving mobile. | `pkg/game/ai.go:268` (`RunRoomEnterScriptForActor`) | yes | **unwitnessed**, see 4.1: no shipped room sets `RS_ENTER` |
| `act.movement.c:342-351` | `perform_move` walks `ch->followers` (newest first, those still in `was_in`), each through its own `do_simple_move`, so each follower adds its own greet and entry draws. | `pkg/game/ai.go:269-300` | yes | `move-npc-follower-depth`, `movement-followers`, `follow-depth` |
| `:146` | **Sound roll `number(0,15)`**. | `pkg/game/mobact.go:229` | yes | `mobact-post-move-death-sound-draw`, `TestMobileActivitySoundDrawPrecedesAggressiveDraw` |
| `:147` | `mp_sound(ch)`: the per-vnum switch plus the demon and dog tails, each with their own draws. | `pkg/game/mobact.go:230` -> `w.MpSound` | yes | `mob-sound-mime-box-depth`, `TestMpSoundRunsDefaultMobileTailDraws` |
| `:148-158` | `MS_SOUND` script, only with a non-mobile in the room; its return value is ignored, so it never ends the pulse. | `pkg/game/mobact.go:233-235` | yes | `lua-sound-healer` |
| `:162-174` | `MS_ONPULSE_ALL` script returning TRUE -> `continue`. | `pkg/game/mobact.go:240-244` | yes | **unwitnessed**, see 4.1: no shipped mobile sets the flag |
| `:177` | `check_dead(ch)` -> `continue` (first of two). | `pkg/game/mobact.go:245-247` | yes | `TestMobileActivityCheckDeadStopsAfterPendingExtchar`, `mobact-post-move-death-mpsound-draw` |
| `:181-189` | `MS_ONPULSE_PC` script; its return value is ignored. | `pkg/game/mobact.go:250-252` | yes | **unwitnessed**, see 4.1: no shipped mobile sets the flag |
| `:195` | `check_dead(ch)` -> `continue` (second). | `pkg/game/mobact.go:253-255` | yes | `TestMobileActivityCheckDeadStopsAfterPendingExtchar` |
| `:199-232` | Aggressive arm: three per-victim `continue`s and two draws (`number(0,5)` for PROTECT_EVIL/GOOD, `number(0,3)` for AFF_SNEAK), then `hit()` twice when the alignment test *and* MOB_AGGRESSIVE both fire. | `pkg/game/mobact.go:265-312` | yes | `TestMobileActivityAggressiveAlignmentMatchHitsTwice`, `TestMobileActivityAlignmentOnlyMobDoesNotAttack`, `spec-proc-cityguard` |
| `:233-234` | `!ch || ch->in_room < 0` -> `continue`. | `pkg/game/mobact.go:313-315` | partly: Go also stops when the mobile *died* (see 3.2) | none |
| `:236-258` | Race-hate arm (`MOB_SPEC != shop_keeper`): `number(0,5)` for PROTECT_EVIL only when the mobile is evil, another for the "Die!" line, then `hit()`. | `pkg/game/mobact.go:319-356` | yes | `mobact-race-hate-warning-depth`, `mobact-race-hate-kin-depth`, `wear-race-hate-indexed-mobile` |
| `:262-282` | Mob memory: the warned victim, the two ROOM_PEACEFUL-gated lines, then an unconditional `hit()`. | `pkg/game/mobact.go:367-407` | yes | `mobact-memory-warning-depth`, `mobact-memory-warning-growl-depth`, `TestMobileActivityMemoryWarningActs` |
| `:285-302` | Helper arm. A charmed helper whose master is fighting calls `do_assist(ch, GET_NAME(ch->master), ...)` and then **returns out of `mobile_activity` entirely**, so every later mobile in `character_list` loses its pulse too. Otherwise it joins the first mobile fighting a player. | `pkg/game/mobact.go:417-447` (`return true` at `:423` ends the walk), `:427-446` | yes | `TestMobileActivityCharmedHelperAssistReturnsFromPulse`, `TestMobileActivityCharmedHelperAssistsMaster`, `assist-resolve-depth` |
| `:304-322` | `MOB_AGGR24`: attack the first level-24+ player in a non-peaceful room. | `pkg/game/mobact.go:455-492` | yes | `mobact-aggr24-player-acts-depth`, `mobact-aggr24-invisible-npc-target` |
| `:325-336` | `MOB_AGGR24 + MOB_AGGRESSIVE` at full HP: attack a mobile three levels weaker. | `pkg/game/mobact.go:495-513` | yes | `mobact-aggr24-weaker-mobile-grin`, `mobact-aggr24-room-order-draw` |

## 3. Where the Go shape differs, and why it does not (yet) matter

Three differences turned up. None is a fix for this brief: each needs a
vehicle that does not exist, and a blind change would be an invention (R4)
rather than a port.

### 3.1 `MOB_SPEC` is never cleared (`src/mobact.c:84-88`)

C removes `MOB_SPEC` the first time it finds a mob whose `mob_index[].func` is
NULL, and logs it. Go (`pkg/game/mobact.go:187-192`) looks the special up every
pulse and skips when it is nil, leaving the flag set. Both then fall through
the same way, so there is no draw, act or byte that differs — only a one-time
log line in C and a repeated lookup in Go. A scenario cannot see it; nothing is
lost by leaving it.

### 3.2 Go returns early where C keeps drawing

Go has an aliveness gate after the special-procedure block
(`pkg/game/mobact.go:193`) and reuses that shape after the race-hate, memory,
helper and AGGR24 arms (`:357`, `:407`, `:448`, `:488`); its counterpart of C's
`!ch || ch->in_room < 0` (`:233-234`) also tests `IsAlive()` (Go `:313`). C has no such
guard there, so if a mobile died mid-turn C would go on to burn the scavenger
draw, the wander roll and the sound roll, and Go would return instead.

Reachability, checked rather than assumed:

- Not from the mobile's own `hit()`: `damage()` in this tree never damages the
  attacker (no fire-shield/retaliation path — `grep -n 'burnt\|FIRE_SHIELD' src/fight.c`
  finds nothing), so an attacking mobile cannot die from its own swing.
- Not from a special procedure that extracts itself: both such specials in the
  port return TRUE (`spec_procs3.go:1282`, `:1405` — `SPECIAL(roach)` starvation
  and the conjured blink-out), and a TRUE return hits C's `continue` at `:91`
  first, so C never reaches the wander draw either.
- Not from `perform_move`: the mover can die to a shopkeeper's greet hit, and
  that case is already modelled exactly — Go has no guard before the sound
  draw, which is what `mobact-post-move-death-mpsound-draw` pins.

So the guards are unreachable with current content. **What a vehicle would
need:** a spec procedure or Lua `onpulse` script that extracts its own mobile
and returns FALSE, plus a draw-parity assertion that the pulse still burns the
scavenger, wander and sound draws afterwards. With such a vehicle in hand the
fix is to drop each extra guard and replace it with C's own condition; without
one, deleting them would be an unreviewable change to a draw-ordering path that
`darkpawns#3137` has only just made green.

### 3.3 `check_dead` shape (`src/utils.c:948-965`)

C tests `GET_POS(ch) == POS_DEAD`, `MOB_EXTRACT` for a mobile, and
`in_room < 0`/out of range. Go's `!ch.IsAlive() || ch.HasMobFlag(MobFlagExtract) ||
ch.RoomVNum < 0` (`pkg/game/mobact.go:245`, `:253`) tests the same three
conditions through the port's `alive` flag. Death sets both the position and
the flag in one place, so the two agree; recorded here because the wording
differs and a future change to one must change the other.

## 4. Coverage gaps: three exits no shipped content reaches

Rewritten in `darkpawns#3142` after trying to witness the three reachable rows
(`BRIEF-2026-11-29-deepseek-mobact-witnesses.md`). The attempt found no
vehicle, in either engine, so no scenario exists and none was invented (R4).

### 4.1 Attachment census

How the wiring was checked: the shipped world is loaded with the port's own
parser (`parser.ParseMobFile`, `parser.ParseWldFile`, throwaway probe, not
committed), so the numbers below are what the server boots with, not a grep
approximation.

- **5 mobiles carry a `Script:` line**, and none of them sets either pulse bit
  (`MS_ONPULSE_ALL` 64, `MS_ONPULSE_PC` 128 — `pkg/game/scripts.go:37-58`):

  | mobile | script | mask | bits |
  |---|---|---|---|
  | 12220 an old ssauran healer | `122/healer.lua` | 24 | MS_ONGIVE 8 + MS_SOUND 16 |
  | 21210 Hashkar the blacksmith | `212/blacksmith.lua` | 24 | same |
  | 21221 the High Priest of Alaozar | `212/highpriest.lua` | 24 | same |
  | 14412 Hisczdrezzez | `144/hisc.lua` | 512 | MS_ONCMD |
  | 4306 a filthy hog | `0` | 0 | none |

- **97 rooms carry an `R` line**, and none sets `RS_ENTER` (2 —
  `pkg/game/room_obj_scripts.go:21`): 95 x mask 4 (`30/pattern_dmg.lua`,
  `onpulse`), 1 x mask 32 (`30/pattern_3065.lua`, `oncmd`), 1 x mask 0.
- **The scripts exist but are orphans.** 18 files define `onpulse_all`, 23
  define `onpulse_pc`, 11 define `enter`. Every one of them except
  `lib/world/scripts/mob/never_die.lua` is under `archive/`, and `never_die.lua`
  (which heals to full) is attached to nothing either. Several name the
  content they used to hang off, and that content is gone too:
  `archive/merchant_walk.lua:1-3` "Attached to mob 6805" (no `#6805` in any mob
  file), `archive/zigg_warning.lua:1-2` "Attached to rooms 2224 and 2324"
  (no such room), `archive/aurumvorax.lua:3` "Attached to mob 9147".

So all three rows are unwitnessed **in C as well**: `mobile_activity` cannot
reach an `onpulse_all`, an `onpulse_pc` or an `enter` from shipped content.
There is no C transcript to match and no scenario that could fail, with or
without a mutation.

### 4.2 What a vehicle would need

One content change each. Every one of them changes player-facing behaviour the
moment it lands — the mobile starts pulsing a script it never pulsed, or the
room starts running one — so they are content decisions, not fidelity fixes,
and they are Zach's to make.

| Row | Shipped script that could carry it | Wiring that would create a vehicle |
|---|---|---|
| `:162-174` `MS_ONPULSE_ALL` returning TRUE | `lib/world/scripts/mob/archive/merchant_walk.lua` (`onpulse_all` returns TRUE at `:157`), `archive/autodraw.lua` (`:175`), `archive/mount.lua` | `Script: archive/merchant_walk.lua 64` on a mobile that also carries MOB_AGGRESSIVE or a race hate, so the arms the TRUE return skips are visible in the draws. Note that `merchant_walk`'s TRUE path needs its escort state machine (`merchant_conv_state`, `merchant_ptr`), which a scenario cannot set: with that script the row would still be unwitnessed. `archive/autodraw.lua` needs `autodraw_char` set by its own `code()` draw, which a scenario *can* drive through the mob's `oncmd` bit. |
| `:181-189` `MS_ONPULSE_PC` | any of the 23 `onpulse_pc` scripts, e.g. `archive/cityguard.lua` | `Script: archive/cityguard.lua 128` on an aggressive guard standing with a player. The witness is the pulse *continuing* into the aggression draws, because the return value is ignored. |
| `act.movement.c:305` room `enter` | `lib/world/scripts/room/archive/inn_music.lua`, `archive/zigg_warning.lua` | `R archive/inn_music.lua 2` in a shipped room that mobile activity can walk into. |

### 4.3 The fourth row, for completeness

`act.movement.c:288-301` (arrival death trap) is not reachable from the wander
path at all: `src/mobact.c:124-125` refuses a `ROOM_DEATH` destination before
`perform_move` runs. The ridden-mount route is covered by
`death-trap-mounted-mount-deathcry-depth`.

## 5. Method

- The C side was read line by line in `src/mobact.c` 60-336 and
  `src/act.movement.c` 95-355, with every `continue`, `return` and every call
  that can move, kill or extract the mobile included (R5g: each line number
  above is the line that carries the construct).
- The Go side was read in `pkg/game/mobact.go` 140-520 and `pkg/game/ai.go`
  55-300, and the two were compared for *order* as well as for presence: the
  sequence hunt, hunt, spec, wake, scavenger, wander, sound, onpulse_all,
  check_dead, onpulse_pc, check_dead, aggressive, race-hate, memory, helper,
  AGGR24, AGGR24+AGGRESSIVE is identical on both sides.
- Evidence was taken only from vehicles that exist in the tree: `grep -l`
  over `cmd/dp-oracle-diff/scenarios/*.txt` and `func TestMobileActivity` /
  `func TestSpec*` in `pkg/game/*_test.go`. Where the column says `none`, no
  vehicle exists and none was invented.
- Wiring (section 4.1): the shipped world was parsed with the port's own
  `parser.ParseMobFile`/`parser.ParseWldFile` and every `Script:`/`R` mask
  inspected, rather than trusting a grep of the script directory.
- Replay (section 1): `ORACLE_REGRESSION_SEED=501 scripts/census.sh start`
  with `--draw-parity` and the full and shrunk replays. They are
  byte-identical (the shrinker removed nothing), so only
  `play-lab-div-shrunk-s00000-human-warrior-progression` is committed.
