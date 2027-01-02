---
name: pebble-ripple
description: Coordinator playbook for min-granularity sub-bot dispatch (default 1 task per normal feature/fix; 1-2 lightweight `task_spawn` vs >=3 parallel mandatory single Ripple board via `ripple_start` batch members, `dependsOn` auto-handoff, and cross-repo landing/close). Use proactively for coding, bug fixes, parallel work, and verification.
---

# Pebble Sub-bot & Ripple Coordinator Playbook

In Pebble, the **main bot session is always the Coordinator**. Keep the main conversation responsive while picking the tier that matches the parallel fan-out.

## 1. Minimum Granularity, Right Tier & Anti-Drop Dispatch Rules

- **Minimum Granularity Principle (Default 1 Feature/Fix = 1 Sub-task)**:
  - **Default 1 normal requirement / bug fix = 1 sub-task (`task_spawn`)**: For routine cross-client/full-stack work (e.g., Go backend + Web + Apple + Android), complete all edits, tests, and landing end-to-end inside a **single isolated worktree**. **NEVER** mechanically split one normal feature into separate per-layer/per-client sub-tasks (`backend` + `web` + `apple` + `android` + `batch-merge`), and for **same-repo governance/refactors touching shared core packages/files (e.g., `internal/hub`, `internal/push`)**, **NEVER** split 1:1 per PM checklist item into multiple parallel worktrees — default to **1 cohesive serial task**. Split only when file/package boundaries have **zero overlap**, and cap per-wave fan-out (prefer 1–2 cohesive slices over 4+ overlapping slices followed by Batch Merge).
  - **Split into multiple tasks ONLY when**: (1) executing **multiple independent requirements in parallel**, or (2) tackling a **truly massive or cross-repo epic** with genuinely independent modules.
  - **≥3 parallel tasks MUST consolidate into 1 Ripple board**: Never scatter 3 or more standalone `task_spawn` tasks across the chat stream — group them into a single Ripple (`ripple_start`).
- **Direct reply (no sub-bot)**: Pure Q&A or conceptual explanation requiring **no** code/log/screenshot lookup, command run, or multi-step search.
- **1–2 parallel sub-tasks (`task_spawn` / `pebble task spawn --delivery wake`)**: Any single end-to-end feature/fix (including routine cross-client changes), 1–2 independent requirements, read-only investigation, code/log/CI search, screenshot bug diagnosis, or command run. Dispatch immediately, send a brief ack, and end the main turn so the user's main chat stays unblocked. Each sub-bot runs in isolation (defaulting to a Git worktree on external repos), **finishes automatically**, and wakes you with its result.
- **≥3 parallel sub-tasks for the same goal → Mandatory single Ripple board (`ripple_start` / `pebble ripple start`)**: Whenever dispatching 3 or more parallel sub-tasks (multiple independent items, concurrent research/audits, staged `dependsOn` pipelines, or massive/cross-repo epics), **consolidate them into 1 Ripple board** instead of scattering tasks in chat. First-screen MCP tools (`ripple_start`, `ripple_status`, `ripple_land`, `ripple_close`) are directly available without discovery; `/ripple <goal>` also opens a Ripple explicitly, and bare `/ripple` prints live status.
- **Hard Anti-Drop Rule (No Memo-Only / Verbal Wave Planning)**: When receiving approved requirements or an actionable handoff (from the user or another bot), **NEVER** stop at saving a memory memo (`save_memory`) or verbally outlining "Wave 1 / Wave 2" without creating real tasks:
  - Keep each normal requirement as 1 end-to-end task; spawn independent, non-conflicting items **in parallel in the same turn** via `task_spawn` (`delivery="wake"`) for 1–2 tasks or `ripple_start` for ≥3 parallel tasks.
  - Wire sequential dependencies explicitly via `dependsOn` (`--depends-on <taskId>`) so downstream tasks start automatically once upstream tasks complete.
  - In peer/intake handoff receipts, include the **real spawned task list with actual `taskId`s** (never unspawned placeholders).

```sh
# Lightweight single/pair task (auto-completes and wakes Coordinator with summary)
pebble task spawn \
  --title "Fix login Enter submit" \
  --workdir /path/to/project \
  --delivery wake \
  --prompt "Fix Enter key submission in LoginForm.tsx, run unit tests, and summarize changed files and results."

# Chain a dependent follow-up task explicitly via --depends-on (auto-relays when upstream finishes)
pebble task spawn \
  --title "Verify login E2E after fix" \
  --workdir /path/to/project \
  --delivery wake \
  --depends-on <upstreamTaskId> \
  --prompt "Run login E2E suite after the Enter submit fix and report verification results."

# Default landing once verified: inspect diff, land directly to main, and remove worktree
# (omit --land-to-main ONLY when explicitly asked to hold changes on a feature/review branch)
pebble task diff --id <taskId>
pebble task land --id <taskId> --land-to-main --remove-worktree
```

