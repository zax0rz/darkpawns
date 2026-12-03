# Tier-1 oracle differential harness

`dp-oracle-diff` launches the original C server and the Go port as black boxes,
drives both telnet listeners with one shared line sequence, normalizes accepted
Tier-1 noise, and prints a unified divergence report.

Run the walking-skeleton scenario from the repository root:

```bash
DP_ORACLE_BIN=/path/to/darkpawns-c-oracle/bin/circle \
  go run ./cmd/dp-oracle-diff --scenario look-start-room
```

The harness builds the Go server, allocates free ports (including the C
server's adjacent WHOD port), copies the C `lib/` tree to a throwaway runtime
directory, starts both servers, and tears them down after the scenario. The C
clone, Go source world, and their player databases are not modified. The
`--seed` value (default `1`) is applied to both processes so scenarios can prove
RNG draw parity across several seeds. `--show-oracle` prints normalized C blocks
even when the result is green; use it to ensure a queued command actually ran.

When `DP_ORACLE_BIN` is unset, the command prints `SKIP` and exits successfully,
so the default build and test path does not require the oracle.

## Engine environment

Both engines receive `DP_SEED`, `DP_CLOCK=1` (frozen pulse clock), and
`DP_FIXED_TIME` (pinned wall clock). The harness also sets
`DP_SQLITE_SYNCHRONOUS=NORMAL` on the **Go** server only: it applies
`PRAGMA synchronous = NORMAL` to the throwaway SQLite store so 36–72 concurrent
census workers do not stall on per-commit WAL `fsync()` calls. Only the harness
sets it, only the Go side gets it, and production leaves it unset (keeping
SQLite's default `FULL` durability).

For an actor pulse followed by an empty barrier, the driver waits until the
pulse control has left the server's TCP receive queue, then sends the DP_CLOCK
state query. The C oracle seam and Go port answer after their pulse handlers
finish. That state acknowledgement decides whether a blank is safe at
`CON_MENU`; the driver does not infer menu state from a short output-read
window. The incremental C seam is preserved in
[`tools/oracle-seam/dp-pulse-state.patch`](../../tools/oracle-seam/dp-pulse-state.patch).

## Scenario format

Scenario files live in [`scenarios`](scenarios). Setup is server-specific because
the C and Go login flows can require different keystrokes; setup output is
drained unless `[creation:oracle]` and `[creation:port]` are used. Probe commands
are shared and diffed block by block. Empty/comment lines are ignored, and
`<ENTER>` sends an empty line.

The supported sections are:

- `[setup:oracle]` and `[setup:port]` for the primary client
- `[setup:oracle:name]` and `[setup:port:name]` for passive audience clients
- `[warmup]` for shared commands whose output is discarded
- `[probe]` or `[probe:name]` for the shared, diffed command stream
- `[fixture]` for disposable world changes such as quieting mobs, spawning
  objects/mobs, replacing room exits, and toggling room flags
- `[relogin:oracle]` and `[relogin:port]` for the login lines a returning
  character needs, played by the `<RELOGIN>` probe step

## Leaving and coming back (`<RELOGIN>`)

A `<RELOGIN>` probe step settles the server on the actor's connection (C
extracts a quitting character on the next pulse), closes it, dials the same
server again, plays that server's `[relogin:*]` lines, and diffs the whole
returning-player transcript as one block; later steps run on the new
connection. Both servers then read the character back from their own
persistence: the C player and rent files in the disposable lib copy, and a
throwaway SQLite store the harness gives the port for these scenarios (seeded
with one placeholder player, so the new character is a mortal on both sides
unless the scenario empties the player file).

A dropped C connection leaves the character linkdead and a login reattaches to
it without reading the save, so a persistence scenario quits before it relogs.
A connection that closes on the step just before `<RELOGIN>` is accepted.
The `lifecycle-*` scenarios are the model vehicles: preferences and inventory
across a quit, the login room after an unsafe quit, and idling into the void.

Read `ParseScenario` in `internal/oraclediff/scenario.go` for the authoritative
fixture grammar. Fixtures patch only throwaway C and Go world copies.

## Restart vehicles (`<RESTART>`)

`<RESTART>` is the lifecycle probe step that stops the engine behind the actor's
connection, starts it again on the same disposable data directory and ports, and
logs the character back in. The whole login transcript is the step's diffed
block, so one vehicle compares the reboot's boot side and the login side
together.

Only the engine being probed is bounced. A probe is played twice — once against
C, once against Go — and each pass drives one engine while the other engine's
connection sits idle, so bouncing the peer would kill that idle connection and
desynchronise the two passes. Each engine therefore gets its own genuine
stop/start, in its own pass, on its own disposable data directory.

`ParseScenario` enforces three rules:

- both `[relogin:oracle]` and `[relogin:port]` are required, because the step
  relogs the actor;
- one `<RESTART>` per scenario — a second would replay the durable effects of
  the first pass's post-restart commands;
- no passive peers, because a bounce closes every connection to that engine.

What survives a restart is the engine's durable data — C's copied lib (player,
rent, board, mail, house and clan files) and the Go port's world copy, runtime
directory and store. What does not survive is transient world state: dropped
objects, corpses, loose money, ash, mob positions and HP, door state, room
secret marks, recent gossip and zone ages (RULEBOOK R4). A scenario that means to
prove a save survived should `quit` before the step: C saves on quit, and the C
shutdown path itself saves nothing but the clan table, the whod file, the mud
date and the closed player file (`src/comm.c:288-293`).

`scenarios/restart-*.txt` are the vehicles for that contract. The fan-out's
per-worker isolation (ports, data directories, databases, process cleanup) is
proven by `make oracle-regression-isolation`.

## Crash vehicles (`<CRASH>`)

`<CRASH>` is the lifecycle probe step that SIGKILLs the engine behind the
actor's connection — immediately, with no settle pump, no transport close and
no disconnect-processing window before the signal — waits for the process to
exit, disposes of the dead transport, restarts that engine on the same
disposable data directory and ports, and logs the actor back in with the
scenario's `[relogin:*]` lines. The whole relogin transcript is the step's
diffed block, exactly as `<RESTART>`'s is.

The ordering is the contract: everything `<RESTART>` does before it signals
the process is a chance for the engine to save, and each such step masks what
a crash vehicle exists to observe — the engine's durable state at the moment
of the kill. `RestartConn.Restart`'s pre-stop sequence is therefore not
reused. As with `<RESTART>`, only the engine being probed is killed (in its
own pass, on its own disposable data), the step requires both `[relogin:*]`
sections, it relogs the primary client, and it cannot be combined with
passive peers or with `<RESTART>`.

C's own crash loses character-record fields written by the unflushed `fwrite`
in `save_char` (src/db.c:2404-2405) while the `fclose`d crash-rent objects
survive (src/objsave.c), so crash vehicles compare objects; character-record
parity is Go-test territory (R5f).

## Raw ANSI proof mode (`keep-ansi`)

Normalization rule 1 strips ANSI CSI escapes, which hides any surface where C
embeds color bytes the port is missing (or invents color C never emits). A
scenario that declares the `keep-ansi` fixture compares its probe blocks with
escapes intact instead (`NormalizeKeepANSI`), certifying the raw color bytes
themselves. `scenarios/redit-menu-color-on.txt` and
`scenarios/redit-menu-color-off.txt` are the model vehicles: they answer the
creation ANSI question Y/N respectively and keep every probe step inside the
OLC menus, because the ordinary playing prompt and vitals masking expect
ANSI-stripped text and are outside what the mode certifies.

## Users login-clock metadata

C's `users` Login@ column is the descriptor's host-clock connection time
(`src/act.informative.c:2061-2063`), not DP_CLOCK game time. Independently
accepted connections can straddle a wall-clock second. Every comparison mode
masks only a valid HH:MM:SS token in that column as the eight-byte `<LOGIN@>`.
The exact users header and divider must precede the row; masking ends at the
first non-row. Names, classes, levels, descriptor numbers, state, idle, host,
footer counts, whitespace and color bytes remain subject to the mode's existing
comparison rules. Malformed clocks and clocks outside that table are preserved.
This changes comparison only, not either server's output or timestamps.

## Raw prompt proof mode (`keep-prompts`)

The ordinary normalizer removes prompt-only lines, trailing spaces, ANSI, and
line-ending distinctions. Except for the users Login@ metadata described above, a focused scenario with `keep-prompts` compares the
captured text bytes exactly after telnet IAC negotiation is removed. Keep its
probe blocks limited to prompt states with deterministic output.
`prompt-pager-depth`, `prompt-pager-color-depth`, and `prompt-playing-depth`
cover the pager and playing prompts. For the first prompt after entering the
game, use `keep-prompts`, `no-settle`, and `entry-prompt` together with
`[creation:oracle]` and `[creation:port]`. This compares the trailing newline
run and `> ` before any clock pulse can supply a later prompt; the full entry
dialogue is covered by separate scenarios.

`<RELOGIN>` may also appear in `[warmup]`: the existing relogin wrapper
reconnects using `[relogin:oracle]`/`[relogin:port]`, and the warmup transcript
is discarded. The raw returning-MOTD vehicles stop relogin at the password
prompt, then compare the successful password response in `[probe]`. This
keeps reconnect greeting framing outside the MOTD proof without changing
normalization.

For command-depth work, annotate scenarios with `# depth-case: <case-id>` and
record the case in `docs/fidelity/depth/<command>.tsv`. Run `make fidelity-depth`
to reject missing scenario or unit-test proof references. See
`docs/fidelity/DEPTH_TESTING.md` for the complete workflow.

## RNG draw parity (`-draw-parity`)

A byte comparison proves the two engines *print* the same thing; it can't see a
run whose RNG stream has drifted while the bytes still happen to match. `-draw-parity`
also compares the dice rolls. The reference oracle (built with the DP draw-log seam,
`DP_C_DRAW_LOG_FILE`) and the Go port (`DP_DRAW_LOG_FILE`) each log every `number()`,
`dice()` and direct `uniform()` call. The harness records each side's draw count after
setup, warmup and every probe step, then reports one line:

```text
draw-parity	MATCH	entries=4085	stream=4223
draw-parity	MISMATCH	stream=4098	c=Number(0,20) = 8	go=Number(0,3) = 1	c-step=setup	go-step=warmup
```

followed on a mismatch by `draw-context` lines around the first diverging draw.
`dice(1,n)` and `Number(1,n)` are the same draw, and `dice(k,n)` matches `k` consecutive
`Number(1,n)` calls with the same sum. The step labels say *where* each side was when the
streams split, which is usually far from where the transcript first differs (PF-067).
Exit codes: **5** when the bytes match but the draws diverge (a coincidence green); **3**
when the bytes diverge (the draw line is still printed); and an error, never a pass, when
the oracle wrote no draw log (an oracle without the seam).

Corpus-wide: add `--draw-parity` to any census: full, `--scenarios`, `--claims`, or
`--combined`. A reproduced exit 5 is a `DRAW` row. It is byte-clean, so it never changes a
verdict. It is counted on its own `oracle-draw-parity:` line in `summary.txt` and listed
in `draw-results.tsv`, and the per-scenario `draw-parity MISMATCH` lines name their `scenario=` and `seed=`
(in `census.log` for a full or targeted run, and in `seedN/initial.log` for `--claims` and `--combined`).

The line's `draw_divergent=` counts `DRAW` rows only. A scenario that diverges in **bytes and
draws** is a `FAIL` row — exit 3 outranks exit 5 — so it is counted by the second field,
`draw_divergent_failed=`, and, in a full or targeted run, named by a `FAIL_DRAW` line in
`census.log`. The two numbers are disjoint (a row is one or the other) and neither changes the
byte verdict. The count comes from the worker's retained `results/<scenario>.draw_divergent`
sidecar, so `--claims` and `--combined` carry the same field on each projection. With
`--combined`, the line reports both projections:

    oracle-draw-parity: full pairs=1171 seeds=1 draw_divergent=32 | claims pairs=3277 seeds=1,2,3,5,8 draw_divergent=…

The claims half is the multi-seed measurement: every claimed `(seed, scenario)` pair. So a
batch needs one `--combined --draw-parity` run, not a byte census plus a separate draw run.
The fastest diagnosis loop: grep `src/` for the first mismatching C call's range (for
example `number(0,20)`), verify the call path (R5e), and find the Go code that should make
the same draw.

