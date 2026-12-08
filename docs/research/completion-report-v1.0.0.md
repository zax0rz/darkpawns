# Completion report: Dark Pawns v1.0.0

**Status: final for v1.0.0.** Assembled 2026-11-30 at `origin/main`
`1c6b992fd`; refreshed 2026-12-03 at `a4ad2d8e4` after the first v1.0 gate
window; completed 2026-12-06 with the measurements taken on the tagged
commit. This is the Phase 4 deliverable of
[`docs/plans/ROADMAP-2026-11-10-port-completion.md`](../plans/ROADMAP-2026-11-10-port-completion.md).

## 1. What this report claims

The definition of done (Zach, 2026-11-06, roadmap §1): the port is done
"when anything a player sees is identical to the original and the game
behaves identically (RNG, etc) and we can prove it."

Nobody can prove that no bug exists, so the claim is bounded (roadmap §1):

> Every item on a fixed set of finite lists is settled, four numbers are
> published with their limits, and a stopping rule that was written down in
> advance has been met.

**Settled** means exactly one of these:
- **proven** (a green that can fail, R5h);
- **fixed**;
- **C-unreachable**, with the C cite;
- an **approved exception** Zach signed.

The lists were frozen on 2026-11-11
([`frozen-lists-2026-11-11/`](frozen-lists-2026-11-11/README.md)). The
stopping rule was set the same day (roadmap §6) and has not changed since.

**What this report does not claim:**
- that no divergence remains;
- that the Go-only surfaces (transports, persistence, admin, installer)
  match anything. C has no equivalent for them;
- that the measures below are complete. Section 6 lists their blind spots.

## 2. The release

