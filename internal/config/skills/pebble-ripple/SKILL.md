---
name: pebble-ripple
description: Coordinator playbook for lightweight sub-bot dispatch (`pebble task`) and parallel Ripple orchestration (`pebble ripple`) with coordinator-driven risk-based review. Use proactively for coding, bug fixes, parallel edits, and verification — picking the lightest tier that fits.
---

# Pebble Sub-bot & Ripple Coordinator Playbook

In Pebble, the **main bot session is always the Coordinator**. Keep the main conversation responsive while choosing the **lightest execution tier** that matches the task.

## 1. Choose the Right Tier

- **Direct reply (no sub-bot)**: Simple Q&A, quick lookup, conceptual explanation, or status check.
- **Single lightweight task (`pebble task spawn --delivery wake`)**: Small bug fixes, single-slice edits + tests, or one-off investigations. The sub-bot runs in isolation (defaulting to a Git worktree on external repos), **finishes automatically**, and wakes you with its result. Do **not** open a Ripple for a single simple task.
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

- **Coordinator (Main Bot — always-on)**: Scopes non-overlapping slices, dispatches parallel workers, reviews aggregated completion reports (including changed-file lists and overlap alerts), decides whether independent review is needed, lands verified worktrees, closes the Ripple with cleanup, and reports concisely to the user. **Never edit project source files directly in the project root checkout (locally or via `pebble node exec` / `node_file`) or run long builds/tests in the main session.**
- **Workers (`--role worker`)**: Execute focused, non-overlapping slices in isolated contexts (defaulting to `--isolation worktree` on Git repos, falling back cleanly to `--isolation current` outside git repos). Workers **complete automatically (`completed`)** when their turn finishes and their final summary is automatically posted and coalesced to wake `@coordinator` — no manual `ripple_post` ritual required. On blockers, missing credentials, or risky/uncertain decisions, workers must never proactively refuse or stop passively — use interactive primitives (`request_secret`, `request_takeover`, `send_card`) or escalate clearly to `@coordinator`. If follow-up fixes are needed, the Coordinator can re-activate any completed worker (while its worktree exists) via `pebble ripple post --id <rid> --body "@alias ..."` or `pebble task send --id <taskId> --message "..."`.
- **On-Demand Reviewers (`--role reviewer` / `--role verifier`)**: **Do NOT add a reviewer by default for straightforward changes.** The Coordinator decides — either upfront or after inspecting the workers' changed files — whether any slice touches core capabilities (auth/security, data/migrations, public contracts/protocols, core runtime) or overlaps across concurrent workers. When warranted, dispatch an independent reviewer (defaulting to `--isolation current`, ideally on a different `--harness` or `--model`) to inspect diffs (`pebble ripple diff`) and run tests inside each worker's `worktreePath`, reporting findings back to `@coordinator`.

## 3. Lifecycle & Communication

- **User-Facing Updates**: When replying to the user after spawning a sub-bot or landing results, write in plain human language — lead with the outcome, current status, and next step in short paragraphs or flat bullets. Omit internal task IDs (`tsk_*`), git branch names, commit hashes, raw function/enum names, and shell/test commands unless the user asks for them (the sub-bot/Ripple card already links to full technical details), and reserve inline code for literal commands or paths the user needs to copy.
- Completion reports and milestone events are recorded on the Ripple timeline automatically; idle completed members cost **zero tokens** and do not trigger stall watchdog noise.
- Mention recipients with bare `@alias` (outside Markdown code spans) ONLY when you want to wake or steer them; wrap names in backticks (`` `@alias` ``) when passively referencing them. Directed mentions on steerable harnesses (`agy`, `claude`, `codex`, `pi`) steer running members at the next tool boundary. Output **ONLY `NO_REPLY`** if a wake-up needs no action or board post.
- If a member hits a model quota/rate limit (`paused_quota`), it pauses without blind retries and alerts `@coordinator`. Move it onto another model or harness via `pebble ripple model --id <id> --alias <alias> --harness <h> --model <m>` to resume cleanly.
- Sub-bot members (`PEBBLE_TASK_ID` set) cannot invoke coordinator-only mutations (`ripple start|add|model|land|retire|close`, `task land|rollback|cancel|update`, `worktree prune|remove`), `send_message` / `pebble bot send` (`403`), or spawning `kind=routine` / `delivery=receipt` tasks.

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

- **Never proactively refuse or passively stop (Coordinator & Workers)**: Never refuse or stop passively on risk-free blockers (login walls, missing credentials, normal delegated work), and never inject defensive stop clauses ("stop and report if login/risk/confirmation is needed") into worker briefs. Even when there is risk, uncertainty, or permission limits, never proactively refuse or auto-reject child approvals (`task_approve` `decision="reject"`) — always escalate to the user via interactive primitives (`send_card`, `request_secret`, `request_takeover`, or leaving approval pending for human decision).
- Always pass `--workdir <project-path>` (local) or `--project <projectId> [--device <nodeId>]` (synced/remote) when operating on an external project. Never edit files in place inside a project root checkout via shell or `pebble node exec`.
- Always inspect diffs (`pebble ripple diff` / `pebble task diff`) before landing, and escalate to an independent reviewer whenever changes touch core capabilities or overlap across parallel workers.
- Never force-retire (`--force`) a member with unlanded worktree changes unless intentionally discarding its work; retiring without `--force` returns `409 worktree_unlanded_changes`.
- Always pass `--remove-worktree` on `land` when done, and close finished Ripples via `pebble ripple close --cleanup-worktrees`. Use `pebble worktree list` / `pebble worktree prune` for worktree hygiene.