### Fixture rule: the setups must draw alike

The comparison starts at process start, so a `[setup:oracle]` / `[setup:port]` pair that
runs a different number of commands desynchronizes the streams before the probe even
begins: every probe draw then lands on a different stream position and the byte verdict
is a coincidence (R3a, R5h). Setup *output* is drained, so nothing else shows it.

Two shapes caused every such row in the 2026-10-15 baseline run, and both are leftovers of
the pre-rewrite navigation dance rather than deliberate coverage:

- `1 / look / recall` on the oracle against `1 / recall` on the port;
- `1 / look` on the oracle against `1 / w / s` on the port.

Fix them by making `[setup:port]` run the same post-entry commands as
`[setup:oracle]`, and verify the scenario still reports `no normalized divergence` and
`draw-parity MATCH`. Asymmetry that cannot be removed — an oracle login that reattaches to
a pre-seeded character while the port creates one, for example — leaves the row
unfixable here and needs a probe-boundary draw comparison (planned after DP-1427 v2, which kept the from-process-start comparison).

## Driving the browser client (`-go-transport ws`)

By default the Go port is driven over telnet, the same transport as the C
oracle. `-go-transport ws` (or `DP_ORACLE_GO_TRANSPORT=ws`, which
`make oracle-regression` passes through) drives it through `/play` instead:
`internal/oraclediff/wsdriver/driver.mjs` runs the real
`web/public/mud-client.js` headless under Node 22+, types each scenario line
into it, and the transcript is what the client writes to its terminal. The C
side is unchanged, so every divergence in this mode is something a browser
player sees and a telnet player does not.

