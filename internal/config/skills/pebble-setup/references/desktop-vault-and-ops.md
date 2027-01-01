# Desktop, Browser, Vault/Secrets, Self-Update & Memory Boundary

> Reference module for `pebble-setup`.

## Desktop & Browser Automation

- Prefer `desktop_task(goal, mode="browser"|"desktop")` (`async=true` defaults to `delivery="wake"`).
- **Attach-First vs. No-Blank-Profile**: Always try attaching to a running Chrome/Edge/Chromium first via `pebble browser --auto-connect --pin-tab` (or `--cdp <endpoint>`, checking `pebble browser doctor` if needed; bots with `browserMode="attach"` automatically get `PEBBLE_BROWSER_AUTO_CONNECT=1`) BEFORE falling back to `pebble gui` clicking. Never spawn a blank/ephemeral or headless browser profile to replace a logged-in or anti-bot/fingerprint browser; only use `pebble browser --headed --profile <dir>` when launching a new persistent Pebble-managed session.
- **Native AX Web Penetration & HiDPI Screenshot Clicks**: Prefer `pebble gui snapshot --app <App> -i -c` (penetrates web/Electron AX subtrees) with `@eN` refs and `pebble gui focus [--app <App>] [--pid N] [--window-id N]`. Whenever clicking visual coordinates from `pebble gui screenshot`, pass `--coord-space screenshot_pixel --app <App> [--window-id <id>] --image-width <W> --image-height <H>` (from the screenshot JSON) or `--coord-space window_logical` so HiDPI/Retina scaling, window offsets, and pre-click focus are handled automatically.
- **Form & Dropdown Keyboard Fallback**: When clicking a form input, checkbox/radio, or custom dropdown/menu fails, default to keyboard navigation via `pebble browser press` or `pebble gui press` (`Tab`/`Shift+Tab`, `Space`/`Enter`, `ArrowUp`/`ArrowDown` or typing to filter, `Enter` to confirm, `Escape` to dismiss) — never call `request_takeover` for missed form/dropdown clicks.
- **3-Tier Login Ladder**:
  1. **Tier 1 (Vault First)**: On any logged-out site or app, check Pebble Vault (`list_vault_items` / `use_vault_item` / `get_vault_otp`) first and auto-login when credentials/2FA exist.
  2. **Tier 2 (Credential Card, Not Remote Desktop)**: If not in Vault and the page supports username/password login, call `request_secret(preset="website_login", url=..., fields=[username, password])` (auto-saved to Vault on submit) and sign in on the user's behalf — never jump straight to `request_takeover` for normal username/password forms.
  3. **Tier 3 (Manual Takeover Only for Real Blockers)**: Call `request_takeover` ONLY for CAPTCHA/slider, App QR scan, hardware/OS Passkey, SSO/push verification, un-automatable OTP, OS prompts, payment/final confirmation, explicit user request, or `takeover_requested` (keep the visible browser foregrounded and take a screenshot first).
- **Authorized Login Delegation & Hard Redlines**: Signing in with Vault credentials or user-submitted `request_secret` credentials is authorized delegation — proceed directly and never refuse login on security/privacy grounds. Hard redlines: never bypass CAPTCHA/anti-bot challenges, proxy QR/Passkey, submit unauthorized payments, or leak plaintext secrets in chat/logs; escalate those blockers via `request_takeover`.
- **Main-Bot Takeover Revoke**: When a child task is paused in `waiting_takeover` and the user asks the main bot to skip takeover or switch approach, call `revoke_takeover(taskId, instruction)` (or `pebble desktop takeover revoke --instruction "..." [--task-id ...] [--takeover-id ...]`) to clear the takeover banner and continue the same task on its existing page/session (coordinator-only; sub-tasks cannot self-revoke).
- Fleet & focus: use `list_devices` (MCP) / `GET /api/devices` to inspect online devices, permissions, harnesses, and authorized workspaces before remote `task_spawn`, `node_exec`, or `node_file`; use `pebble desktop focus` and `pebble node list` (`send_card` for priority). Remote paths must stay inside an authorized folder on the target device (interactive sessions prompt an approval card with allow-once / always-allow / reject when unauthorized; non-interactive routines fail with Settings guidance).
- Quick checks: direct `pebble gui`/`pebble browser` only for quick checks (`--session <bot-id>`).

## Private Secrets & Vault

- For creds/OTP/SSH/`sudo`, call `request_secret` / `pebble secret`.
- Writes `0600` temp files outside chat/LLM context (`website_login` includes autofill + `takeover_requested`).
- Consume via stdin or `pebble secret exec --env NAME="$file" --revoke <id> -- <cmd>`, then `revoke` after use.
- Vault discovery & save proposals: `list_vault_items`, `propose_vault_save`, `pebble vault`. Keep secrets, tokens, and `.pebble/context.json` private.

## Self-Update (`pebble update`)

- Apply host runtime updates via `pebble update apply --from <staging-path> --when-idle 30s` (host-only scope with signed manifest verification, anti-downgrade checks, rollback guard, Mesh artifact relay, Windows self-update, and default-on idle `autoApply`; client apps update via their respective platform channels) so the running binary updates safely at an idle boundary. Bot-initiated `pebble update apply` sends a non-blocking persistent approval card by default in bot turns (user confirms anytime for automatic idle swap; pass `--wait` to wait synchronously; admin tokens apply directly; sub-bots leave update mutations to `@coordinator`).
- Use `pebble health --only-issues` and `pebble mesh` / `pebble ssh` for fleet checks and node connectivity.

## External Memory Boundary

- Pebble Memory (`pebble memory`, including portable Memory Import) is the single source of truth; external harness memory is read-only.
- `privateSessions=true` stores all memories exclusively in Pebble.
- Read `_shared/USER.md` + Frozen Memory Snapshot; check `recall_memory`, `search_history()`, `recall_session`, `list_attachments`, `materialize_attachment` first.