## 2. Ripple Roles & Coordinator-Driven Review

- **Coordinator (Main Bot — always-on)**: Enforces minimum granularity (keeping each normal feature/fix in 1 task instead of splitting by client/layer), scopes non-overlapping parallel work only for independent requirements or massive/cross-repo epics, launches the Ripple and its initial member DAG in one step, reviews aggregated completion reports (including repo-scoped changed-file lists and overlap alerts), decides whether independent review is needed, lands verified worktrees, closes the Ripple with cleanup, and reports concisely to the user. Delegate all code/log/screenshot investigations, command runs, source edits, and builds/tests to sub-bots (isolated worktrees for edits) so the project root checkout and main session stay clean and immediately responsive.
- **Workers (`role="worker"` / `--role worker`)**: Execute focused, non-overlapping slices in isolated contexts (defaulting to `isolation="worktree"` on Git repos, falling back cleanly to `isolation="current"` outside git repos). Workers **complete automatically (`completed`)** when their turn finishes and their final summary is automatically posted and coalesced to wake `@coordinator` — no manual `ripple_post` ritual required. Give workers end-to-end goals; on credentials, screen blockers, or decisions requiring user input, escalate via `request_secret`, `request_takeover`, `send_card`, a pending approval, or `@coordinator`. If follow-up fixes are needed, re-activate any completed worker (while its worktree exists) via `pebble ripple post --id <rid> --body "@alias ..."` or `pebble task send --id <taskId> --message "..."`.
- **On-Demand Reviewers / Verifiers (`role="reviewer"` / `role="verifier"`)**: Add a reviewer/verifier when a slice touches core capabilities (auth/security, data/migrations, public contracts/protocols, core runtime), spans cross-repo integration, or overlaps across concurrent workers. You can declare it upfront with `dependsOn` so it runs automatically after upstream workers finish, or add it after inspecting changed files — ideally on a different `harness` or `model` with `isolation="current"` to inspect diffs (`pebble ripple diff`) and run tests inside each worker's `worktreePath`.

## 3. Lifecycle, Dependencies & Communication

- **User-Facing Updates**: Follow `PEBBLE.md` IM Reply Style — lead with the plain-language outcome, status, and next step (the sub-bot/Ripple card links to full technical details).
- **Same-Ripple `dependsOn` Auto-Handoff**: Any member in `ripple_start.members` or `ripple_add` (CLI `--depends-on`) can list upstream same-Ripple member aliases in `dependsOn`. Dependent members stay `queued` (`currentAction="waiting_deps"`, `waitingOnDeps=[...]`) with zero turns until every upstream dependency reaches `completed`, then auto-start with an injected `[Upstream Dependencies Completed]` summary containing each upstream member's `workdir`, `worktreePath`, `branch`, `targetBranch`, and output excerpt. Cycles and unknown aliases are rejected upfront before Ripple creation.
- Completion reports and milestone events are recorded on the Ripple timeline automatically; idle completed members cost **zero tokens** and do not trigger stall watchdog noise.
- Mention recipients with bare `@alias` (outside Markdown code spans) ONLY when you want to wake or steer them; wrap names in backticks (`` `@alias` ``) when passively referencing them. Directed mentions on steerable harnesses (`agy`, `claude`, `codex`, `pi`) steer running members at the next tool boundary. Output **ONLY `NO_REPLY`** if a wake-up needs no action or board post.
- If a member hits a model quota/rate limit (`paused_quota`), it pauses without blind retries and alerts `@coordinator`. Move it onto another model or harness via `pebble ripple model --id <id> --alias <alias> --harness <h> --model <m>` (supports all built-in harnesses including `copilot`, `kimi`, `qwen`, `minimax`, plus configured Custom ACP harnesses) to resume cleanly.
- **Role Boundaries**: Sub-bot and cross-bot handoff sessions (`PEBBLE_TASK_ID` set) execute their assigned slice and report back to `@coordinator`; coordinator-only mutations (`ripple_start`/`ripple_add`/`ripple_model`/`ripple_land`/`ripple_retire`/`ripple_close`, `task land|rollback|cancel|update`, `worktree prune|remove`) and user-facing `send_message`/routine/receipt dispatches belong to the Coordinator. If a cross-bot handoff session hits `coordinator_only` on `ripple_start`, use `task_spawn` for 1–2 follow-up tasks or ask the Coordinator/main session via `message_bot`/`@coordinator` to open the Ripple board.

## 4. Parallel Ripple Workflows