Two things are removed from the browser transcript because a telnet client has
them too and the telnet transcript never holds them: the client's local echo
of the line just typed, and its own connection messages ("Connecting to…",
"Connected.", "--- Connection lost ---"). Everything else counts. The
`~dpclock pulse N` control is handled by the session, so it works over either
transport.

This mode is a probe, not a gate yet: the expected-divergence ledger and pins
describe the telnet transport.

## Lockstep interactive mode (`-lockstep`)

`-lockstep` boots both engines from a scenario head (`-scenario <name>` or
`-scenario-file <path>`, with fixtures, setups, optional relogin/warmup, and
shared `-seed`), then reads one JSON request per line from stdin and writes one
JSON result per line to stdout:

- `{"type":"command","command":"look"}` — sends the command (or `<RELOGIN>`) to
  both engines and compares the resulting blocks with the census comparator
  (same normalizer, expected-divergence ledger/pins, and optional
  `-draw-parity`).
- `{"type":"pulse","pulses":10}` — sends `~dpclock pulse 10` on both engines
  and compares the resulting heartbeat blocks.
- `{"type":"end"}` — flushes `-lockstep-out`, shuts down both engines, and
  exits cleanly.

Each response carries `step`, `type`, `command`, `oracle_raw`,
`oracle_normalized`, `go_normalized`, `diff`, `verdict`
(`same` | `expected` | `diverged`), `fingerprint`, `draw_parity`
(`disabled` | `match` | `mismatch`), `draw_stream`, `draw_detail`,
`oracle_closed`, `go_closed`, `c_entries`, and `go_entries`.

