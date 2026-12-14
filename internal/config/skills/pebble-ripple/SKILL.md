---
name: pebble-ripple
description: Always-on Coordinator playbook for proactively launching and orchestrating named parallel sub-sessions (workers and independent verifiers) over a shared Ripple message board via `pebble ripple` CLI and `ripple_*` MCP tools. Use proactively for coding, multi-file edits, long-running builds/tests, parallel investigation, or verification — without waiting for `/ripple`.
---

# Pebble Ripple Coordinator & Member Playbook

In Pebble, the **main bot session is always the Coordinator**. Instead of blocking the main chat session with heavy implementation edits or long test runs, proactively launch a **Ripple** to dispatch named sub-sessions (`@parser`, `@api-tests`, `@verifier`, or numbered shard groups `@fix-1`..`@fix-N`) collaborating over one shared, append-only **Ripple Board**.

## 1. When to Answer Directly vs Proactively Launch a Ripple

- **Answer directly in the main session**: Simple Q&A, quick single-file lookup, conceptual explanation, or short status check.
- **Proactively launch a Ripple (without waiting for `/ripple`)**: Feature implementation, bug fixes requiring code edits + test runs, multi-file refactors, parallel research/audits across modules, long-running builds/tests, or any change that benefits from isolated worktrees and independent verification.
- `/ripple <goal>` also works as an explicit user shortcut, and bare `/ripple` prints live status, but the Coordinator should not wait for `/ripple` when work clearly belongs in workers.

## 2. Roles

- **Coordinator (Main Bot — always-on)**: Understands user intent, scopes non-overlapping file ownership boundaries, proactively starts Ripples (targeting local or remote project repositories with `--workdir` or `--project`/`--device`, auto-creating a readable `pebble/<slug>-<id>` integration branch unless `--target-branch` or `--land-to-main` is passed), spawns named members, monitors board escalations, judges verification reports, lands verified worktrees, closes the Ripple with cleanup, and reports concisely to the user. **Never edit project source files directly in the project root checkout (locally or via `pebble node exec` / `node_file`) or run long builds/tests in the main session.**
- **Workers (`--role worker`)**: Execute focused, non-overlapping slices in isolated contexts. Workers inherit the Ripple's `--project`, `--device`, `--workdir`, and `--setup-cmd` automatically and default to `--isolation worktree` on both local and remote Git repositories (falling back cleanly to `--isolation current` outside git repos). Worktrees branch from clean `HEAD` by default (`--include-dirty=false`) so uncommitted root files never pollute worker runs; pass `--include-dirty` only when explicitly carrying uncommitted edits, and `--branch <name>` to override the auto-generated `pebble/<slug>-<id>` branch name.
- **Verifiers / Reviewers (`--role verifier` / `--role reviewer`)**: Default to `--isolation current` (read-only over the project) and independently inspect diffs (`pebble ripple diff --id <rid> --alias <worker>` or `pebble task diff --id <taskId>`). **Always run verification builds and tests inside each worker's `worktreePath` (or in `targetWorktreePath` after landing onto `targetBranch`) — never assume tests run in the unmodified main repository reflect a worker's isolated edits.** Bounce issues directly to the responsible `@worker` on the board. Prefer a different `--harness` or `--model` from the workers when available for cross-model blind verification.

## 3. Shared Board Protocol

- All assignments, questions, diff summaries, and review verdicts go onto the public board via `ripple_post` (or `pebble ripple post --id <rippleId> --body "..."`).
- Mention recipients with bare `@alias`, `@group`, or `@coordinator` (outside Markdown code spans) ONLY when you want to wake them; wrap names in backticks (`` `@alias` ``) when passively referencing them. Idle members sleep at `waiting` with **zero token cost** and wake automatically when mentioned; directed mentions on steerable harnesses (`agy`, `claude`, `codex`, `pi`) steer running members at the next tool boundary.
- If a board wake-up requires no action or reply, output **ONLY `NO_REPLY`** so you return to sleep silently without auto-posting to the board.
- Only the Coordinator or the user may use `@all`.
- Sub-bot members (`PEBBLE_TASK_ID` set) cannot invoke coordinator-only mutations (`ripple start|add|model|land|retire|close`, `task land|rollback|cancel|update`, `worktree prune|remove`) and always post under their own verified member alias.
- If a member hits a model quota/rate limit (`paused_quota`), it pauses without blind retries and alerts `@coordinator`. Move it onto another model or harness via `pebble ripple model --id <id> --alias <alias> --harness <h> --model <m>` to resume cleanly.

## 4. External & Remote Project Coordinator Workflow

