---
name: pebble-ripple
description: Coordinator playbook for lightweight sub-bot dispatch (`pebble task`) and parallel Ripple orchestration (`pebble ripple`) with coordinator-driven risk-based review. Use proactively for coding, bug fixes, parallel edits, and verification — picking the lightest tier that fits.
---

# Pebble Sub-bot & Ripple Coordinator Playbook

In Pebble, the **main bot session is always the Coordinator**. Keep the main conversation responsive while choosing the **lightest execution tier** that matches the task.

## 1. Choose the Right Tier

- **Direct reply (no sub-bot)**: Pure Q&A or conceptual explanation that requires **no** code/log/screenshot lookup, command run, or multi-step search.
- **Single or parallel lightweight tasks (`task_spawn` / `pebble task spawn --delivery wake`)**: **Any** read-only investigation, code/log/CI search, screenshot bug diagnosis, command run, small bug fix, or single-slice edit + test. Dispatch immediately (in parallel for multiple independent questions), send a brief ack, and end the main turn so the user's main chat stays unblocked. The sub-bot runs in isolation (defaulting to a Git worktree on external repos), **finishes automatically**, and wakes you with its result. Reserve Ripples for coordinated multi-slice work.
- **Parallel Ripple (`pebble ripple`)**: Multi-slice parallel implementation, concurrent research/audits across modules, or multi-step work that benefits from shared integration branch targeting and coordinator-managed review. `/ripple <goal>` also opens a Ripple explicitly, and bare `/ripple` prints live status.

```sh
# Lightweight single task (auto-completes and wakes Coordinator with summary)
pebble task spawn \
  --title "Fix login Enter submit" \
  --workdir /path/to/project \
  --delivery wake \
  --prompt "Fix Enter key submission in LoginForm.tsx, run unit tests, and summarize changed files and results."

# Inspect diff & land once satisfied
pebble task diff --id <taskId>
pebble task land --id <taskId> --remove-worktree
```

## 2. Ripple Roles & Coordinator-Driven Review

- **Coordinator (Main Bot — always-on)**: Scopes non-overlapping slices, dispatches parallel workers, reviews aggregated completion reports (including changed-file lists and overlap alerts), decides whether independent review is needed, lands verified worktrees, closes the Ripple with cleanup, and reports concisely to the user. Delegate all code/log/screenshot investigations, command runs, source edits, and builds/tests to sub-bots (isolated worktrees for edits) so the project root checkout and main session stay clean and immediately responsive.
- **Workers (`--role worker`)**: Execute focused, non-overlapping slices in isolated contexts (defaulting to `--isolation worktree` on Git repos, falling back cleanly to `--isolation current` outside git repos). Workers **complete automatically (`completed`)** when their turn finishes and their final summary is automatically posted and coalesced to wake `@coordinator` — no manual `ripple_post` ritual required. Give workers end-to-end goals; on credentials, screen blockers, or decisions requiring user input, escalate via `request_secret`, `request_takeover`, `send_card`, a pending approval, or `@coordinator`. If follow-up fixes are needed, the Coordinator can re-activate any completed worker (while its worktree exists) via `pebble ripple post --id <rid> --body "@alias ..."` or `pebble task send --id <taskId> --message "..."`.
- **On-Demand Reviewers (`--role reviewer` / `--role verifier`)**: Add `--role reviewer` only when a slice touches core capabilities (auth/security, data/migrations, public contracts/protocols, core runtime) or when changes overlap across concurrent workers. The Coordinator decides upfront or after inspecting workers' changed files, ideally running the reviewer on a different `--harness` or `--model` with `--isolation current` to inspect diffs (`pebble ripple diff`) and run tests inside each worker's `worktreePath`, reporting findings back to `@coordinator`.

## 3. Lifecycle & Communication

- **User-Facing Updates**: Follow `PEBBLE.md` IM Reply Style — lead with the plain-language outcome, status, and next step (the sub-bot/Ripple card links to full technical details).
- Completion reports and milestone events are recorded on the Ripple timeline automatically; idle completed members cost **zero tokens** and do not trigger stall watchdog noise.
- Mention recipients with bare `@alias` (outside Markdown code spans) ONLY when you want to wake or steer them; wrap names in backticks (`` `@alias` ``) when passively referencing them. Directed mentions on steerable harnesses (`agy`, `claude`, `codex`, `pi`) steer running members at the next tool boundary. Output **ONLY `NO_REPLY`** if a wake-up needs no action or board post.
- If a member hits a model quota/rate limit (`paused_quota`), it pauses without blind retries and alerts `@coordinator`. Move it onto another model or harness via `pebble ripple model --id <id> --alias <alias> --harness <h> --model <m>` (supports all built-in harnesses including `copilot`, `kimi`, `qwen`, `minimax`, plus configured Custom ACP harnesses) to resume cleanly.
- **Role Boundaries**: Sub-bot members (`PEBBLE_TASK_ID` set) execute their assigned slice and report back to `@coordinator`; coordinator-only mutations (`ripple start|add|model|land|retire|close`, `task land|rollback|cancel|update`, `worktree prune|remove`) and user-facing `send_message`/routine/receipt dispatches belong to the Coordinator.

