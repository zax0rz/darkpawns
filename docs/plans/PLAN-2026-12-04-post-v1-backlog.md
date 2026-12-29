# Post-v1.0 backlog

Status: collected 2026-12-04, while the v1.0 gate window ran. Before this, these items lived in session notes and agent memory. This file is now the list. Strike items through or delete them as they land, and add new "after v1" ideas here, not in chat.

Nothing here blocks v1.0. Order within a section is rough priority.

## Small fixes and cleanup

- **Lab clean-sample replay times out.** The window's 1-in-20 clean-session census replay uses a 600s `ORACLE_REGRESSION_TIMEOUT`. Long random sessions need longer, so all five tries across both v1 gate windows timed out, and a timeout does not count as a mismatch. The check has confirmed nothing so far. Fix: raise the default (`internal/catalog/pulses.go`, `DefaultCleanCensusTimeout`), and have `dp-play report` list timed-out samples instead of hiding them (R5h).
- **Post-death lockstep errors.** After a character dies, the C oracle sometimes drops the connection ("Losing player") and the driver's next write fails with a broken pipe. Seen in s4, s197 and s264 (first gate window) and s00004 (second). All replayed clean through the census, so it is a driver problem, not a game difference. Teach the driver the post-death menu, or end the session cleanly at that point.
- **Editor lines during a wait.** #3253 queues menu, character-creation and pager lines behind the dead body's wait, as `src/comm.c:597` does. Lines typed into the string editor while a character still has wait left are still routed at once, to keep the DP-1400 queue-cap behavior. C gates them the same way. Needs a scenario that types into the editor during a wait, then the fix.
- **Function index drift.** `docs/research/function-index/index.tsv` and `c-functions.tsv` are generated but stale across many PRs; only `baseline.tsv` is kept current by the ratchet. Regenerate them, and have `make function-index-check` fail when they drift.
- **dp-play-watch exits on an empty window.** Started before the first session file exists, it logs "no sessions found" and exits 1. Have it wait for sessions instead.
- **Flaky test.** `pkg/telnet` `TestGMCPPlainClientSeesIdenticalText` (`gmcp_test.go`) failed once on an unrelated PR's CI run. Find the race.
- **Held fuzz PRs #3235 and #3236.** Both need their properties rewritten before merge. #3236 asserts that a malformed board file loads empty, which C's `Board_load_board` (`src/boards.c`) does not do (R4).
- **DP-1624 (#3237).** An immortal switched into a monster can't use the bank or horn objects; C lets them. Ruled an accepted difference for v1.0, fix after. It is the one known difference in the v1.0 notes.
- **C-ERRATA rulings.** Rows in `docs/fidelity/C-ERRATA.md` waiting on Zach.
- **AGENTS.md handoff sentence.** The exception for Claude starting short Codex jobs, approved in direction 2026-11-30. Zach approves the exact text.
- **Shared oracle checkout.** Optionally fast-forward `~/darkpawns-c-oracle` source to the merged `dp-oracle-seam`. The promoted binary (sha256 `0baea541…`) is already built from it.
- **Oracle clock seam (DP-1496).** Zach ruled on 2026-11-18 (Linear comment) that the seam waits until after v1.0. Until it lands, the rows that depend on `time(0)` stay unit-green only, without an oracle comparison.

## Engineering projects

- **MCSP management in `/admin`.** Give authorized admins simple switches for native MUDcast broadcasting and clip availability, plus a minimum delay setting. Show effective policy and active broadcasts. Explain how changes affect live sessions before applying them. Keep broadcaster consent mandatory, protect credentials and audit policy changes without recording game text.

- **Per-room occupant lists.** Each room owns an ordered list of occupants, updated where bodies enter and leave, as C does. Lookups stop scanning the whole world, and the ordered helpers keep their signatures. (Zach, 2026-11-27.)
- **C vs Go benchmark.** Is the Go server better, or just more modern? Measure CPU per pulse, pulse jitter, headroom and memory on a spare machine. Use an `-O2` timing build of C, never the reference oracle binary. (Re-flagged 2026-12-02.)
- **Install polish.** Go from "it probably works" to "it works and we can prove it": proof per OS and architecture, a feedback line in installers and first-run output, a "didn't work?" note on the install page. (Zach, 2026-11-27.)
- **Agent-text diet.** Agent-facing prose costs context and can hurt results. Turn mechanical rules into checks (a `make gates` target that runs each gate and reports each status, a `git stash` guard, a merge script that pins the reviewed head and refuses pending checks). Then propose a shorter AGENTS.md to Zach, archive finished briefs out of `docs/briefs/`, and consolidate agent memory. Keep each "Taught" incident as one line beside the check that now enforces it.
- **Guest scope.** Guest login is an approved divergence (DP-1379, C has none). Map what guests can and can't do (some channels blocked, newbie open), decide a policy, then make code and tests match. Start from `pkg/session/session_login.go`.
- **Per-diff catching scenarios.** Adapt Meta's just-in-time catching tests: for each merged game diff, a one-shot agent writes scenarios aimed at the changed branches, and the census grades them. The C oracle removes JiT's false-positive problem; generated greens still need the probe-setup gate. Metric: catches per diff and per token.
- **Codex plugin pilot.** Let Claude start short Codex jobs directly; long runs stay in the Codex app.
- **/play on mobile.** #3266 shipped without "Walk it" (auto-walking with unlock and pick). Test the client for a while, then decide whether to iterate on mobile. The goal is a fuller desktop client and a mobile client that works. Display features stay in the browser; server output never changes for them (Zach, 2026-12-06).
- **Grapevine presence, maybe.** grapevine.haus came back under a new admin in December 2026, and Dark Pawns is listed there through MSSP alone (grapevine.haus/games/DarkPawns, "Seen on MSSP", added 2026-12-16), with no relay. Presence would add a spot on its Connected Games page. The relay removed in #2459 had a presence-only mode (`GRAPEVINE_MODE=presence`, 8bdc1a4de): authenticate and answer heartbeats with the visible player list, no gossip, no tells, player-visible bytes unchanged. Gossip stays in Discord. Before reviving it: wait until Grapevine has been stable for a few months, and decide whether player names may leave the server (MSSP sends only a count), at least by keeping "Display players" off and saying so on the privacy page.

## Bigger tracks

- **Dark Pawns 3.0 museum.** Run the 2000-2005 redesign as-is on the existing VPS, isolated from the real game. The plan and an implementation brief live in the private ops repo. Public only with Frontline's blessing.
- **Pawn.** The small decision model, trained on play-window data. See `PLAN-2026-11-28-play-window-and-decision-data.md`. Second research track.
- **Port paper.** First research track. Candidate addition: an instruction-ablation eval (full vs minimal agent instructions) graded by census verdict and revert proof instead of a judge model.
- **Log excavation.** Token accounting per lab as a range (provider account total as the upper bound, project-scoped log sums as the lower), and per-commit model attribution. Sources: Claude Code logs on the workstation, OpenClaw logs (NUC archive, mac-mini `~/.openclaw`, possibly the unplugged NUC for the May-June and July-August gaps), the mac-mini's Codex sessions, and provider dashboards. OpenClaw sessions need sorting into Dark Pawns work and homelab crons by job name, working directory and paths touched. z.ai's dashboard reads 14.51B since 2026-04-08 (PF-155, PF-202).
- **Slop study.** Second research study: what did the AI invent when nothing checked it (yank, the couch, the foreign level scale)? Work backwards from fidelity fixes that removed invented behavior, recording when each was introduced, how long it lived and what caught it, labeled with Pan et al.'s "Lost in Translation" taxonomy. Authorship by branch prefix and Co-Authored-By trailer, reported descriptively only. Approved 2026-11-01 to start after Sol's incident screening (`docs/research/fidelity-study/STUDY.md`) settles.
- **Desktop app.** Client, immortal terminal and agent-play viewer in one Wails app.
- **mudforge.org browser client.** Consider for `/connect`.

## Writing

- **v1.0 post**, "How Do You Know What Done Is?", ships with the release. Posted to r/MUD on 2026-12-08. Still to do: HN, r/golang, r/programming.
- **Blog ideas:** kept bugs, pop-culture references in the world files, the Whirlpool case study (#1312), human on the loop.
- **Content restorations.** Text frozen at the 2010 shutdown state that could be restored post-launch as a recorded difference.

Outreach (people to contact, and what was sent) is tracked in the private ops repo, not here.