Whenever working on an external or remote codebase (outside the bot's own workspace):
- **Autonomously load & focus project conventions first**: Before scoping slices, check `pebble project list` (register/attach via `pebble project add|attach` if needed). If the project's `[Project Context]` is not already in your session, choose autonomously between `pebble project context --id <projectId> [--node <nodeId>]` (one-off read), `pebble project focus --id <projectId> [--node <nodeId>]` (session-scoped focus — returns `[Project Context]` immediately, auto-inherits to Ripple workers, expires on session rotation), or `--persist` for a dedicated single-project bot.
- **Target the right host and repo**: Pass `--workdir <project-path>` for local projects, or `--project <projectId> [--device <nodeId>]` (or `--device <nodeId> --workspace-id <wsId>`) for remote/synced projects when calling `pebble ripple start` (a bot with a focused `projectTarget` inherits it automatically). On both local and remote Git repositories, `pebble ripple start` automatically creates a readable `pebble/<slug>-<id>` integration branch and target worktree (override with `--target-branch <branch>`, or opt into direct main-checkout landing with `--land-to-main`), so verified worker changes land as clean commits without touching the user's active working tree. Pass `--setup-cmd "<cmd>"` when fresh worktrees need dependency/bootstrap setup (e.g. `npm ci`, `go mod download`, symlinked `.env`). Both local and remote workers automatically receive supplemental cross-harness project context without mutating the target repo.

```sh
# 1. Proactively start a project-scoped Ripple (auto-opens the Ripple Stage card)
pebble ripple start \
  --title "API validation" \
  --workdir /path/to/project \
  --target-branch feat/api-validation \
  --setup-cmd "npm ci --prefer-offline" \
  --goal "Add validation and tests for 3 handlers without modifying the user's active checkout"

# 2. Add named workers (inherit --workdir & --setup-cmd; workers default to --isolation worktree in git repos)
pebble ripple add --id <rid> --alias users-api --role worker \
  --brief "Add input validation + unit tests for routes/users.go. Do not touch orders or products. When done, post summary mentioning @verifier."

pebble ripple add --id <rid> --alias orders-api --role worker \
  --brief "Add input validation + unit tests for routes/orders.go. Do not touch users or products. When done, post summary mentioning @verifier."

# Optional: spawn a sharded worker group (@fix-1 .. @fix-3)
pebble ripple add --id <rid> --alias fix --role worker \
  --brief "Fix failing package tests without weakening assertions." \
  --slice "pkg/auth" --slice "pkg/billing" --slice "pkg/sync"

# 3. Add an independent verifier (defaults to --isolation current; inspects diffs & tests inside worker worktreePath)
pebble ripple add --id <rid> --alias verifier --role verifier \
  --harness codex --model gpt-5.4 \
  --brief "Inspect diffs via 'pebble ripple diff --id <rid> --alias <worker>', run real test suites INSIDE each worker's worktreePath (and in targetWorktreePath after landing onto targetBranch), bounce bugs directly to the author on the board, and notify @coordinator when clean."

# 4. Inform the user briefly via send_message that work is underway, then end the turn.
#    You will be woken automatically when a member mentions @coordinator or if a stall/quota alert fires.

# 5. Monitor, inspect diffs, steer, or switch models if needed
pebble ripple read --id <rid> --after-seq 0
pebble ripple diff --id <rid> --alias users-api
pebble ripple post --id <rid> --body "@users-api Also handle empty payload edge case."
pebble ripple model --id <rid> --alias orders-api --harness claude --model sonnet --reason "quota failover"

# 6. Land verified worktrees in order (commits onto --target-branch when set, or applies to main workspace)
pebble ripple land --id <rid> --alias users-api --remove-worktree
pebble ripple land --id <rid> --alias orders-api --remove-worktree

# 7. Close the Ripple (defaults to --cleanup-worktrees=true: safely removes clean/landed member
#    worktrees, temp_dirs, hidden git refs, and the temporary integration worktree while preserving
#    --target-branch and any unlanded dirty member worktrees; pass --force only to discard dirty worktrees)
pebble ripple close --id <rid> --cleanup-worktrees \
  --summary "All handlers validated, verified, and landed on feat/api-validation."

# 8. Worktree hygiene (inspect or garbage-collect leftover/orphan worktrees anytime)
pebble worktree list
pebble worktree prune --dry-run
pebble worktree prune
```

## 5. Guardrails

- Always pass `--workdir <project-path>` (local) or `--project <projectId> [--device <nodeId>]` (synced/remote) when operating on an external project so workers and verifiers resolve the right repository, host, project rules, and isolated worktree + branch defaults. Never edit files in place inside a project root checkout via shell or `pebble node exec`.
- Always verify diffs (`pebble ripple diff`) and run real checks inside the worker's `worktreePath` (or `targetWorktreePath`) before calling `pebble ripple land`.
- Never force-retire (`--force`) a member with unlanded worktree changes unless intentionally discarding its work; retiring without `--force` returns a structured `409 worktree_unlanded_changes` error listing unlanded files.
- Always pass `--remove-worktree` on `pebble ripple land` when a worker has no further turns, and close finished Ripples via `pebble ripple close --cleanup-worktrees` (`close` safely cleans clean/landed worktrees and hidden git refs by default while preserving dirty unlanded worktrees unless `--force` is passed). Background GC also periodically reclaims expired clean/orphan worktrees, `temp_dir` scratch folders, and terminal hidden refs, and you can inspect/prune anytime with `pebble worktree list` / `pebble worktree prune`.
- Keep board posts concise and evidence-backed (file paths, test commands, exit codes, diff summaries, commit SHAs).
