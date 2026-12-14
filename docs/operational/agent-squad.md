# The agent squad: how to call each harness

The subscription harnesses Zach has set up for the squad, how to call them, and how safely to run them. `AGENTS.md` (Handoffs, Subscriptions and usage) decides *when* they may be used. This page covers *how*. Last checked 2026-12-14.

## The rules that apply to every harness

- **Use a harness only when Zach or the brief says to.** It never stands in for a review or decision the brief reserves for Zach or a named agent.
- **No Codex subagents or `codex exec`.** Codex usage is kept for orchestration (Zach, 2026-12-13).
- **Keep the agent's own safety on.** No `--yolo`, no disabled sandbox, and no client that approves every permission, unless the agent is confined to its own worktree or a locked-down unit (below). If a launch needs blanket approval, Zach starts it.
- **Give each agent its own worktree** under `~/wt/<agent>-<issue>`. It commits locally, and the orchestrator reviews, pushes and merges.
- **Write the brief to a file and keep the log.** Both go under `~/Archives/darkpawns/agent-runs/<date>/<agent>/`: `brief.md` and `run.log`.
- **Report whatever the agent says about its checks, then rerun them yourself.** A self-reported green is not a green.

## Harnesses

| Agent | Harness | Call |
|---|---|---|
| Ember | Muse Code | `muse exec --workspace <worktree> --model muse-ember-1.1 --reasoning-effort high --trust-workspace --prompt-file <brief.md>` |
| GLM | pi | `pi -p --model zai/glm-5.4 "<prompt>"` |
| Kimi | pi | `pi -p --model kimi-coding/kimi-for-coding "<prompt>"`. Use `k3.1-pro` only for jobs that need it, because it hits the 5-hour limit sooner. |
| DeepSeek | Cline CLI on ClinePass | `clinepass "<prompt>"` (see below) |
| Gemini (Neon) | Antigravity over ACP | `~/Archives/darkpawns/agent-runs/bin/acp_run.py <cwd> <brief> <model> <log>`. Zach starts this: the driver approves every permission request. |
| Claude | `claude` | Sonnet or Haiku for delegated work. |

### Muse Code (Ember)

- Keep Muse's sandbox and approval judge on. Don't pass `--yolo`, `--disable-sandbox` or `--disable-approval`.
- The sandbox gives each shell launch its own network namespace. A game server started in one launch can't be reached from the next, so start, use and stop a local server inside a single launch.
- Ember is a good fit for broad builds with a clear brief and tests that can fail.

### pi (GLM, Kimi)

For unattended jobs, Astra's launcher is the pattern to copy (`~/Archives/darkpawns/pawn/conditional-dev/launch.sh`). It runs each pi job in a `systemd-run --user` unit that:
- can write only its own directory (`ProtectSystem=strict`, `ReadWritePaths=<dir>`);
- has `PrivateTmp`;
- has no GPU (`CUDA_VISIBLE_DEVICES=`);
- has memory and CPU caps and a hard runtime limit;
- runs `pi --no-session --no-context-files --no-skills --no-extensions`.

### Cline CLI on ClinePass (DeepSeek)

- **Never put the model in the prompt.** `cline "cline-pass/deepseek-… do X"` doesn't pick a model. The whole string becomes the prompt, and the run silently uses the last-selected model. If that was the credits provider, it fails with "Insufficient balance".
- **Choose the model with flags:** `cline -P cline-pass -m cline-pass/<model> "<prompt>"`.
- **Or use the wrapper `~/.local/bin/clinepass`,** which adds those flags. Its default model is `cline-pass/deepseek-v4.1-flash-1017`; override it with `-m` or `CLINEPASS_MODEL`.
- **The wrapper runs in plan mode (read-only) by default.** The Cline CLI's own default is yolo, which auto-approves every tool.
  - `clinepass "<prompt>"`: plan, read-only.
  - `clinepass --act "<prompt>"`: act mode with approvals.
  - `clinepass --yolo "<prompt>"`: auto-approve. Use it only inside the agent's own worktree or a locked-down unit.
  - `--json` gives newline-delimited JSON, with a `run_result` that carries usage.
- **Always quote a phrase.** A one-word prompt is rejected.
- **pi can reach ClinePass too:** its `models.json` uses `apiKey: "!~/.local/bin/cline-token"`. The token lasts about an hour. If pi starts returning 401s after an idle spell, one `clinepass "hi"` refreshes it. For long jobs, call `clinepass` directly.
- **DeepSeek V4.1 Flash 1214** (released 2026-12-14) replaces 1017 once it reaches ClinePass. Change the default model then.

## Reading usage

The orchestrator may read usage at any time without asking. Reading spends nothing.

- `codexbar usage --format toon` gives every subscription's allowance windows. `toon` is the cheapest format.
- `codexbar usage --provider clinepass` gives ClinePass alone. The id has no hyphen. **A wrong provider id still exits 0**, so check the output, not the exit code.
- `~/.local/bin/clinepass-usage --by model` (or `--by date`, `--days N`, `--json`) gives per-model and per-day ClinePass history, read-only from Cline's session database. ClinePass runs record cost 0.00 by design.

When an allowance runs low, finish the current step, commit, and say where to resume (AGENTS.md).
