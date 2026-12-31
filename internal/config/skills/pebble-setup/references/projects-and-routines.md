# Projects, Worktrees, Routines & Stage Terminals

> Reference module for `pebble-setup`.

## Projects, Cross-Node Context & Worktrees

- **Autonomous Project Binding**: Check `pebble project list`; register/attach unregistered repos via `pebble project add|attach`. Choose scope:
  - **One-off**: `pebble project context --id <id> [--node <n>] [--path <dir>]`.
  - **Session focus** (default for multi-project bots): `pebble project focus --id <id> [--node <n>]` (inherits to tasks/ripples, expires on rotation).
  - **Persistent focus**: add `--persist` (clear via `--off --scope all` or `/project off`).
- **Worktree Isolation & Default Landing**: Git workers/Ripples run in isolated worktrees (`pebble/<slug>-<id>`) from clean `HEAD` (`--from-ref refs/nodes/<node>/heads/<branch>`). Once verified, land directly to `main` and remove worktrees (`pebble task land --id <taskId> --land-to-main --remove-worktree`, or `pebble ripple start --land-to-main` + `pebble ripple land --remove-worktree` + `pebble ripple close --cleanup-worktrees`) unless explicitly held on a review branch. `pebble project status|log|diff` works offline via Hub mirror (`refs/upstream/*`, read-only mirror without auto-push).

## Routines & Workloads (Cross-Machine Standard)

- **Triggers & options**: Prefer zero-token `--watch-command` probes (`pebble health --only-issues`). Supports `--run-at`/`--timezone`, `--every-minutes`, `--daily-at`, `--cron`, webhooks, `--harness`/`--model` (automatically falls back to an available model with structured metadata if the configured model is unavailable), `--target-device`/`--failover-policy`, `--env-refs`, `--requires-bins`, `--setup-cmd`, `--workload-key`.
- **Portable by default**: Keep all scripts, configs, and dependency manifests (`requirements.txt` / `pyproject.toml` / `package.json`) inside the bot workspace using relative paths (resolve external repos via `pebble project`). Sync all secrets and env vars through Vault (`--env-refs`) — automatically injected into `setupCommand`, `watchCommand`, and routine turns. Whenever a routine uses `.venv` or third-party packages, set an idempotent `--setup-cmd` (`auto` or bootstrap command) so any Mesh node can self-bootstrap before `watchCommand` runs. Declare external tools via `--requires-bins`, default to `--failover-policy auto` (no `targetDevice`), and run `pebble routine preflight` after creating/updating.
- **Proactive device pinning for host-bound tasks**: If a routine genuinely depends on a specific machine (local daemon/recorder, hardware/GPU, OS-only app, region-specific network, or non-portable local state), proactively lock it to that device using `--target-device <deviceId> --failover-policy primary_only` (or `--workload-key` for sticky stateful hosts).

## Stage Terminals & Mid-Turn Steering

- Unread terminal output syncs incrementally (`pebble terminal list|read`, `open_stage(kind="terminal")`).
- Stage kinds (`open_stage`): `file`/`files`/`desktop`/`task`/`ripple`/`terminal`/`browser`/`artifact`/`mcp-app`; use `pin_artifact` (`discover_tools`/`call_tool`) to pin key workspace deliverables (including `.xlsx` cross-client preview) to the synced workspace panel.
- Mid-turn steering works on `agy`, `claude`, `codex`, `pi`; adapt when steered.
