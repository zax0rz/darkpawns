# Telnet green, browser frozen

Field note, 2026-12-25. Claim: PF-211.

## What happened

Production (v1.0.1) stopped answering logins on the night of 2026-12-23 and
stayed that way for 25 hours. The process was healthy, `/health` said OK, and
nothing crashed. Zach found out from a Healthchecks alert, which was set to a
one-day period and so arrived a day late.

A `SIGQUIT` stack dump taken before the restart showed the cause:

- A player logged in from a second browser session while the first was still
  connected. This is C's USURP (`src/interpreter.c:1552-1560, 1642-1649`).
- The new login held `playerLifecycleMu` and waited for the old WebSocket
  writer to finish (`performDupeCheck` → `CloseAfterSend`).
- The old writer signaled that it had finished only after its own teardown,
  and the teardown needed `playerLifecycleMu`.
- About nine minutes later the heartbeat needed the same lock for a pending
  extraction and stopped mid-turn. Output is held until a turn ends, so
  every later login was processed and never answered.

100 connection handlers were queued on the lock by the time of the dump.

## Why the tests missed it

- C has no such failure: it is single-threaded, so `close_socket` cannot wait
  on itself. The bug lives entirely in the port's concurrency.
- The usurp scenarios were oracle-green, over telnet. Telnet's writer takes no
  lifecycle lock, so it can't deadlock this way. The nightly combined census
  was CLEAN on 2026-12-24 while production was frozen by this bug.
- The Go usurp tests installed a stand-in for the writer. None of them ran the
  real `writePump`.
- The usurp scenarios can't run over the browser transport as written. They
  send `~dpclock` between the name and the password, and the browser client
  holds typed input until a prompt arrives, which that line never produces.
  They fail there with and without the fix.

## Why it matters for the paper

Byte parity on one transport said nothing about liveness on the other. The
missing test was not a missing scenario: the scenario existed, passed, and
covered the C path. What it did not cover was the port's own machinery beneath
that path. This is the R5h question ("which input would make this fail?")
asked of a transport instead of a message.