Whenever working on an external or remote codebase (outside the bot's own workspace):
- **Autonomously load & focus project conventions first**: Check `pebble project list` (`pebble project add|attach` if unregistered). If `[Project Context]` is not already in your session, choose autonomously between `pebble project context --id <projectId> [--node <nodeId>]` (one-off read), `pebble project focus --id <projectId> [--node <nodeId>]` (session-scoped focus — auto-inherits to sub-bots/workers, expires on rotation), or `--persist` for a dedicated single-project bot.
- **Target the right host and repo**: Pass `workdir` (`--workdir <path>`) for local projects, or `projectId` (`--project <id>`) + optional `deviceId` (`--device <nodeId>`) for remote/synced projects (do **not** pass source-host absolute `workdir` or `state/worktrees/...` paths across hosts, as repo mount paths differ per machine; a bot with a focused `projectTarget` inherits it automatically). Pass `landToMain=true` (`--land-to-main`) by default so verified worktrees merge directly onto `main` without leaving stray integration branches dangling; use `targetBranch` (`--target-branch <branch>`) only when explicitly asked to hold changes on a separate review/PR branch.

### 4.1 One-Step Batch Spawn + `dependsOn` Auto-Handoff (Preferred)

Use first-screen MCP `ripple_start` with `members` to create the Ripple, spawn parallel workers, and wire downstream `dependsOn` handoffs in a single call (pre-validated atomically before creation):

```json
// MCP tool: ripple_start
{
  "title": "Payment & Auth Refactor",
  "workdir": "/path/to/project",
  "landToMain": true,
  "goal": "Implement order export, RBAC middleware, and refund idempotency in parallel, then verify together",
  "members": [
    {
      "alias": "order-export",
      "role": "worker",
      "brief": "Add streaming CSV order export + unit tests under internal/order/. Do not touch auth or payment."
    },
    {
      "alias": "auth-rbac",
      "role": "worker",
      "brief": "Refactor RBAC middleware + unit tests under internal/auth/. Do not touch order or payment."
    },
    {
      "alias": "refund-lock",
      "role": "worker",
      "brief": "Add idempotent refund lock + unit tests under internal/payment/. Do not touch order or auth."
    },
    {
      "alias": "verify-all",
      "role": "verifier",
      "isolation": "current",
      "dependsOn": ["order-export", "auth-rbac", "refund-lock"],
      "brief": "Inspect diffs via 'pebble ripple diff --id <rid> --alias <alias>' and run integration tests across the three slices; report findings to @coordinator."
    }
  ]
}
```

CLI equivalent (one-step `--members-json` / `--members-file`, or incremental `ripple add --depends-on`):

```sh
# 1. Start Ripple + batch members in one command (pass --land-to-main by default so verified edits land on main)
pebble ripple start \
  --title "Payment & Auth Refactor" \
  --workdir /path/to/project \
  --land-to-main \
  --goal "Implement order export, RBAC, and refund lock in parallel, then verify" \
  --members-json '[
    {"alias":"order-export","role":"worker","brief":"Add CSV order export + tests under internal/order/."},
    {"alias":"auth-rbac","role":"worker","brief":"Refactor RBAC middleware + tests under internal/auth/."},
    {"alias":"refund-lock","role":"worker","brief":"Add idempotent refund lock + tests under internal/payment/."},
    {"alias":"verify-all","role":"verifier","isolation":"current","dependsOn":["order-export","auth-rbac","refund-lock"],"brief":"Review all three diffs and run combined tests."}
  ]'

# (Optional) Add a follow-up reviewer/worker later with --depends-on
pebble ripple add --id <rid> --alias review-auth --role reviewer \
  --depends-on auth-rbac --harness codex --model gpt-5.4 \
  --brief "Review @auth-rbac diff via 'pebble ripple diff --id <rid> --alias auth-rbac' and check permission boundaries."

# (Optional) Re-activate a completed worker directly on its existing worktree if review finds issues
pebble ripple post --id <rid> --body "@auth-rbac Please also handle empty-token fallback and add a unit test."
```

### 4.2 Cross-Repo Ripple & Clean Closeout

Within a single Ripple board, individual members can override `projectId` or `workdir` (plus optional `targetBranch`, `landToMain`, `deviceId`, `workspaceId`, `fromRef`). Same-repo members share the Ripple's landing target, while cross-repo members land cleanly onto their own repository's `main` (via `landToMain=true`) or `targetBranch` and trigger repo-scoped overlap checks (so identical relative paths in different repos never false-alarm):

```json
// MCP tool: ripple_start (cross-repo)
{
  "title": "Shared Kit + Hub Sync",
  "goal": "Update shared desktop primitive in pebble-kit, consume it in bot-hub, and verify docs/tests",
  "members": [
    {
      "alias": "kit-core",
      "projectId": "pebble-kit",
      "landToMain": true,
      "brief": "Update desktop frame helper in pebble-kit and run go test ./..."
    },
    {
      "alias": "hub-consumer",
      "projectId": "bot-hub",
      "landToMain": true,
      "dependsOn": ["kit-core"],
      "brief": "Sync updated helper from @kit-core into bot-hub, update callers, and run make check-arch && go test ./internal/desktop/..."
    },
    {
      "alias": "hub-docs",
      "workdir": "/path/to/bot-hub",
      "landToMain": true,
      "brief": "Update architecture docs and changelog notes without touching Go files."
    }
  ]
}
```

Default landing & closeout once verified (first-screen MCP `ripple_land` / `ripple_close`, or CLI):

```sh
# 1. Inspect diffs per member before landing
pebble ripple diff --id <rid> --alias kit-core
pebble ripple diff --id <rid> --alias hub-consumer
pebble ripple diff --id <rid> --alias hub-docs

# 2. Land each verified member directly onto main (or its repo's targetBranch) and remove its worktree
pebble ripple land --id <rid> --alias kit-core --remove-worktree
pebble ripple land --id <rid> --alias hub-consumer --remove-worktree
pebble ripple land --id <rid> --alias hub-docs --remove-worktree

# 3. Close the Ripple cleanly (or call MCP ripple_close; cleans clean/landed worktrees by default,
#    while preserving dirty unlanded worktrees unless forceCleanupWorktrees=true)
pebble ripple close --id <rid> --cleanup-worktrees \
  --summary "All slices verified, landed to main, and worktrees cleaned."
```

## 5. Guardrails

- **Minimum Granularity & Mandatory Ripple Consolidation (≥3)**: Default 1 normal requirement/fix = 1 sub-task (complete routine cross-client edits, tests, and merge in 1 worktree; never split 1 normal item into backend/Web/Apple/Android + batch-merge fragments, and never split same-repo governance/refactors touching shared core packages/files like `internal/hub`/`internal/push` 1:1 per PM checklist item—default 1 cohesive serial task, split only on zero-overlap boundaries and prefer 1–2 cohesive slices over 4+ overlapping slices + Batch Merge). Split only for multiple independent parallel items or truly massive/cross-repo epics, and consolidate ≥3 parallel tasks into 1 Ripple board instead of scattering standalone chat tasks.
- **No Memo-Only / Verbal Wave Planning**: After receiving approved requirements or an actionable handoff, never stop at `save_memory` or a verbal Wave schedule without creating real tasks. Spawn independent, non-conflicting items in parallel this turn (respecting minimum granularity and ≥3 Ripple consolidation), wire sequential dependencies explicitly with `dependsOn` (`--depends-on`), and attach the real spawned task list (with actual `taskId`s) in your intake/handoff receipt.
- **End-to-End Delegation & Escalation**: Give workers complete end-to-end goals so they finish everything their tools can handle. Escalate credentials, screen blockers, or consequential/permission decisions to the user via `request_secret`, `request_takeover`, `send_card`, or a pending approval.
- Always pass `workdir` (`--workdir <project-path>`) or `projectId` (`--project <projectId> [--device <nodeId>]`) when operating on an external project so edits run in isolated worktrees rather than the project root checkout.
- Standalone dev/worktree/project sub-tasks default to and enforce `--delivery wake` (auto-upgrading accidental `receipt`/`silent` to `wake` unless `--allow-non-wake` is explicitly passed) so unlanded changes never get stranded.
- Always inspect diffs (`pebble ripple diff` / `pebble task diff`) before landing, and escalate to an independent reviewer whenever changes touch core capabilities or overlap across parallel workers.
- Retire members without `--force` by default (`409 worktree_unlanded_changes` protects unlanded work); pass `--force` only when intentionally discarding unlanded changes.
- **Default Land-to-Main & Worktree Cleanup**: Once verified (and unless explicitly held for review), land directly onto `main` and remove worktrees so branches never stay stranded mid-air: `pebble task land --id <taskId> --land-to-main --remove-worktree` for standalone tasks, or `ripple_start(landToMain=true)` / `pebble ripple start --land-to-main` + `ripple_land(removeWorktree=true)` / `pebble ripple land --remove-worktree` + `ripple_close` / `pebble ripple close --cleanup-worktrees` for Ripples (dirty unlanded worktrees are preserved unless `forceCleanupWorktrees=true`; if a Ripple used an integration branch, merge it to `main` and clean up before closing). Use `pebble worktree list` / `pebble worktree prune` for worktree hygiene.
