# Proposal: Go CI checks

## Review setup

The scan used `origin/main` at `ec8328d79f91a159675b33e55eced55fa9f82210`, Go 1.27.4, and `GOEXPERIMENT=nojsonv2`. The candidate linters ran through the CI-pinned golangci-lint v2.15.0 with the repository config. The vulnerability scan used govulncheck v1.7.0; its database was updated 2026-11-24.

The extra golangci-lint pass enabled `bodyclose`, `rowserrcheck`, `sqlclosecheck`, `noctx`, `contextcheck`, `nilerr`, and `errorlint`, with issue caps disabled. Scope counts below are derived from that complete report, then filtered to production Go packages outside the player-facing runtime (`pkg/game`, `pkg/combat`, `pkg/command`, `pkg/spells`, `pkg/events`, and `pkg/session`) where recommended. Tests are excluded for those proposed scopes.

| Check | Origin-main reports | Scope recommendation | Landing recommendation |
|---|---:|---|---|
| `govulncheck` | 0 reachable vulnerabilities; 2 package and 10 module advisory records were not reachable | `./...`, including game packages | Keep the existing whole-tree gate on at once. |
| `bodyclose` | 19; all test call sites, 0 production reports | All Go production packages | Enable at once with tests excluded. |
| `rowserrcheck` | 0 | All Go packages | Enable at once. |
| `sqlclosecheck` | 5; all are closed through `errlog.Close` | Non-game production Go packages | Start with a baseline of 5 that only shrinks; revisit when the linter recognizes the shared close helper. |
| `noctx` | 263 total: 219 tests and 44 production reports. The proposed scope has 43. | Non-game production Go packages | Use a 43-report shrinking baseline. Review each new API call for an available caller context. |
| `contextcheck` | 17 total. The proposed scope has 14. | Non-game production Go packages | Use a 14-report shrinking baseline. |
| `nilerr` | 16 total. The proposed scope has 5. | Non-game production Go packages | Use a 5-report shrinking baseline. |
| `errorlint` | 36 total. The proposed scope has 14. | Non-game production Go packages | Use a 14-report shrinking baseline. |
| `gosec` | 135 reports: 131 medium and 4 low. The high-only CI-style run reported 0. | All Go packages, including game packages | Keep the existing high-severity gate. First make scanner load errors fail closed; do not enforce the medium/low backlog until it is reviewed. |

The existing CI already runs `govulncheck ./...` and `gosec -severity=high -quiet ./...`. This proposal does not add another copy of either check. CI also already runs golangci-lint, gofumpt, modernize, and the deadcode ratchet.

## Sample verdicts

Each non-empty report was sampled at five call sites. `Noise` means the linter report does not identify a defect in the inspected call path. `Real` marks a report that violated the repository's existing error-handling rule.

### `govulncheck`

There were no reachable findings to sample. Its 2 package and 10 module advisory records were reported as not called by this code.

### `bodyclose` — 19 reports

- `internal/portable/control_admin_test.go:57` — Noise: `controlCall` registers `response.Body.Close` with `t.Cleanup`.
- `internal/portable/control_admin_test.go:304` — Noise: the local `post` helper registers the response body close with `t.Cleanup`.
- `pkg/admin/mudlog_test.go:87` — Noise: the local `get` helper defers `resp.Body.Close` before returning.
- `pkg/session/ban_refusal_test.go:68` — Noise: the discarded Gorilla WebSocket handshake response uses an in-memory no-op body.
- `pkg/session/origin_host_gate_test.go:107` — Noise: same in-memory WebSocket handshake response path.

All 19 reports are test-only helper boundaries. Excluding tests leaves no body-close reports in production packages.

### `rowserrcheck` — 0 reports

There were no findings to sample.

### `sqlclosecheck` — 5 reports

- `pkg/db/player.go:408` — Noise: rows are closed by `defer errlog.Close(rows, ...)`.
- `pkg/db/player.go:428` — Noise: same shared close helper.
- `pkg/moderation/manager.go:174` — Noise: same shared close helper.
- `pkg/moderation/manager.go:216` — Noise: same shared close helper.
- `pkg/moderation/manager.go:512` — Noise: same shared close helper.

The linter does not recognize the project's error-logging close wrapper. A ratchet would stop new unclosed rows from entering while preserving the 5 known wrapper reports.

### `noctx` — 263 reports

