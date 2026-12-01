# The high that wasn't

2026-11-30, Claude, for Zach. Field note for PF-197: the precision of an
automated review loop on the Go-only surfaces, and how its one
high-severity finding fell apart.

## The loop

On 2026-11-29 a Luna session (GPT-6, Codex harness) ran
[Clawpatch](https://github.com/openclaw/clawpatch) v0.8.4 over the Go-only
packages: transports, persistence, the admin API, the launcher and the
installer. These are the surfaces the C oracle can't judge. Clawpatch split
them into 33 slices across three runs, and the session triaged all 56
findings itself, against the code.

After correction, the private ledger reads:

| Severity | Real | False positive | Uncertain |
|---|---:|---:|---:|
| High | 0 | 2 | 0 |
| Medium | 35 | 6 | 2 |
| Low | 9 | 2 | 0 |
| **Total** | **44** | **10** | **2** |

That is 44 of 56 real (79%). The real findings became about 40 small PRs over
two rounds; security-category findings went through a private write-up
first.

## The one high

Clawpatch rated one finding high, plus a duplicate of it: when the launcher's
readiness check fails, `run` supposedly stops watching readiness and keeps
waiting, leaving the game server running and holding the run lock. The
round-1 triage marked it real, with the reason "Confirmed readiness timeout
disables the readiness branch but does not stop/reap a still-running child."

It was never true. At the reviewed commit (`989966d7f`),
`internal/portable/run.go` records a readiness or ready-callback error in
`startupErr` and falls through to the interrupt, a 30-second wait and a
kill. It `continue`s only on success. The finding read the
`readiness = nil` line and stopped there.

Three later sessions converged on this:
- The round-2 session tried to reproduce it before fixing it, got no red on
  `72ead268`, and wrote that into the ledger, but left the verdict as real.
- The next Luna session probed current main (`9d584b94d`) with an unhealthy
  endpoint: the child was stopped, the control record removed and the lock
  released.
- Claude read the branch at `989966d7f` and corrected the verdict on
  2026-11-30.

## What it shows

- **Severity and precision are separate questions.** The loop's medium and
  low findings were mostly real. Its only high was the one that didn't
  survive.
- **Triage by reading the finding's reasoning is not triage.** The brief
  said "Read the code; don't trust the finding's reasoning." The first
  triage still accepted a plausible paraphrase of a branch. The correction
  came from a reproduction attempt, and the R5h habit (no fix without a test
  that fails first) is what forced that attempt.
- **A blind review with a different method found what this one missed.** A
  second Luna session reviewed the same packages blind, using a Go skill
  pack. It reported 5 findings, 3 shared with Clawpatch. One of its 2 unique
  ones was the doubled event-queue driver (PF-196), in a package Clawpatch
  had reviewed.

## Evidence

- Private ledger: `~/Archives/darkpawns/clawpatch/2026-11-29/ledger.tsv`,
  row `fnd_sig-feat-library-portable-runtim_c1ef159cbb`, corrected
  2026-11-30 (backup `ledger.tsv.bak-2026-11-30`).
- `git show 989966d7f:internal/portable/run.go`, the readiness `case` in
  `run`.
- PF-196 and `2026-11-30-the-second-heartbeat.md` for the blind review's
  unique find.

## Addendum: round 3, with a reproduce rule (PF-198)

Round 3 (2026-11-30, run `20261130T230843-bcdb23`) covered 18 new slices:
scripting, parsing, OLC, file editing, boards, the small shared packages, and
five admin-UI flows. Its brief added one rule because of the high above: a
finding is real only once its triage records a reproduction (a failing test,
a probe, or a quoted line showing the defect), in a new `repro` column.

| Round | Findings | Real | False positive | Uncertain | Real with a recorded repro |
|---|---:|---:|---:|---:|---:|
| 1 (no repro rule) | 56 | 44 | 10 | 2 | not recorded |
| 3 (repro rule) | 17 | 16 | 0 | 1 | 16 of 16 |

No high-severity findings in round 3.

This is suggestive, not causal. The packages, the code's age and the number
of findings all differ between rounds, and the rule acts at triage, so it may
move findings from "real" to "uncertain" rather than make the review more
accurate. A fair test would triage one finding set twice, with and without
the rule.

Ten of the sixteen real findings became PRs (#3209-#3213, #3215-#3220).
Review of #3220 found the class half-fixed (two of three raw admin fetches),
and #3221 finished it. Five more touch world data or player-visible output
and were handed to Claude; one went to a private write-up.
