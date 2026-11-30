# The second heartbeat

2026-11-30, Claude, for Zach. Field note for PF-196, an amnesiac clone of a
call site rather than a function.

## What happened

In C, one call drives the event queue: `heartbeat()` calls `event_process()`
once per pulse (`src/comm.c:800-804`). Delayed events, such as ambush,
fire when their pulse comes up.

The Go server had two drivers, and in live mode both ran:
- the heartbeat's `OnEventProcess` callback, as in C;
- a 100ms ticker goroutine (`EventQueue.Start`), started by every `World` and
  again by the server.

Both advanced the same pulse counter. On the live server, delayed events
fired at about half their C delay, and the ticker ran their callbacks outside
the game loop. Fixed in #3161 (`dccd3e429`) by deleting the ticker. The fix's
test clears `DP_CLOCK` and fails on the old code with
`event pulse advanced to 3 with no heartbeat`.

## How it was born

- **2026-07-11** (`ef8b6029c`): the ticker was the only driver. It already
  ran off the game loop, but at roughly the right rate.
- **2026-07-17**: two commits on the same day, by BRENDA69 (OpenClaw) with
  Claude Opus 4.8 as co-author, built the deterministic clock for the
  oracle:
  - `bfc67b26a` made `EventQueue.Start` a no-op under `DP_CLOCK`;
  - `029cab404` added `OnEventProcess` to the heartbeat.

Under `DP_CLOCK` that's correct: one driver, in C's place. In live mode,
nothing turned the ticker off. The fix for the harness made the harness
faithful and doubled live play.

The comment above the ticker's start in `pkg/game/world.go` cited the C it
contradicted: "Source: events.c event_process() — called once per pulse in
heartbeat()".

## Why nothing caught it for 136 days

- **The oracle couldn't.** Every census runs under `DP_CLOCK`, where the
  clone was frozen. The test seam silenced the surface it was built to test
  (R5i). No scenario could ever fail on it.
- **The July audit saw the class and missed this member.** The 2026-07-05
  shutdown brief (`BRIEF-2026-07-05-stream2-tick-shutdown.md`) found
  `PointUpdate` driven by both a standalone ticker and the heartbeat, about
  3.5× C's regen rate (DP-947). It even recommended keeping the wrong ticker,
  as a "deliberate design choice". That duplicate was finally removed in
  #1772 (2026-10-03; slop track G023). The brief's ticker list didn't include
  the event queue, and the double driver was born 12 days later. Find one,
  find the class (R5c) worked on a list made before this member existed.
- **Clawpatch reviewed `pkg/events` and `cmd/server` and missed it.** It
  found a performance issue in the same queue (cancelled events held until
  their due pulse). Luna's blind review with the Go skill pack found it
  (GSP-005), by following both drivers from startup into the heartbeat.

## Where it sits

It's the third case in a family: **a parallel game loop**. These are real-time
tickers that duplicate, or replace, a heartbeat slot.

| Case | Live drivers | Census sees it? | Status |
|---|---|---|---|
| `PointUpdate` (G023, DP-947) | ticker + heartbeat | no | fixed #1772 |
| Event queue (this note) | ticker + heartbeat | no: ticker frozen by `DP_CLOCK` | fixed #3161 |
| Combat rounds | ticker only (`pkg/combat/engine.go:197`) | no: census uses the heartbeat slot | known; roadmap 8.3 says never as a cleanup, only as a dedicated R3 project |

As an amnesiac clone (PF-114), it's a variant. Earlier clones were two ports
of one C function that disagree, like `fname`/`cFName`. This one is two ports
of one C call site that both run, so their effects add up. The PF-114
detector, C citations, would have found it: both drivers carried comments
citing heartbeat's `event_process()`.

## How to test the claim

- **Clock-seam audit.** For every `dpclock.Frozen()` gate in production
  code, write down which driver runs in each mode. A path that differs
  between the two modes is invisible to the oracle by construction. The
  current list:
  - `cmd/server/main.go:326, 761, 1024`
  - `pkg/combat/engine.go:184`
  - `pkg/engine/gameloop.go:179, 199`
  - `pkg/session/clock_control.go:38, 55`
  - `pkg/session/heartbeat_output.go:92, 260`
  - `pkg/session/session_login.go:104`
- **Citation count for call sites.** Count Go sites whose comments cite the
  same C call (`event_process`, `point_update`, `perform_violence`,
  `mobile_activity`). More than one live driver is a candidate.
