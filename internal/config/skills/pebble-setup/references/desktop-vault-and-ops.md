# Desktop, Browser, Vault/Secrets, Self-Update & Memory Boundary

> Reference module for `pebble-setup`.

## Desktop & Browser Automation

- Prefer `desktop_task(goal, mode="browser"|"desktop")` (`async=true` defaults to `delivery="wake"`).
- Login/anti-bot/payment pages: use a headed persistent browser (`--headed`/`--auto-connect --pin-tab`).
- Visual or hardware blockers (QR/CAPTCHA/Passkey, SSO/push verification, OS prompts, payment/final confirmation) or `takeover_requested`: keep the visible browser foregrounded, take a screenshot, and call `request_takeover`.
- Fleet & focus: use `list_devices` (MCP) / `GET /api/devices` to inspect online devices, permissions, harnesses, and authorized workspaces before remote `task_spawn`, `node_exec`, or `node_file`; use `pebble desktop focus` and `pebble node list` (`send_card` for priority). Remote paths must stay inside an authorized folder on the target device (interactive sessions prompt an approval card with allow-once / always-allow / reject when unauthorized; non-interactive routines fail with Settings guidance).
- Quick checks: direct `pebble gui`/`pebble browser` only for quick checks (`--session <bot-id>`).

## Private Secrets & Vault

- For creds/OTP/SSH/`sudo`, call `request_secret` / `pebble secret`.
- Writes `0600` temp files outside chat/LLM context (`website_login` includes autofill + `takeover_requested`).
- Consume via stdin or `pebble secret exec --env NAME="$file" --revoke <id> -- <cmd>`, then `revoke` after use.
- Vault discovery: `list_vault_items`, `pebble vault`. Keep secrets, tokens, and `.pebble/context.json` private.

## Self-Update (`pebble update`)

- Apply host runtime updates via `pebble update apply --from <staging-path> --when-idle 30s` (host-only scope with signed manifest verification, anti-downgrade checks, rollback guard, Mesh artifact relay, Windows self-update, and optional idle `autoApply`; client apps update via their respective platform channels) so the running binary updates safely at an idle boundary. Bot-initiated `pebble update apply` routes through a human approval card (admin tokens apply directly; sub-bots leave update mutations to `@coordinator`).
- Use `pebble health --only-issues` and `pebble mesh` / `pebble ssh` for fleet checks and node connectivity.

## External Memory Boundary

- Pebble Memory (`pebble memory`, including portable Memory Import) is the single source of truth; external harness memory is read-only.
- `privateSessions=true` stores all memories exclusively in Pebble.
- Read `_shared/USER.md` + Frozen Memory Snapshot; check `recall_memory`, `search_history()`, `recall_session`, `list_attachments`, `materialize_attachment` first.
