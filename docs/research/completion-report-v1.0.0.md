# Completion report: Dark Pawns v1.0.0

**Status: draft.** Assembled 2026-11-30 at `origin/main` `1c6b992fd`. Every
value marked `TODO(release-day)` is measured on the tagged commit, and the
report is final only when none remain. This is the Phase 4 deliverable of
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
| Commit | `TODO(release-day)` |
| Reference oracle | `~/darkpawns-c-oracle/bin/circle`, built `-g -O0 -fcommon` from `dp-oracle-seam`; SHA-256 `TODO(release-day)` |
| Release census run | `TODO(release-day: ~/Archives/darkpawns/oracle-runs/<date>/<run>)` |
| 24-hour play window | `TODO(release-day: ~/Archives/darkpawns/play-windows/<dir>)` |
| Evidence freeze | `TODO(release-day: archive location and DOI, roadmap §7 step 1)` |

## 3. The stopping rule, condition by condition

Each condition is quoted from roadmap §6.

| # | Condition | Target | Result | Evidence |
|---|---|---|---|---|
| 1 | Bytes: FAIL rows on the tagged commit | 0 | `TODO(release-day)` | release census `summary.txt` |
| 2 | Behavior: draw-divergent runs on the tagged commit | 0, with the draw log present | `TODO(release-day)` | release census, with `draw-results.tsv` present (an empty file means no divergent rows; `scripts/combined_census.py` writes it only under `--draw-parity`) |
| 3 | L1: player-facing sites that are reachable and unwitnessed | 0 | **0** as of 2026-11-22; recount `TODO(release-day)` | strict recount, PF-166, [`l1-strict-recount-2026-11-22.md`](l1-strict-recount-2026-11-22.md) |
| 4 | L2: open known divergences without an approval | 0 | `TODO(release-day)`: 0 at the 11-25 status, but see §7 | roadmap "Where we are"; Linear |
| 5 | L3: blocked units without a ruling | 0 | **0 unruled**: 1 blocked case, covered by the 11-18 DP-1496 ruling | `scripts/gen_fidelity_depth.py` at `1c6b992fd` |
| 6 | Fresh mutation sample, every printing package | lower end of the 95% interval at or above 80%, and every catchable miss repaired | **met**: 88 of 93 (94.6%), corrected lower bound 85.5%; all 5 misses settled | PF-186, [`mutation-loop/round-4/RESULT.md`](mutation-loop/round-4/RESULT.md), #3085, #3086 |
| 7 | Random play: no new divergence in the last N hours | N = 24 | `TODO(release-day)` | play-window report |
| 8 | Test audit of `pkg/game`, `pkg/session` and `pkg/command`, with the rest listed as not audited | complete | **met**: 1,991 of 1,991; 1,537 of 1,537; 173 of 173 | PF-168, PF-165; roadmap §9 |

## 4. The four numbers, with their limits

| # | Number | Value | Interval or limit | Measured on |
|---|---|---|---|---|
| 1 | **Bytes:** FAIL rows in a full combined census | `TODO(release-day)`. Latest nightly: 0 FAIL across 2,576 scenarios, `CLEAN_AFTER_RECHECK` | Covers only what the corpus reaches (number 3) | `2026-11-30/nightly-20261130` at `ec8328d79` |
| 2 | **Behavior:** runs where the engines drew different random numbers | `TODO(release-day)`. Latest nightly: 0 of 2,576 full and 6,965 claims pairs over 22 seeds | **Draw reach** is 288 of C's 361 random-draw sites (79.8%). The 73 unreached sites are listed but not classified (PF-189, [`draw-reach-2026-11-26.md`](draw-reach-2026-11-26.md)) | same nightly |
| 3 | **Reach:** C output that C itself printed during a census | 88.4% of segments (4,332 of 4,902); 66.5% of sites (3,626 of 5,454); recount `TODO(release-day)` | Every uncovered segment is classified (§5.2) | PF-188, `2026-11-26/nightly-20261126` at `0b54a2143` |
| 4 | **Sensitivity:** pre-registered random output mutations the census catches | 94.6% (88 of 93) | Four-look corrected one-sided lower bound 85.5%; uncorrected two-sided Wilson 88.0–97.7% | PF-186 |

How the numbers moved:
- **Sensitivity:**
  - 23 of 40 caught in the first random sample (PF-102);
  - looks 1 to 3: 67.0%, 64.9% and 64.3%;
  - look 4: 94.6%, after the whole-pool sweep (PF-169 to PF-185).

  Look 4 re-measured a repaired pool, so it is not pooled with looks 1 to 3.
- **Reach:** 54.3% of sites and 73.5% of segments on 11-10, to 66.5% and
  88.4% on 11-26.

## 5. What is excluded, unreachable or approved

The roadmap requires these lists to be printed in full.

### 5.1 Depth manifests

`scripts/gen_fidelity_depth.py` at `1c6b992fd`: **8,519 cases**.
- 8,205 proven or delegated;
- 297 excluded;
- 16 approved divergences;
- 1 blocked.

Actionable completion: 8,205 of 8,206. The blocked case is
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

The 570 still uncovered on 11-26 are a subset of these (PF-188). The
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
| The alias cap | `TODO(release-day: describe from mutation-loop/sweep/GO-ONLY-REMOVALS.tsv)` | `TODO(release-day)` |

`TODO(release-day)`: reconcile the count with the generator's 16. The pray
witness row duplicates its case, and the alias cap sits outside the depth
manifests.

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
- **Unit proofs stand in where the oracle can't reach:** mid-combat states,
  long-shot rolls, and the wall clock. They are counted separately (§5.2).
- **One project, one human, tasks not randomized.** The study's limits are
  in [`fidelity-study/STUDY.md`](fidelity-study/STUDY.md).

## 7. Findings after the freeze

The roadmap's rule: a new divergence joins its list. A new *kind* of looking
proposes a new list, and Zach decides which release it binds. A FAIL or a
draw divergence in the release census always blocks.

- **Lockstep play (the play window).** On `989966d7f`, sessions s00004,
  s00006, s00019 and s00020 diverged.
  - s00006's reduced scenario (`play-lab-luna-s06-reduced`) is a **live
    divergence**: it fails on seed 7 on `bc35ca866` (current main) and on
    `9d584b94d`, 3 of 3 runs (`2026-11-30/s06-seed7-*`). Its first split is
    at step 106, `~dpclock pulse 22`, draw stream 242104: C draws the NPC
    attack count (`number(0, 900)`, `src/fight.c:1917`) where Go draws the
    player's (`number(0, 500)` then parry's `number(0, 10000)`,
    `src/fight.c:1940,1949`), so the two combat lists are in different
    orders. Fix: `TODO(release-day)`.
  - An earlier pass on `1c6b992fd` and a bisect to #3207 both ran on seed 1
    by mistake. Reduced play-lab scenarios don't record their seed, and the
    census defaults to seed 1.
  - The others' reductions passed or timed out on the pin, so they are
    inconclusive.
  - The v1.0.0 window runs on the tagged commit (condition 7).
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
  an NPC holding object 8034, 18224 or 14415. Pinned rows:
  `TODO(release-day)`.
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