| Item | Value |
|---|---|
| Tag | `v1.0.0` |
| Commit | `96c58d1bb` (the #3261 merge). The play window ran on `b478be6ca`. The two commits have the same game code: nothing under `pkg/`, `cmd/`, `lib/`, `src/` or `go.mod` differs. The tag adds a macOS test-fixture fix (#3261), which the release job's macOS tests needed, and three dependency lockfile bumps (#3256, #3257, #3259) |
| Reference oracle | `~/darkpawns-c-oracle/bin/circle`, built `-g -O0 -fcommon -ffile-prefix-map=$PWD=.` from `dp-oracle-seam`; SHA-256 `0baea541d3c9728733313c28988ba2659d111216982d0960dfc592792cfd3af6`. Promoted 2026-12-03 (#3252) from `bd6c548c6fbc41d35eede384e4ce2c5a858ff2ce0f568a379d7fb366a9051b07` to add two test-only seam patches (`tools/oracle-seam/dp-pulse-state.patch`, `dp-fixed-age.patch`). The candidate's full combined census on `8a46bf4d3` was CLEAN with draw parity 0 across 28 seeds (`2026-12-03/v1-candidate-oracle-3251`, which keeps the old binary) |
| Release census run | `~/Archives/darkpawns/oracle-runs/2026-12-06/release-v1.0.0` (`--combined --release --draw-parity` on `96c58d1bb`); reach recount in `release-v1.0.0-coverage/` beside it |
| 24-hour play window | `~/Archives/darkpawns/play-windows/claude-v1-gate-2026-12-05.b478be6/` (`final-report.txt`) |
| Evidence freeze | The two directories above are retained as they are. A public archive with a DOI is not made yet; it comes with the paper (roadmap §7) |

## 3. The stopping rule, condition by condition

Each condition is quoted from roadmap §6.

| # | Condition | Target | Result | Evidence |
|---|---|---|---|---|
| 1 | Bytes: FAIL rows on the tagged commit | 0 | **met**: 0 FAIL. Full: 2,591 of 2,596 pass, 4 expected, 1 expected-unstable. Claims: 6,985 of 6,987 pass, 1 expected, 1 expected-unstable. Verdict CLEAN on the first attempt, with no recheck | release census `summary.txt`, `full-summary.txt`, `claims-summary.txt` |
| 2 | Behavior: draw-divergent runs on the tagged commit | 0, with the draw log present | **met**: 0 of 2,596 full and 0 of 6,987 claims pairs over 28 seeds; `draw-results.tsv` present and empty | release census, with `draw-results.tsv` present (an empty file means no divergent rows; `scripts/combined_census.py` writes it only under `--draw-parity`) |
| 3 | L1: player-facing sites that are reachable and unwitnessed | 0 | **met**: 0. The release census leaves 569 segments uncovered, and all 569 are among the 574 the 11-22 strict recount classified with 0 cited-but-unwitnessed and 0 open | strict recount, PF-166, [`l1-strict-recount-2026-11-22.md`](l1-strict-recount-2026-11-22.md) |
| 4 | L2: open known divergences without an approval | 0 | **met**: 0. Every gate-window divergence is fixed, approved (DP-1624) or a harness fault (§7) | roadmap "Where we are"; Linear; §7 |
| 5 | L3: blocked units without a ruling | 0 | **0 unruled**: 1 blocked case, covered by the 11-18 DP-1496 ruling | `scripts/gen_fidelity_depth.py` at `a4ad2d8e4` |
| 6 | Fresh mutation sample, every printing package | lower end of the 95% interval at or above 80%, and every catchable miss repaired | **met**: 88 of 93 (94.6%), corrected lower bound 85.5%; all 5 misses settled | PF-186, [`mutation-loop/round-4/RESULT.md`](mutation-loop/round-4/RESULT.md), #3085, #3086 |
| 7 | Random play: no new divergence in the last N hours | N = 24 | **met**: 24h21m44s with 0 divergences on `b478be6ca`, 109 sessions, 53,861 commands compared (§7) | play-window report |
| 8 | Test audit of `pkg/game`, `pkg/session` and `pkg/command`, with the rest listed as not audited | complete | **met**: 1,991 of 1,991; 1,537 of 1,537; 173 of 173 | PF-168, PF-165; roadmap §9 |

## 4. The four numbers, with their limits

| # | Number | Value | Interval or limit | Measured on |
|---|---|---|---|---|
| 1 | **Bytes:** FAIL rows in a full combined census | **0** across 2,596 scenarios and 6,987 claims pairs (7,216 runs after removing duplicates) | Covers only what the corpus reaches (number 3) | `2026-12-06/release-v1.0.0` at `96c58d1bb` |
| 2 | **Behavior:** runs where the engines drew different random numbers | **0** of 2,596 full and 6,987 claims pairs over 28 seeds | **Draw reach** is 288 of C's 361 random-draw sites (79.8%). The 73 unreached sites are listed but not classified (PF-189, [`draw-reach-2026-11-26.md`](draw-reach-2026-11-26.md)) | same release census |
| 3 | **Reach:** C output that C itself printed during a census | 88.4% of segments (4,333 of 4,902); 66.5% of sites (3,627 of 5,454) | Every uncovered segment is classified (§5.2) | `make census-coverage` on the release census dump; `coverage.tsv` SHA-256 `c09d6fb35df9cb61d7320bc1030d8499e231037630c92d99dd82d8638d757671` |
| 4 | **Sensitivity:** pre-registered random output mutations the census catches | 94.6% (88 of 93) | Four-look corrected one-sided lower bound 85.5%; uncorrected two-sided Wilson 88.0–97.7% | PF-186 |

How the numbers moved:
- **Sensitivity:**
  - 23 of 40 caught in the first random sample (PF-102);
  - looks 1 to 3: 67.0%, 64.9% and 64.3%;
  - look 4: 94.6%, after the whole-pool sweep (PF-169 to PF-185).

  Look 4 re-measured a repaired pool, so it is not pooled with looks 1 to 3.
- **Reach:** 54.3% of sites and 73.5% of segments on 11-10, to 66.5% and
  88.4% on 11-26, unchanged at release (one more segment).

## 5. What is excluded, unreachable or approved

The roadmap requires these lists to be printed in full.

### 5.1 Depth manifests

`scripts/gen_fidelity_depth.py` at `a4ad2d8e4`: **8,534 cases**.
- 8,216 proven or delegated;
- 297 excluded;
- 20 approved divergences;
- 1 blocked.

Actionable completion: 8,216 of 8,217. The blocked case is
`spell.identify.matrix-staff-olc` (`docs/fidelity/depth/cast.tsv:400`). It
reads the wall clock (`time(0)`), and stays unit-proven until a clock seam
lands after v1.0.0, under Zach's 2026-11-18 DP-1496 ruling.

### 5.2 Uncovered C output

The strict recount (PF-166) classified all 574 uncovered segments of the
11-22 dump:

| Class | Segments |
|---|---:|
| Excluded by a ruling | 307 |
| Unreachable, with a C cite | 226 |
| Witnessed in the multi-seed dumps | 33 |
| Unit-proven | 8 |
| **Cited but not witnessed** | **0** |
| **Open** | **0** |

The 570 still uncovered on 11-26 are a subset of these (PF-188), and so
are the 569 the release census leaves uncovered. The
row-level list is
[`l1-strict-recount-2026-11-22.md`](l1-strict-recount-2026-11-22.md) and its
TSVs.

### 5.3 Approved divergences

Each one is pinned by a test that fails if the approved behavior changes.

| Case | What Go does differently | Pinned by |
|---|---|---|
| `clan.quit-clanless` (DP-1610) | Refuses with "You aren't in a clan!"; C writes `clan[-1]` (R1a) | `TestClanQuitClanlessKeepsApprovedRefusal` |
| `boards.empty-headline-slot-order`, `boards.global-slot-exhaustion` (DP-1388) | Releases the board slot for an empty headline; C leaks it | `TestWriteMessageEmptyHeadlineReleasesSlotApproved`, `TestGenBoardEmptyHeadlinesDoNotExhaustSlots` |
| `mudlog.game-deathcry-nowhere` (DP-1418) | Re-checks a rider's mount before the death cry; C can hand `death_cry` a NOWHERE room through a stale pointer | `TestDeathCryBoundedCallers` |
| `mudlog.lua-unassigned-script-object-onpulse` (DP-1416) | Emits nothing; C dereferences NULL and faults before printing (`src/utils.h:230-231`) | `TestUnassignedScriptObjOnPulseIsSilentDivergence` |
| `wiznet.gods-list-stale-buffer` (DP-1422) | Sends only the listing it built; C can append to whatever another function last left in the global `buf1` | `TestWiznetListApprovedFreshBuffer` |
| `mob.cuchi-orodreth-pat` (DP-1373) | Keeps the purr but does not promote by character name; C sets the level to implementor (`src/spec_procs.c:1048`) | `TestSpecCuchi_OrodrethNoPromotion` |
| `room.pray-immortality-staff-names` and its witness row (DP-1373) | Answers "Nice try." and grants nothing; C granted immortal levels by character name | `TestSpecPrayForItems_StaffNamesPatched` |
| `ident.please-wait-notice` (DP-1529) | Never makes the outbound RFC 931 ident lookup, so never prints "Please wait." (`src/ident.c:60-68`) | `TestIdentToggleOnSkipsLookupNotice` |
| `olc.save-failure-bounded` (DP-1399) | Stops an OLC save-all at the first failure and keeps later work, per #1835 | `TestOLCSaveAllBoundedFailure`, `TestOLCSaveAllTargetDirectoryFailure` |
| `entry.security-reserved-names`, `entry.security-offline-rename`, `entry.security-full-password-comparison`, `entry.security-ip-admission`, `entry.security-pending-command-cap` | Login and entry hardening that C lacked | the tests named in each manifest row |
| `obj.switched-npc-bank-{balance,deposit,withdraw}-approved-v1`, `obj.switched-npc-horn-use-approved-v1` (DP-1624) | Refuses the command when an immortal switched into an NPC uses the bank (objects 8034, 18224) or horn (14415) specials; C runs them. Approved for v1.0 only, to be fixed after (Zach, 2026-11-30) | `TestSwitchedNPCBankCommandsKeepApprovedRefusal`, `TestSwitchedNPCHornUseKeepsApprovedRefusal` (#3237) |
| The alias cap | Refuses a new alias past 500 aliases or 64 KiB of saved aliases with "You have too many aliases. Delete one first."; C has no limit (`src/interpreter.c:981-1029`). Redefining an existing alias is unchanged. Approved 2026-10-22 | `TestCmdAliasCapRefusal` |

The generator's 20 approved cases are the rows above: the pray witness row
counts separately from its case, and DP-1624 adds four. The alias cap sits
outside the depth manifests (`mutation-loop/sweep/GO-ONLY-REMOVALS.tsv`
row 804), so the table has 21 entries.

### 5.4 Kept bugs

The port reproduces the original's bugs (R1, R1a).
[`docs/fidelity/C-ERRATA.md`](../fidelity/C-ERRATA.md) lists 35 of them
where the intent is clear, such as `slow` setting haste (E-002). They are
recorded for a possible later edition, and **none is corrected in v1.0.0**.

## 6. Limits of the method

- **Only caught mistakes are counted.** Each number measures what one kind of
  looking found. Every new kind of looking has found more:
  - the oracle;
  - depth runs;
  - playtests;
  - returning players;
  - random mutations;
  - lockstep play.
- **The census runs on a deterministic clock (`DP_CLOCK`).** Paths that exist
  only in live time are invisible to it. PF-196 was one: a second
  event-queue driver ran on the live server from 2026-07-17 to 2026-11-30.
  A 2026-11-30 audit listed the remaining live-only paths:
  - boot order;
  - output dropped when a client's queue is full;
  - commands running concurrently with the heartbeat;
  - a live ticker losing missed pulses, where C catches up;
  - the whod `MudLog` sent off the game loop;
  - the scripting transit-item lifetime.

  These paths are not proven.
- **Reach is not complete.** 66.5% of C output *sites* (88.4% of segments)
  and 79.8% of random-draw sites were exercised. The draw sites left are not
  classified.
- **The reference is a build, not the game.** The oracle is one
  `-O0` build. An `-O2` build changed bytes through C undefined behavior,
  and the port copied them for a month (2026-08-28 to 09-28). Under R1a,
  "what players saw" means what this build prints.
- **The harness has failure modes of its own.** Five of the first gate
  window's 19 divergences came from the comparison, not the game: a
  synthetic blank line the replay sends after a pulse landed in Go's death
  menu (s64, s139, s202, s239), and the birthday line in `score` followed each
  engine's own wall clock (s206). Fixing them took test-only changes on
  both engines, including the reference build (§2; #3244, #3249). The
  harness fault also hid a game bug behind it: once s202's blank lines
  matched, its last step showed Go's menu idle timer resetting where C's
  does not (#3250).
- **Unit proofs stand in where the oracle can't reach:** mid-combat states,
  long-shot rolls, and the wall clock. They are counted separately (§5.2).
- **One project, one human, tasks not randomized.** The study's limits are
  in [`fidelity-study/STUDY.md`](fidelity-study/STUDY.md).

## 7. Findings after the freeze

The roadmap's rule: a new divergence joins its list. A new *kind* of looking
proposes a new list, and Zach decides which release it binds. A FAIL or a
draw divergence in the release census always blocks.

- **Lockstep play, the pre-gate window.** On `989966d7f`, sessions s00004,
  s00006, s00019 and s00020 diverged.
  - s00006 was a **live divergence**: its reduced scenario
    (`play-lab-luna-s06-reduced`) failed on seed 7, 3 of 3 runs
    (`2026-11-30/s06-seed7-*`). C draws the NPC attack count
    (`number(0, 900)`, `src/fight.c:1917`) where Go drew the player's, because
    a missed kick did not put the defender back at the head of Go's combat
    list. **Fixed** in #3234.
  - An earlier pass on `1c6b992fd` and a bisect to #3207 both ran on seed 1
    by mistake. Reduced play-lab scenarios don't record their seed, and the
    census defaults to seed 1.
  - The others' reductions passed or timed out on the pin, so they are
    inconclusive.
- **Lockstep play, the first v1.0 gate window.** Pinned at `7bc56b302`,
  started 2026-12-01 03:07Z
  (`~/Archives/darkpawns/play-windows/luna-v1-gate-2026-11-30.7bc56b3/`).
  It ran clean for 13 hours 12 minutes, then flagged its first divergence,
  so it did not meet condition 7. By 2026-12-03 12:26Z it had run 266
  sessions and 130,503 steps, with 19 divergences. Each was replayed on its
  own seed and sorted:

  | Sessions | Sort | Settled by |
  |---|---|---|
  | s71 (draw mismatch) | game: a dodge or parry mark was cleared when a fight stopped; C keeps it until the fighter's next turn (`src/fight.c:230-253,1999-2007`) | #3245 |
  | s83 | game: room objects stacked on weight without contents (`src/oc.c:64-80`) | #3239 |
  | s87 | game: resting mobs stood up; C wakes only sleeping mobs, through `do_wake` and `do_stand` (`src/mobact.c:97-100`) | #3240 |
  | s89 (draw mismatch) | game: mob spells skipped `cast_spell`'s position, target, charm and group checks (`src/spell_parser.c:851-872`) | #3241 |
  | s99 | game: infravision applied before the NPC gate (`src/magic.c:1387-1394`) | #3246 |
  | s97, s112, s118, s130, s142, s207 | game: pass on `1e6d96d11` after the fixes above | `2026-12-02/v1r-*` |
  | s262 (draw mismatch) | game: passes on `a4ad2d8e4`, draw parity 0, after the fixes above | `2026-12-03/v1r-seed263-main-a4ad` |
  | s64, s139, s202, s239 | harness: the death-menu blank (§6); s239 fails on `a4ad2d8e4` with Go's "That's not a menu choice!" after `kill old` and a pulse. With the fix, s139 passes on seed 140 and s202's blanks match | #3244; `2026-12-03/neon-3244-s139-seed140`, `2026-12-03/neon-3244-s202-seed203` |
  | s202 (last step) | game: Go reset the menu idle timer on every menu redraw, so a dead player typing bad choices was never timed out; C resets `d->idle_tics` only at connect and at the password prompt (`src/comm.c:1588,2170-2186`, `src/interpreter.c:1795`) | #3250; `2026-12-03/neon-s202-menu-idle-s202-seed203` |
  | s206 | harness: the birthday wall clock (§6) | #3249; `2026-12-03/neon-3249-s206-seed207` |
  | s95 | game: passes on `52100433b`, draw parity 0, after the fixes above | `2026-12-03/v1r-seed96-main-5210` |
  | s222 | did not reproduce on `893c161df`: two clean runs of three, the third a prompt captured in the neighbouring block | `2026-12-02/v1r-seed223-main893` |

  Reviewing those fixes for their class (R5c) found three more, each proven
  red and green before it merged: stat-only spells did not set
  `AFF_NOTHING`, so a monster never refused them (#3247); mob put, steal
  and carry checks used weight without contents (#3242); and Go had three
  ports of C's one `perform_give`, one of which printed nothing to a
  switched immortal (#3243).

  One divergence class was felt before it was found. A returning player
  with three level-8 characters said the game felt "off" without being able
  to say why; the stacking corpses in s83 were one candidate (PF-201).
- **Lockstep play, the second gate window.** Pinned at `0f4c4b25d`,
  started 2026-12-04 00:24Z
  (`~/Archives/darkpawns/play-windows/claude-v1-gate-2026-12-03.0f4c4b2/`).
  It ran clean for 12 hours 57 minutes, then s00064 (seed 65) diverged. A
  dead character's typed menu choices were answered at once in Go; C answers
  them only when the character's wait runs out (`src/comm.c:597`), 2 to 5
  pulses later. The harness fix in #3244 had covered only the replay side
  of this class. **Fixed** in #3253; confirmed by
  `2026-12-04/v1w-div-s00064-seed65` and `v1w-s00064b-delay-probe`.
- **Lockstep play, the third gate window.** Pinned at `8078acdbd`, started
  2026-12-04 15:16Z
  (`~/Archives/darkpawns/play-windows/claude-v1-gate-2026-12-04.8078acd/`).
  It passed s00064 and ran clean for 22 hours 46 minutes, then s00099
  (seed 100) diverged at its last step. A character who died of wounds sat
  at the menu until C's idle check timed it out (`src/comm.c:2170-2186`).
  Both engines disconnected it, but Go's `Timed out... goodbye.` never
  arrived: the socket's write deadline was armed when the line was staged
  and expired during the long pulse burst before the line was sent. This
  was a Go byte loss, not a harness fault, and the same class covered every
  close that follows staged heartbeat output. **Fixed** in #3260; the replay
  is `2026-12-05/v1w3-div-s00099-seed100`.
- **Lockstep play, the fourth gate window (condition 7).** Pinned at
  `b478be6ca`, started 2026-12-05 18:05Z
  (`~/Archives/darkpawns/play-windows/claude-v1-gate-2026-12-05.b478be6/`).
  - **24 hours 21 minutes 44 seconds** in one clean streak, with **0
    divergences**.
  - 109 sessions: 102 clean and 7 errors. 53,861 commands and 2,415,162
    pulses compared, 47 levels gained, 3 deaths, all 36 race and class
    pairs.
  - Three errors are C closing the connection after a death or a timeout,
    so the next command had no socket to reach: s00004 (seed 5, after
    `Losing player`), s00064 (seed 65) and s00099 (seed 100). s00099 matched
    on all 477 steps with draw parity, including the menu timeout that broke
    the third window. The other four errors are the sessions still running
    when the window was stopped (signal 15).
  - The tag is `96c58d1bb`, not the window's pin. The game code is the same
    (§2).
- **Event timing (2026-11-30).**
  - Extracting a character now cancels its pending ambush, as C's
    `extract_char_final` does (#3205).
  - Cancelled events leave the queue at once (#3206).
  - Events due on the same pulse fire newest first, as in `src/queue.c`
    (#3207).
- **DP-1624** (bank and horn object specials for a switched NPC): an
  **approved divergence for v1.0**, to be fixed after (Zach, 2026-11-30). C
  runs these specials for a switched NPC (`src/spec_procs.c:2345-2419`), and
  Go refuses the command. It can only happen when an immortal switches into
  an NPC holding object 8034, 18224 or 14415. Pinned by four
  `divergent-approved` rows in `docs/fidelity/depth/spec-procs.tsv` and two
  tests (#3237); see §5.3.
- **The Go-only review (Clawpatch, rounds 1 to 3).** It covered the surfaces
  outside the oracle and is outside this report's claim. Round 1 precision
  was 44 of 56 real, and its only high-severity finding was false (PF-197).

## 8. Reproducing this report

At the tagged commit:
- run `scripts/census.sh start --combined --release --draw-parity`;
- run `make census-coverage` on its dump;
- run `python3 scripts/gen_fidelity_depth.py`;
- take the play-window report from its archive directory.

The ledger rows cited here are in
[`EVIDENCE_LEDGER.tsv`](EVIDENCE_LEDGER.tsv).