## 4. Parallel Ripple Workflow

Whenever working on an external or remote codebase (outside the bot's own workspace):
- **Autonomously load & focus project conventions first**: Check `pebble project list` (`pebble project add|attach` if unregistered). If `[Project Context]` is not already in your session, choose autonomously between `pebble project context --id <projectId> [--node <nodeId>]` (one-off read), `pebble project focus --id <projectId> [--node <nodeId>]` (session-scoped focus — auto-inherits to sub-bots/workers, expires on rotation), or `--persist` for a dedicated single-project bot.
- **Target the right host and repo**: Pass `--workdir <project-path>` for local projects, or `--project <projectId> [--device <nodeId>]` for remote/synced projects (a bot with a focused `projectTarget` inherits it automatically). On Git repos, `pebble ripple start` creates a readable `pebble/<slug>-<id>` integration branch unless `--target-branch` or `--land-to-main` is passed.

```sh
# 1. Start a Ripple for parallel slices
pebble ripple start \
  --title "Payment & Auth Refactor" \
  --workdir /path/to/project \
  --target-branch feat/payment-auth \
  --goal "Implement order export, refund idempotency, and RBAC middleware in parallel"

# 2. Dispatch parallel workers (each auto-completes and wakes @coordinator with changed files)
pebble ripple add --id <rid> --alias order-export --role worker \
  --brief "Add streaming CSV order export + unit tests under internal/order/. Do not touch auth or payment."

pebble ripple add --id <rid> --alias auth-rbac --role worker \
  --brief "Refactor RBAC middleware + unit tests under internal/auth/. Do not touch order or payment."

pebble ripple add --id <rid> --alias refund-lock --role worker \
  --brief "Add idempotent refund lock + unit tests under internal/payment/. Do not touch order or auth."

# 3. End your turn; you wake automatically with a coalesced progress + changed-files summary.

# 4. Assess risk yourself: if a slice touches core logic (e.g. auth-rbac) or overlaps files,
#    dispatch an on-demand reviewer (optionally on a different model/harness):
pebble ripple add --id <rid> --alias review-auth --role reviewer \
  --harness codex --model gpt-5.4 \
  --brief "Review @auth-rbac diff via 'pebble ripple diff --id <rid> --alias auth-rbac' and run tests inside its worktreePath. Check permission boundaries and fallback paths, then summarize findings for @coordinator."

# 5. If review finds issues, re-activate the completed worker directly on its existing worktree:
pebble ripple post --id <rid> --body "@auth-rbac Please also handle empty-token fallback and add a unit test."

# 6. Land verified worktrees and close cleanly:
pebble ripple land --id <rid> --alias order-export --remove-worktree
pebble ripple land --id <rid> --alias auth-rbac --remove-worktree
pebble ripple land --id <rid> --alias refund-lock --remove-worktree
pebble ripple close --id <rid> --cleanup-worktrees \
  --summary "All three slices completed, core auth changes independently reviewed, landed on feat/payment-auth."
```

## 5. Guardrails

- **End-to-End Delegation & Escalation**: Give workers complete end-to-end goals so they finish everything their tools can handle. Escalate credentials, screen blockers, or consequential/permission decisions to the user via `request_secret`, `request_takeover`, `send_card`, or a pending approval.
- Always pass `--workdir <project-path>` (local) or `--project <projectId> [--device <nodeId>]` (synced/remote) when operating on an external project so edits run in isolated worktrees rather than the project root checkout.
- Standalone dev/worktree/project sub-tasks default to and enforce `--delivery wake` (auto-upgrading accidental `receipt`/`silent` to `wake` unless `--allow-non-wake` is explicitly passed) so unlanded changes never get stranded.
- Always inspect diffs (`pebble ripple diff` / `pebble task diff`) before landing, and escalate to an independent reviewer whenever changes touch core capabilities or overlap across parallel workers.
- Retire members without `--force` by default (`409 worktree_unlanded_changes` protects unlanded work); pass `--force` only when intentionally discarding unlanded changes.
- Always pass `--remove-worktree` on `land` when done, and close finished Ripples via `pebble ripple close --cleanup-worktrees`. Use `pebble worktree list` / `pebble worktree prune` for worktree hygiene.