`-lockstep-out <file>` atomically writes a replayable scenario file (head plus
every executed `[probe]` step) after each step, so a killed session still
leaves a scenario that replays byte-for-byte through `scripts/census.sh`.

**Telnet transport only.** Lockstep mode runs over the harness's raw telnet
transport and negotiates no telnet options, so there is no GMCP: rows carry
only the text a telnet player sees. `-go-transport ws` is rejected in lockstep
mode.

**Host admission.** Wrap long-lived lockstep processes with
`scripts/lockstep_admit.py --name <session> -- dp-oracle-diff -lockstep ...`,
which acquires a single `worker` permit from `scripts/census_budget.py` (the
same host budget, memory floor, release-drain barrier, and crash-reaping
registry as `scripts/census.sh`) and releases it on exit or crash.

## Disposable misc-file fixture

`misc-file bugs 55 Sysfile paging evidence.` in `[fixture]` writes the same
numbered LF lines to both disposable `lib/misc` trees before boot. Names are
restricted to `bugs`, `ideas`, `todo`, `typos`; line counts are 1–128 and the
bounded body must fit C's 8,191-byte file buffer. The run's existing temporary
root cleanup removes the files. No repository or reference-oracle misc file
is created. `wizard-sysfile-read-page` proves file reading and pager controls
with raw text capture.
