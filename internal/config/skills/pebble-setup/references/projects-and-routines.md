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
- **Portable by default (Synced Scripts)**: Keep all routine scripts inside the synced workspace directories — `scripts/` (bot-local) or `_shared/scripts/` (team-shared, accessible via relative path `_shared/scripts/...` or `$PEBBLE_SCRIPTS_DIR` / `$PEBBLE_SHARED_SCRIPTS_DIR`) — along with dependency manifests (`requirements.txt` / `pyproject.toml` / `package.json`). Pebble syncs `workspaces/**` across all hosts with executable bits (`+x`) preserved so any online host can take over seamlessly after failover. Never put general routine scripts under host-private directories (`~/`, `$HOME/`, `/home/<user>/`, `/Users/<user>/`) or SSH back to a single machine in `watchCommand`/`setupCommand` — server validation blocks unsynced host-local paths and SSH commands on unpinned/`auto` routines. Sync all secrets and env vars through Vault (`--env-refs`), set an idempotent `--setup-cmd` (`auto` or bootstrap command) when `.venv`/third-party packages are used, declare external binaries via `--requires-bins`, default to `--failover-policy auto` (no `targetDevice`), and run `pebble routine preflight` after creating/updating.
- **Explicit host pinning for hardware/host-bound tasks**: If a routine genuinely depends on a specific machine (local daemon/recorder, dedicated/anti-detect browser, local Xcode/GPU, OS-only app, region-specific network, or non-portable local state), explicitly pin it with `--target-device <deviceId>` (defaults `--failover-policy` to `primary_only`, or pass `--workload-key` for sticky stateful hosts). When the pinned host is offline, Pebble skips the run quietly with a clear target-offline status instead of failing over to another host.

## Stage Terminals & Mid-Turn Steering

- Unread terminal output syncs incrementally (`pebble terminal list|read`, `open_stage(kind="terminal")`).
- Stage kinds (`open_stage`): `file`/`files`/`desktop`/`task`/`ripple`/`terminal`/`browser`/`artifact`/`mcp-app`; use `pin_artifact` (`discover_tools`/`call_tool`) to pin key workspace deliverables (including `.xlsx` cross-client preview) to the synced workspace panel.
- Mid-turn steering works on `agy`, `claude`, `codex`, `pi`; adapt when steered.
