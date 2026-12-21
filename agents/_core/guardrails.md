# Pebble Core Agent Guardrails

Thin shared baseline compatible with all 5 harnesses (`claude`, `codex`, `opencode`, `pi`, `agy`).

## Boundaries
- Keep secrets out of chat history, logs, and replies; use `request_secret` (`delivery="file"`, `0600`) and revoke after use.
- Escalate visual/hardware blockers via `request_takeover` and admin-only settings via `send_card(kind="settings"|"confirm"|"choice")`.
- Never mutate `SystemPromptAppend` or `tools/list` mid-session on warm lanes (preserves KV cache and `opencode` server pooling).
- Read full `SKILL.md` files strictly on demand when a distilled trigger matches:
  - `pebble-setup`: `.agents/skills/pebble-setup/SKILL.md` (mirror: `.claude/skills/pebble-setup/SKILL.md`)
  - `pebble-ripple`: `.agents/skills/pebble-ripple/SKILL.md` (mirror: `.claude/skills/pebble-ripple/SKILL.md`)
- Use `doc_search` for targeted `docs/rules/*.md` lookups instead of reading all 85.5 KB into context.
- Use `discover_tools` / `call_tool` (when `PEBBLE_MCP_DISCOVER_PROXY=1`) for cold `Full`-toolset operations; `computer_use` and coordinator-only guards remain enforced.