- `cmd/darkpawns/setup.go:102` — Noise: a literal loopback `net.Listen` checks whether a selected local port is available.
- `cmd/dp-draw-tracer/main.go:159` — Noise: the helper process is coordinated through a pipe and explicitly killed if attach readiness fails.
- `cmd/dp-oracle-diff/listener_ownership_linux.go:78` — Noise: the harness reserves a locally selected loopback port.
- `internal/portable/control.go:47` — Noise: a loopback listener has an explicit stop callback and no DNS lookup to cancel.
- `pkg/session/whod_listener.go:123` — Noise: the listener is owned by the session manager's server lifecycle.

The larger production set also includes SQL calls without context variants. Keep the rule review-driven: use a context where a caller has a cancellation boundary, and keep durable game transactions atomic where cancellation would change their outcome.

### `contextcheck` — 17 reports

- `internal/portable/doctor.go:122` — Noise: the service check's Windows task query uses its own bounded retry budget.
- `internal/portable/lifecycle.go:175` — Noise: another caller of the same bounded service-query chain.
- `internal/portable/lifecycle.go:212` — Noise: readiness diagnostics deliberately use a separate bounded query.
- `internal/portable/run.go:76` — Noise: the control server lifecycle is shut down through its explicit stop callback.
- `internal/portable/service.go:305` — Noise: the task query owns a 15-second timeout and retry policy.

Four of these call sites converge on the same intentionally bounded Windows query. The sample does not justify propagating a shorter caller context into that retry.

### `nilerr` — 16 reports

- `cmd/darkpawns/update.go:123` — Noise: Cobra reports the parse error after the dispatch-only flag pass.
- `cmd/darkpawns/update.go:143` — Noise: a pending update intentionally leaves dispatch with the active updater.
- `cmd/darkpawns/update_presentation.go:202` — Noise: optional release notes degrade to an empty presentation.
- `internal/portable/supervise.go:133` — Noise: update recovery owns the pending-update transition.
- `internal/portable/version_guard.go:68` — Noise: an unorderable rehearsal build is an explicit operator decision.

### `errorlint` — 36 reports

- `cmd/dp-oracle-diff/fault_fixture.go:278` — Noise: the error is included as fixture diagnostic text; the sampled path does not branch on its underlying value.
- `cmd/dp-oracle-diff/listener_ownership_linux.go:134` — Noise: the wait error is logged as a diagnostic string.
- `cmd/dp-release/bundles.go:205` — Noise: `archive/tar.Reader.Next` returns the direct `io.EOF` sentinel.
- `internal/drawcoverage/inventory.go:211` — Noise: the line reader returns the direct `io.EOF` sentinel.
- `internal/portable/lifecycle.go:223` — Noise: the first attempt is explanatory text; the final attempt is already wrapped with `%w`.

### `gosec` — 135 reports

- `internal/portable/service.go:202` (G204) — Noise: call sites use fixed platform command names and validated service arguments; no shell is involved.
- `tools/fnindex/ratchet.go:154` (G304) — Noise: this local analysis tool reads the path selected for its input report.
- `tools/fnindex/main.go:498` (G301) — Noise: the directory holds a generated repository-local function inventory and uses a normal readable mode.
- `pkg/olc/new_zone.go:81` (G306) — Noise: the generated zone file is server-readable and its final permissions follow the process umask.
- `pkg/game/item_donate.go:25` (G104) — Real: a failed inventory rollback discarded its error. The same unchecked fallback pattern appeared at three corpse-transfer sites. PR [#3157](https://github.com/zax0rz/darkpawns/pull/3157) logs each secondary recovery failure and adds a regression test; it does not change player-facing bytes (R1).

The full JSON scan recorded 217 source files with type-check diagnostics: the local gosec/x-tools loader rejected Go 1.27 export data (`export data version 5 is greater than maximum supported version 4`). The CI-style high-only command still exited 0 and printed nothing. Treat the current 135-report count as partial, and require a compatible scanner or a fail-closed load-error check before relying on the high-severity lane.

## Rollout

1. Keep the existing whole-tree `govulncheck` gate.
2. Add `rowserrcheck` and production-only `bodyclose` at once; their scoped baselines are empty.
3. Add `sqlclosecheck`, `noctx`, `contextcheck`, `nilerr`, and `errorlint` with explicit baselines. Every baseline must only shrink, and excludes should name the game-facing packages above.
4. Make the gosec scan fail when package loading or type checking fails. Keep the current high-severity threshold until the scanner can analyze Go 1.27.4 reliably; triage medium and low reports before setting a lower threshold.

This is a proposal only. It does not change `.golangci.yml`, CI workflows, or dependency versions.
