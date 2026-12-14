#!/usr/bin/env python3

from __future__ import annotations

import argparse
import base64
import hashlib
import json
import os
import re
import secrets
import signal
import socket
import sqlite3
import struct
import subprocess
import sys
import time
import urllib.error
import urllib.parse
import urllib.request
import zlib
from datetime import datetime, timedelta, timezone
from pathlib import Path
from typing import Any

FORBIDDEN_DEFAULT_PORT = 3789
PNG_MAGIC = b"\x89PNG\r\n\x1a\n"
MIN_PNG_BYTES = 1024
VALID_PRESETS = ("chat", "settings", "stage", "full")

VALID_MEDIA_ID_RE = re.compile(r"^med_[0-9]+_[a-f0-9]+(\.[a-z0-9]{1,12})?$")

REQUIRED_DB_TABLES = (
    "meta",
    "sessions",
    "messages",
    "messages_fts",
    "routine_runs",
    "memory_docs",
    "memory_chunks",
    "memory_fts_uni",
    "memory_fts_tri",
    "bot_tasks",
    "bot_task_events",
    "ripples",
    "ripple_posts",
    "bot_stage_latest",
    "cache_window_profiles",
    "cache_window_observations",
    "context_rotations",
)


def iso_utc(dt: datetime) -> str:
    return dt.astimezone(timezone.utc).strftime("%Y-%m-%dT%H:%M:%SZ")


def pick_free_port(host: str = "127.0.0.1") -> int:
    if host not in ("127.0.0.1", "localhost", "::1"):
        raise ValueError(f"regression sandbox must bind loopback only, got host={host!r}")
    for _ in range(32):
        with socket.socket(socket.AF_INET, socket.SOCK_STREAM) as s:
            s.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
            s.bind((host, 0))
            port = int(s.getsockname()[1])
            if port != FORBIDDEN_DEFAULT_PORT and port > 1024:
                return port
    raise RuntimeError("unable to allocate a free loopback port")


def wait_port_free(port: int, host: str = "127.0.0.1", timeout: float = 5.0) -> bool:
    deadline = time.monotonic() + timeout
    while time.monotonic() < deadline:
        with socket.socket(socket.AF_INET, socket.SOCK_STREAM) as s:
            s.settimeout(0.2)
            if s.connect_ex((host, port)) != 0:
                return True
        time.sleep(0.1)
    return False


def is_loopback_url(raw_url: str) -> bool:
    parsed = urllib.parse.urlparse(raw_url.strip())
    if parsed.scheme not in ("http", "https"):
        return False
    host = (parsed.hostname or "").lower()
    return host in ("127.0.0.1", "localhost", "::1")


def validate_sandbox_dir(target_dir: Path) -> Path:
    resolved = target_dir.resolve()
    if (resolved / "go.mod").exists() or (resolved / ".git").exists():
        raise ValueError(
            f"refusing to seed into a git/Go repository directory: {resolved}"
        )
    if resolved == Path("/") or resolved == Path.home():
        raise ValueError(f"refusing to use unsafe sandbox directory: {resolved}")
    return resolved


def _sha256_bytes(data: bytes) -> str:
    return hashlib.sha256(data).hexdigest()


def _write_text_file(path: Path, text: str) -> None:
    path.parent.mkdir(parents=True, exist_ok=True)
    path.write_text(text, encoding="utf-8")


def _write_bytes_file(path: Path, data: bytes) -> None:
    path.parent.mkdir(parents=True, exist_ok=True)
    path.write_bytes(data)


def _png_chunk(chunk_type: bytes, data: bytes) -> bytes:
    crc = zlib.crc32(chunk_type + data) & 0xFFFFFFFF
    return struct.pack(">I", len(data)) + chunk_type + data + struct.pack(">I", crc)


def _parse_hex_rgb(hex_color: str, default: tuple[int, int, int]) -> tuple[int, int, int]:
    raw = hex_color.strip().lstrip("#")
    if len(raw) == 6:
        try:
            return (int(raw[0:2], 16), int(raw[2:4], 16), int(raw[4:6], 16))
        except ValueError:
            return default
    return default


def make_png_bytes(
    width: int = 96,
    height: int = 64,
    bg_rgb: tuple[int, int, int] = (30, 58, 76),
    accent_rgb: tuple[int, int, int] = (122, 170, 152),
) -> bytes:
    w = max(8, min(512, int(width)))
    h = max(8, min(512, int(height)))
    br, bg, bb = bg_rgb
    ar, ag, ab = accent_rgb

    rows = bytearray()
    border = 3
    for y in range(h):
        rows.append(0)
        for x in range(w):
            in_border = x < border or y < border or x >= w - border or y >= h - border
            in_card = (
                w // 6 <= x < (5 * w) // 6
                and h // 4 <= y < (3 * h) // 4
                and ((x + y) % 12 < 5 or y < h // 3 + 4)
            )
            if in_border or in_card:
                r, g, b = ar, ag, ab
            else:
                delta = ((x * 24) // w) + ((y * 18) // h) - 18
                r = max(0, min(255, br + delta))
                g = max(0, min(255, bg + delta))
                b = max(0, min(255, bb + delta))
            rows.extend((r, g, b))

    ihdr = struct.pack(">IIBBBBB", w, h, 8, 2, 0, 0, 0)
    idat = zlib.compress(bytes(rows), level=6)
    return (
        PNG_MAGIC
        + _png_chunk(b"IHDR", ihdr)
        + _png_chunk(b"IDAT", idat)
        + _png_chunk(b"IEND", b"")
    )


def load_fixture_overlay(fixture: Path | str | dict[str, Any] | None) -> dict[str, Any]:
    if fixture is None or fixture == "":
        return {}
    if isinstance(fixture, dict):
        return dict(fixture)
    path = Path(fixture)
    if not path.is_file():
        raise FileNotFoundError(f"fixture file not found: {path}")
    try:
        parsed = json.loads(path.read_text(encoding="utf-8"))
    except json.JSONDecodeError as exc:
        raise ValueError(f"invalid fixture JSON in {path}: {exc}") from exc
    if not isinstance(parsed, dict):
        raise ValueError(f"fixture JSON in {path} must be a JSON object")
    return parsed


def _normalize_fixture_bot(raw: dict[str, Any]) -> dict[str, Any]:
    bot_id = str(raw.get("id", "")).strip()
    if not bot_id:
        raise ValueError("fixture bot entry requires non-empty 'id'")
    bot: dict[str, Any] = {
        "id": bot_id,
        "name": str(raw.get("name") or bot_id),
        "description": str(raw.get("description") or f"Fixture bot {bot_id}"),
        "avatar": str(raw.get("avatar") or "pebble-2"),
        "color": str(raw.get("color") or "#7aaa98"),
        "workspace": str(raw.get("workspace") or f"./workspaces/{bot_id}"),
        "harness": str(raw.get("harness") or "opencode"),
        "model": str(raw.get("model") or "anthropic/claude-sonnet-4"),
        "permissionMode": str(raw.get("permissionMode") or "auto"),
        "schedules": list(raw.get("schedules") or []),
    }
    for k, v in raw.items():
        if k not in bot:
            bot[k] = v
    return bot


def _build_config(
    port: int, token: str, fixture_data: dict[str, Any] | None = None
) -> dict[str, Any]:
    http_cfg: dict[str, Any] = {
        "enabled": True,
        "host": "127.0.0.1",
        "port": port,
    }
    if token:
        http_cfg["apiToken"] = token

    bots: list[dict[str, Any]] = [
        {
            "id": "assistant",
            "name": "Pebble Assistant",
            "description": "General engineering assistant for UI regression verification",
            "avatar": "pebble-1",
            "color": "#7aaa98",
            "workspace": "./workspaces/assistant",
            "harness": "opencode",
            "model": "anthropic/claude-sonnet-4",
            "permissionMode": "auto",
            "schedules": [
                {
                    "id": "daily-digest",
                    "name": "Daily Digest",
                    "dailyAt": "09:00",
                    "prompt": "Summarize yesterday's workspace changes.",
                    "mainDelivery": "receipt",
                    "enabled": False,
                }
            ],
        },
        {
            "id": "coder",
            "name": "Code Reviewer",
            "description": "Focused code review & static analysis bot",
            "avatar": "pebble-3",
            "color": "#5b8def",
            "workspace": "./workspaces/coder",
            "harness": "claude",
            "model": "claude-sonnet-4",
            "permissionMode": "ask",
            "schedules": [
                {
                    "id": "nightly-audit",
                    "name": "Nightly Audit",
                    "cron": "0 2 * * *",
                    "prompt": "Audit pending diffs for error handling regressions.",
                    "harness": "codex",
                    "model": "gpt-5.3-codex",
                    "mainDelivery": "none",
                    "enabled": False,
                }
            ],
        },
    ]

    if fixture_data:
        extra_bots = fixture_data.get("bots") or []
        if not isinstance(extra_bots, list):
            raise ValueError("fixture 'bots' must be a list")
        idx_by_id = {b["id"]: i for i, b in enumerate(bots)}
        for raw_bot in extra_bots:
            if not isinstance(raw_bot, dict):
                raise ValueError("each entry in fixture 'bots' must be an object")
            norm = _normalize_fixture_bot(raw_bot)
            if norm["id"] in idx_by_id:
                bots[idx_by_id[norm["id"]]] = norm
            else:
                idx_by_id[norm["id"]] = len(bots)
                bots.append(norm)

    return {
        "defaultHarness": "opencode",
        "defaultPermissionMode": "auto",
        "defaultModel": "anthropic/claude-sonnet-4",
        "onboardingCompleted": True,
        "sharedDir": "./workspaces/_shared",
        "stateFile": "./state/sessions.json",
        "messagesDir": "./state/messages",
        "http": http_cfg,
        "desktop": {
            "mode": "auto",
            "autoInstall": False,
        },
        "push": {
            "enabled": False,
        },
        "memory": {
            "enabled": True,
            "coexistence": "isolated",
            "snapshotMaxChars": 12000,
            "disableClaudeAutoMemory": True,
            "dream": {
                "enabled": False,
                "dailyAt": "03:30",
                "minNewMessages": 4,
            },
            "embedding": {
                "enabled": False,
                "provider": "custom",
            },
        },
        "sessionContext": {
            "autoRotate": False,
            "recentMessages": 16,
            "minRotateTokens": 24000,
            "seedMaxChars": 28000,
            "fallbackTtlSec": 300,
            "showContextStats": True,
            "contextWindowTokens": 300000,
            "autoCompact": False,
            "autoCompactThresholdPct": 75,
        },
        "bots": bots,
    }


def _safe_under(base_dir: Path, rel_path: str) -> Path:
    base_resolved = base_dir.resolve()
    cleaned = rel_path.strip().lstrip("/")
    if not cleaned:
        raise ValueError("workspace file path cannot be empty")
    candidate = (base_resolved / cleaned).resolve()
    try:
        candidate.relative_to(base_resolved)
    except ValueError as exc:
        raise ValueError(
            f"fixture workspace file path escapes sandbox workspaces dir: {rel_path!r}"
        ) from exc
    return candidate


def _seed_workspaces(
    root: Path,
    preset: str,
    cfg: dict[str, Any],
    fixture_data: dict[str, Any] | None = None,
) -> list[Path]:
    created: list[Path] = []
    workspaces_root = root / "workspaces"
    workspaces_root.mkdir(parents=True, exist_ok=True)

    readme_assistant = """# Pebble Regression Workspace

Representative workspace fixture seeded by `scripts/regression_seed.py`.

## Verification Checklist

| Area | Viewport / Tier | Status |
| --- | --- | --- |
| Chat Bubbles & Markdown | Wide 1440px / Narrow 390px | Ready |
| Inspector & Bot Info | 320pt Inspector / 375pt Sheet | Ready |
| Settings & Context Stats | Dark / Light | Ready |

```bash
./scripts/ui-regress.sh --auto-sandbox --targets web --routes bot/assistant,settings/general
```
"""

    sample_go = """package sample

import (
\t"context"
\t"fmt"
\t"time"
)

// ProbeResult captures a synthetic health check timing sample.
type ProbeResult struct {
\tTarget    string
\tLatencyMs int64
\tHealthy   bool
}

// RunProbe simulates a fast loopback readiness check for regression previews.
func RunProbe(ctx context.Context, target string) (ProbeResult, error) {
\tstart := time.Now()
\tselect {
\tcase <-ctx.Done():
\t\treturn ProbeResult{}, fmt.Errorf("probe %s cancelled: %w", target, ctx.Err())
\tdefault:
\t\treturn ProbeResult{
\t\t\tTarget:    target,
\t\t\tLatencyMs: time.Since(start).Milliseconds() + 12,
\t\t\tHealthy:   true,
\t\t}, nil
\t}
}
"""

    notes_txt = """Regression Fixture Notes
========================
- Isolated loopback port (never 3789)
- Background auto-rotation, memory dream, and cache probes disabled
- Safe deterministic test content (no user secrets)
"""

    arch_md = """# Stage Architecture Notes

1. Workspace file browser lists relative files under each bot workspace.
2. File preview renders Markdown, source code, and plain text safely.
3. Stage jump cards persist the latest reference in `bot_stage_latest`.
4. Sub-bot tasks and Ripple boards open directly via `panel=stage&kind=task|ripple`.
"""

    for bot_id in ("assistant", "coder"):
        ws = workspaces_root / bot_id
        for rel, body in (
            ("README.md", readme_assistant),
            ("sample.go", sample_go),
            ("notes.txt", notes_txt),
        ):
            p = ws / rel
            _write_text_file(p, body)
            created.append(p)
        if preset in ("stage", "full"):
            p = ws / "docs" / "architecture.md"
            _write_text_file(p, arch_md)
            created.append(p)

    for bot in cfg.get("bots") or []:
        ws_rel = str(bot.get("workspace") or "").strip()
        if ws_rel:
            ws_dir = (root / ws_rel).resolve()
            try:
                ws_dir.relative_to(root.resolve())
                ws_dir.mkdir(parents=True, exist_ok=True)
            except ValueError:
                pass

    user_md = workspaces_root / "_shared" / "USER.md"
    _write_text_file(
        user_md,
        "# User Profile (Regression Fixture)\n\n"
        "- Prefer concise, direct responses without filler.\n"
        "- Always verify both light and dark themes on wide and narrow viewports.\n",
    )
    created.append(user_md)

    if fixture_data and "workspaceFiles" in fixture_data:
        raw_files = fixture_data["workspaceFiles"]
        if isinstance(raw_files, dict):
            for rel_path, content in raw_files.items():
                dest = _safe_under(workspaces_root, str(rel_path))
                _write_text_file(dest, str(content))
                created.append(dest)
        elif isinstance(raw_files, list):
            for entry in raw_files:
                if not isinstance(entry, dict):
                    raise ValueError("each entry in fixture 'workspaceFiles' must be an object")
                rel_path = str(entry.get("path") or "").strip()
                bot_id = str(entry.get("botId") or entry.get("bot_id") or "").strip()
                content = str(entry.get("content", ""))
                base = (workspaces_root / bot_id) if bot_id else workspaces_root
                dest = _safe_under(base, rel_path)
                _write_text_file(dest, content)
                created.append(dest)
        else:
            raise ValueError("fixture 'workspaceFiles' must be a list or object")

    return created


def _seed_stage_worktree(root: Path) -> dict[str, str]:
    repo_dir = (root / "workspaces" / "assistant").resolve()
    target_branch = "pebble/rpl_regress_1"
    wt_branch = "pebble/rpl_regress_1-parser"
    wt_path = (root / "state" / "worktrees" / "tsk_regress_parser").resolve()
    result = {
        "workdir": str(repo_dir),
        "repo_root": str(repo_dir),
        "target_branch": target_branch,
        "worktree_branch": wt_branch,
        "worktree_path": str(wt_path),
        "base_ref": "",
    }
    if not repo_dir.is_dir():
        return result

    git_env = dict(os.environ)
    git_env["GIT_CONFIG_GLOBAL"] = os.devnull
    git_env["GIT_CONFIG_SYSTEM"] = os.devnull
    git_env["GIT_TERMINAL_PROMPT"] = "0"

    def run_git(cwd: Path, *args: str) -> subprocess.CompletedProcess[str]:
        return subprocess.run(
            [
                "git",
                "-c",
                "user.name=Pebble Regression",
                "-c",
                "user.email=regression@pebble.local",
                "-c",
                "commit.gpgsign=false",
                "-c",
                "init.defaultBranch=main",
                *args,
            ],
            cwd=str(cwd),
            env=git_env,
            capture_output=True,
            text=True,
            check=False,
        )

    try:
        if not (repo_dir / ".git").exists():
            if run_git(repo_dir, "init").returncode != 0:
                return result
            run_git(repo_dir, "add", "-A")
            if run_git(repo_dir, "commit", "-m", "chore: seed regression workspace").returncode != 0:
                return result
        rev = run_git(repo_dir, "rev-parse", "--verify", "HEAD")
        if rev.returncode != 0:
            return result
        base_sha = rev.stdout.strip()
        result["base_ref"] = base_sha

        run_git(repo_dir, "branch", "-f", target_branch, base_sha)
        if wt_path.exists():
            run_git(repo_dir, "worktree", "remove", "--force", str(wt_path))
        wt_path.parent.mkdir(parents=True, exist_ok=True)
        add_wt = run_git(
            repo_dir, "worktree", "add", "-B", wt_branch, str(wt_path), target_branch
        )
        if add_wt.returncode != 0:
            return result

        arch_doc = wt_path / "docs" / "architecture.md"
        if arch_doc.is_file():
            existing = arch_doc.read_text(encoding="utf-8")
            marker = "5. Worktree changes land cleanly"
            if marker not in existing:
                arch_doc.write_text(
                    existing.rstrip()
                    + "\n5. Worktree changes land cleanly into the Ripple target branch (`pebble/rpl_regress_1`).\n",
                    encoding="utf-8",
                )
    except OSError:
        return result

    return result


def _render_memory_item(
    *,
    doc_id: str,
    scope: str,
    bot_id: str,
    kind: str,
    title: str,
    status: str,
    confidence: float,
    pin: bool,
    tags: list[str],
    created_at: str,
    updated_at: str,
    why: str,
    body: str,
) -> str:
    lines = [
        "---",
        f"id: {doc_id}",
        f"scope: {scope}",
    ]
    if bot_id:
        lines.append(f"bot_id: {bot_id}")
    tag_list = ", ".join(tags)
    lines.extend(
        [
            f"kind: {kind}",
            f'title: "{title}"',
            f"status: {status}",
            f"confidence: {confidence}",
            f"pin: {'true' if pin else 'false'}",
            f"tags: [{tag_list}]",
            f'created_at: "{created_at}"',
            f'updated_at: "{updated_at}"',
            "source_author: user",
            f'why: "{why}"',
            "---",
            "",
            body.strip(),
            "",
        ]
    )
    return "\n".join(lines)


class _LiveSchemaHelper:
    def __init__(self, conn: sqlite3.Connection) -> None:
        self.conn = conn
        self._cols: dict[str, set[str]] = {}
        self._tables: set[str] = {
            str(r[0])
            for r in conn.execute(
                "SELECT name FROM sqlite_master WHERE type IN ('table', 'view')"
            ).fetchall()
        }

    def verify_required_tables(self) -> None:
        missing = [t for t in REQUIRED_DB_TABLES if t not in self._tables]
        if missing:
            raise RuntimeError(
                "state/hub.db is missing required tables "
                f"({', '.join(missing)}); bootstrap pebble serve first so Go "
                "internal/state initializes the live schema"
            )

    def columns(self, table: str) -> set[str]:
        if table not in self._cols:
            rows = self.conn.execute(f'PRAGMA table_info("{table}")').fetchall()
            self._cols[table] = {str(r[1]) for r in rows}
        return self._cols[table]

    def insert(
        self, table: str, values: dict[str, Any], *, replace: bool = False
    ) -> int:
        cols = self.columns(table)
        filtered = [(k, v) for k, v in values.items() if k in cols]
        if not filtered:
            raise ValueError(f"no matching columns for insert into {table}")
        col_sql = ", ".join(f'"{k}"' for k, _ in filtered)
        ph_sql = ", ".join("?" for _ in filtered)
        verb = "INSERT OR REPLACE" if replace else "INSERT"
        cur = self.conn.execute(
            f'{verb} INTO "{table}"({col_sql}) VALUES ({ph_sql})',
            [v for _, v in filtered],
        )
        return int(cur.lastrowid or 0)


def _seed_memory_files_and_db(
    schema: _LiveSchemaHelper, root: Path, now: datetime
) -> list[dict[str, Any]]:
    workspaces_dir = root / "workspaces"
    created_iso = iso_utc(now - timedelta(days=2))
    updated_iso = iso_utc(now - timedelta(hours=3))

    global_index = (
        "# Global Memory Index\n\n"
        "- [Regression sandbox conventions](items/regression-sandbox-conventions-a1b2.md)\n"
        "- [Client typography tiers](items/client-typography-tiers-c3d4.md)\n"
    )
    bot_index = (
        "# Assistant Memory Index\n\n"
        "- [Assistant response style](items/assistant-response-style-e5f6.md)\n"
    )

    items: list[dict[str, Any]] = [
        {
            "doc_id": "index:global",
            "rel_path": "_shared/memory/MEMORY.md",
            "scope": "global",
            "bot_id": "",
            "doc_type": "index",
            "kind": "index",
            "title": "MEMORY.md",
            "body": global_index.strip(),
            "why": "",
            "tags": [],
            "status": "active",
            "pin": 0,
            "confidence": 0.8,
            "source_author": "user",
            "raw": global_index,
        },
        {
            "doc_id": "mem_a1b2",
            "rel_path": "_shared/memory/items/regression-sandbox-conventions-a1b2.md",
            "scope": "global",
            "bot_id": "",
            "doc_type": "item",
            "kind": "preference",
            "title": "Regression sandbox conventions",
            "body": (
                "Always bind regression sandboxes to 127.0.0.1 on an ephemeral port "
                "outside 3789 and clean up temporary state directories on exit."
            ),
            "why": "Keeps local UI regression isolated from production user state.",
            "tags": ["regression", "sandbox", "isolation"],
            "status": "active",
            "pin": 1,
            "confidence": 0.95,
            "source_author": "user",
        },
        {
            "doc_id": "mem_c3d4",
            "rel_path": "_shared/memory/items/client-typography-tiers-c3d4.md",
            "scope": "global",
            "bot_id": "",
            "doc_type": "item",
            "kind": "decision",
            "title": "Client typography tiers",
            "body": (
                "macOS desktop uses 12/13/14/15/17/20 via AppFont; iOS, iPadOS, and "
                "Android use 12/13/15/16/17/20 via AppFont and PebbleFont."
            ),
            "why": "Ensures visual parity across desktop and mobile native clients.",
            "tags": ["design", "typography", "native"],
            "status": "active",
            "pin": 0,
            "confidence": 0.9,
            "source_author": "user",
        },
        {
            "doc_id": "index:bot:assistant",
            "rel_path": "assistant/memory/MEMORY.md",
            "scope": "bot",
            "bot_id": "assistant",
            "doc_type": "index",
            "kind": "index",
            "title": "MEMORY.md",
            "body": bot_index.strip(),
            "why": "",
            "tags": [],
            "status": "active",
            "pin": 0,
            "confidence": 0.8,
            "source_author": "user",
            "raw": bot_index,
        },
        {
            "doc_id": "mem_e5f6",
            "rel_path": "assistant/memory/items/assistant-response-style-e5f6.md",
            "scope": "bot",
            "bot_id": "assistant",
            "doc_type": "item",
            "kind": "fact",
            "title": "Assistant response style",
            "body": (
                "Keep tables compact for 320pt inspectors and mobile narrow viewports "
                "to prevent horizontal overflow."
            ),
            "why": "Improves narrow viewport legibility during visual reviews.",
            "tags": ["ui", "markdown", "mobile"],
            "status": "active",
            "pin": 1,
            "confidence": 0.88,
            "source_author": "user",
        },
    ]

    for item in items:
        abs_path = workspaces_dir / item["rel_path"]
        if "raw" in item:
            raw_text = item["raw"]
        else:
            raw_text = _render_memory_item(
                doc_id=item["doc_id"],
                scope=item["scope"],
                bot_id=item["bot_id"],
                kind=item["kind"],
                title=item["title"],
                status=item["status"],
                confidence=item["confidence"],
                pin=bool(item["pin"]),
                tags=item["tags"],
                created_at=created_iso,
                updated_at=updated_iso,
                why=item["why"],
                body=item["body"],
            )
        _write_text_file(abs_path, raw_text)
        raw_bytes = abs_path.read_bytes()
        st = abs_path.stat()
        sha = _sha256_bytes(raw_bytes)

        schema.insert(
            "memory_docs",
            {
                "doc_id": item["doc_id"],
                "path": item["rel_path"],
                "scope": item["scope"],
                "bot_id": item["bot_id"],
                "doc_type": item["doc_type"],
                "kind": item["kind"],
                "title": item["title"],
                "body": item["body"],
                "why": item["why"],
                "tags_json": json.dumps(item["tags"]),
                "status": item["status"],
                "pin": item["pin"],
                "confidence": item["confidence"],
                "valid_from": "",
                "valid_until": "",
                "superseded_by": "",
                "source_session": "",
                "source_author": item["source_author"],
                "created_at": created_iso,
                "updated_at": updated_iso,
                "mtime_unix": st.st_mtime_ns,
                "size": st.st_size,
                "sha256": sha,
            },
            replace=True,
        )
        chunk_id = f"{item['doc_id']}#0"
        chunk_text = item["body"]
        chunk_sha = _sha256_bytes(chunk_text.encode("utf-8"))
        tags_str = " ".join(item["tags"])
        schema.insert(
            "memory_chunks",
            {
                "chunk_id": chunk_id,
                "doc_id": item["doc_id"],
                "chunk_index": 0,
                "heading": item["title"],
                "start_line": 1,
                "end_line": max(1, len(chunk_text.splitlines())),
                "text": chunk_text,
                "sha256": chunk_sha,
            },
            replace=True,
        )
        schema.conn.execute(
            "INSERT INTO memory_fts_uni(chunk_id, doc_id, title, tags, text) VALUES (?, ?, ?, ?, ?)",
            (chunk_id, item["doc_id"], item["title"], tags_str, chunk_text),
        )
        schema.conn.execute(
            "INSERT INTO memory_fts_tri(chunk_id, doc_id, title, tags, text) VALUES (?, ?, ?, ?, ?)",
            (chunk_id, item["doc_id"], item["title"], tags_str, chunk_text),
        )

    return items


def _write_media_asset(
    root: Path,
    *,
    media_id: str,
    name: str,
    raw: bytes,
    alt: str = "",
    bot_id: str = "assistant",
    mime_type: str = "image/png",
    kind: str = "image",
) -> dict[str, Any]:
    if not VALID_MEDIA_ID_RE.match(media_id):
        raise ValueError(
            f"invalid media id {media_id!r}: must match {VALID_MEDIA_ID_RE.pattern}"
        )
    _write_bytes_file(root / "state" / "media" / media_id, raw)
    if bot_id:
        safe_name = Path(name or media_id).name
        _write_bytes_file(
            root / "workspaces" / bot_id / ".uploads" / f"{media_id}-{safe_name}",
            raw,
        )
    return {
        "id": media_id,
        "kind": kind,
        "url": f"/api/media/{media_id}",
        "mimeType": mime_type,
        "name": name,
        "alt": alt,
        "size": len(raw),
    }


def _seed_default_media(root: Path) -> list[dict[str, Any]]:
    img1_bytes = make_png_bytes(
        width=96,
        height=64,
        bg_rgb=(26, 44, 58),
        accent_rgb=(122, 170, 152),
    )
    img2_bytes = make_png_bytes(
        width=96,
        height=64,
        bg_rgb=(242, 236, 224),
        accent_rgb=(91, 141, 239),
    )
    return [
        _write_media_asset(
            root,
            media_id="med_1733000001001_a1b2c3d4.png",
            name="layout-dark.png",
            raw=img1_bytes,
            alt="Dark layout preview",
            bot_id="assistant",
        ),
        _write_media_asset(
            root,
            media_id="med_1733000001002_e5f60718.png",
            name="layout-light.png",
            raw=img2_bytes,
            alt="Light layout preview",
            bot_id="assistant",
        ),
    ]


def _seed_fixture_media(
    root: Path, fixture_data: dict[str, Any]
) -> list[dict[str, Any]]:
    entries = fixture_data.get("media") or []
    if not isinstance(entries, list):
        raise ValueError("fixture 'media' must be a list")
    out: list[dict[str, Any]] = []
    for idx, entry in enumerate(entries, start=1):
        if not isinstance(entry, dict):
            raise ValueError("each entry in fixture 'media' must be an object")
        media_id = str(
            entry.get("id") or f"med_1733000009{idx:03d}_{idx:08x}.png"
        ).strip()
        name = str(entry.get("name") or f"fixture-{idx}.png")
        alt = str(entry.get("alt") or name)
        bot_id = str(entry.get("botId") or entry.get("bot_id") or "assistant")
        mime_type = str(entry.get("mimeType") or entry.get("mime_type") or "image/png")
        kind = str(entry.get("kind") or "image")
        if entry.get("dataBase64"):
            b64 = str(entry["dataBase64"])
            if ";base64," in b64:
                b64 = b64.split(";base64,", 1)[1]
            raw = base64.b64decode(b64)
        else:
            bg = _parse_hex_rgb(str(entry.get("color") or "#2a4c62"), (42, 76, 98))
            accent = _parse_hex_rgb(
                str(entry.get("accent") or "#7aaa98"), (122, 170, 152)
            )
            raw = make_png_bytes(
                width=int(entry.get("width") or 96),
                height=int(entry.get("height") or 64),
                bg_rgb=bg,
                accent_rgb=accent,
            )
        out.append(
            _write_media_asset(
                root,
                media_id=media_id,
                name=name,
                raw=raw,
                alt=alt,
                bot_id=bot_id,
                mime_type=mime_type,
                kind=kind,
            )
        )
    return out


def prepare_sandbox(
    sandbox_dir: Path,
    port: int,
    preset: str = "full",
    token: str = "",
    fixture: Path | str | dict[str, Any] | None = None,
    *,
    keep_existing_db: bool = False,
) -> dict[str, Any]:
    if preset not in VALID_PRESETS:
        raise ValueError(f"invalid preset {preset!r}, expected one of {VALID_PRESETS}")
    if port == FORBIDDEN_DEFAULT_PORT or not (1 <= port <= 65535):
        raise ValueError(
            f"invalid sandbox port {port}: must be 1..65535 and never {FORBIDDEN_DEFAULT_PORT}"
        )

    root = validate_sandbox_dir(sandbox_dir)
    fixture_data = load_fixture_overlay(fixture)

    root.mkdir(parents=True, exist_ok=True)
    (root / "config").mkdir(parents=True, exist_ok=True)
    (root / "state" / "messages").mkdir(parents=True, exist_ok=True)
    (root / "state" / "media").mkdir(parents=True, exist_ok=True)

    if not keep_existing_db:
        for suffix in ("hub.db", "hub.db-wal", "hub.db-shm"):
            p = root / "state" / suffix
            if p.exists():
                p.unlink()

    cfg = _build_config(port=port, token=token, fixture_data=fixture_data)
    cfg_path = root / "config" / "bots.json"
    cfg_path.write_text(json.dumps(cfg, indent=2) + "\n", encoding="utf-8")

    workspace_files = _seed_workspaces(root, preset, cfg, fixture_data=fixture_data)

    return {
        "dir": str(root),
        "port": port,
        "preset": preset,
        "configPath": str(cfg_path),
        "workspaceFiles": len(workspace_files),
        "botsCount": len(cfg.get("bots") or []),
    }


def _resolve_port_from_config(root: Path, port: int | None) -> int:
    if port is not None:
        if port == FORBIDDEN_DEFAULT_PORT or not (1 <= port <= 65535):
            raise ValueError(
                f"invalid sandbox port {port}: must be 1..65535 and never {FORBIDDEN_DEFAULT_PORT}"
            )
        return port
    cfg_path = root / "config" / "bots.json"
    if cfg_path.is_file():
        cfg = json.loads(cfg_path.read_text(encoding="utf-8"))
        cfg_port = int(((cfg.get("http") or {}).get("port")) or 0)
        if cfg_port and cfg_port != FORBIDDEN_DEFAULT_PORT:
            return cfg_port
    return 0


def _clear_seeded_tables(conn: sqlite3.Connection) -> None:
    for table in (
        "memory_fts_uni",
        "memory_fts_tri",
        "memory_embeddings",
        "memory_chunks",
        "memory_docs",
        "memory_stats",
        "bot_task_events",
        "ripple_posts",
        "bot_tasks",
        "ripples",
        "routine_runs",
        "bot_stage_latest",
        "cache_window_observations",
        "cache_window_profiles",
        "context_rotations",
        "messages",
        "sessions",
    ):
        conn.execute(f'DELETE FROM "{table}"')


def _json_str(value: Any, default: str) -> str:
    if value is None:
        return default
    if isinstance(value, str):
        return value
    return json.dumps(value, ensure_ascii=False)


def _normalize_task_row(
    raw: dict[str, Any], root: Path, now: datetime, fallback_idx: int
) -> tuple[dict[str, Any], list[dict[str, Any]]]:
    bot_id = str(raw.get("botId") or raw.get("bot_id") or "assistant")
    task_id = str(raw.get("id") or f"tsk_fixture_{fallback_idx}")
    status = str(raw.get("status") or "completed")
    created_at = str(
        raw.get("createdAt")
        or raw.get("created_at")
        or iso_utc(now - timedelta(minutes=10))
    )
    started_at = str(
        raw.get("startedAt")
        or raw.get("started_at")
        or (iso_utc(now - timedelta(minutes=9)) if status != "queued" else "")
    )
    finished_at = str(
        raw.get("finishedAt")
        or raw.get("finished_at")
        or (
            iso_utc(now - timedelta(minutes=7))
            if status in ("completed", "failed", "cancelled")
            else ""
        )
    )
    injected_at = str(
        raw.get("injectedAt")
        or raw.get("injected_at")
        or (finished_at if status == "completed" else "")
    )
    workdir = str(raw.get("workdir") or (root / "workspaces" / bot_id))

    row: dict[str, Any] = {
        "id": task_id,
        "bot_id": bot_id,
        "kind": str(raw.get("kind") or "worker"),
        "title": str(raw.get("title") or task_id),
        "prompt": str(raw.get("prompt") or raw.get("brief") or raw.get("title") or ""),
        "status": status,
        "device_id": str(raw.get("deviceId") or raw.get("device_id") or "local"),
        "harness": str(raw.get("harness") or "opencode"),
        "model": str(raw.get("model") or "anthropic/claude-sonnet-4"),
        "permission_mode": str(
            raw.get("permissionMode") or raw.get("permission_mode") or "auto"
        ),
        "workdir": workdir,
        "workspace_id": str(raw.get("workspaceId") or raw.get("workspace_id") or ""),
        "isolation": str(raw.get("isolation") or "current"),
        "worktree_branch": str(
            raw.get("worktreeBranch") or raw.get("worktree_branch") or ""
        ),
        "worktree_path": str(
            raw.get("worktreePath") or raw.get("worktree_path") or ""
        ),
        "checkpoint_ref": str(
            raw.get("checkpointRef") or raw.get("checkpoint_ref") or ""
        ),
        "base_ref": str(raw.get("baseRef") or raw.get("base_ref") or ""),
        "ripple_id": str(raw.get("rippleId") or raw.get("ripple_id") or ""),
        "alias": str(raw.get("alias") or ""),
        "role": str(raw.get("role") or ("worker" if raw.get("rippleId") or raw.get("ripple_id") else "")),
        "group_name": str(raw.get("groupName") or raw.get("group_name") or ""),
        "last_read_seq": int(raw.get("lastReadSeq") or raw.get("last_read_seq") or 0),
        "forked_from": str(raw.get("forkedFrom") or raw.get("forked_from") or ""),
        "delivery": str(raw.get("delivery") or "receipt"),
        "depends_on_json": _json_str(
            raw.get("dependsOn") if "dependsOn" in raw else raw.get("depends_on_json"),
            "[]",
        ),
        "parent_task_id": str(
            raw.get("parentTaskId") or raw.get("parent_task_id") or ""
        ),
        "routine_id": str(raw.get("routineId") or raw.get("routine_id") or ""),
        "routine_name": str(raw.get("routineName") or raw.get("routine_name") or ""),
        "trigger": str(raw.get("trigger") or "manual"),
        "slot_key": str(raw.get("slotKey") or raw.get("slot_key") or ""),
        "runtime_session_id": str(
            raw.get("runtimeSessionId") or raw.get("runtime_session_id") or ""
        ),
        "output": str(raw.get("output") or ""),
        "error": str(raw.get("error") or ""),
        "tools_json": _json_str(
            raw.get("tools") if "tools" in raw else raw.get("tools_json"), "[]"
        ),
        "duration_ms": int(raw.get("durationMs") or raw.get("duration_ms") or 0),
        "cost_usd": float(raw.get("costUsd") or raw.get("cost_usd") or 0.0),
        "input_tokens": int(raw.get("inputTokens") or raw.get("input_tokens") or 0),
        "output_tokens": int(raw.get("outputTokens") or raw.get("output_tokens") or 0),
        "created_at": created_at,
        "started_at": started_at,
        "finished_at": finished_at,
        "injected_at": injected_at,
    }

    events: list[dict[str, Any]] = []
    raw_events = raw.get("events") or []
    if not isinstance(raw_events, list):
        raise ValueError(f"fixture task {task_id!r} 'events' must be a list")
    for idx, ev in enumerate(raw_events):
        if not isinstance(ev, dict):
            raise ValueError(f"fixture task {task_id!r} event must be an object")
        events.append(
            {
                "task_id": task_id,
                "bot_id": bot_id,
                "event_type": str(
                    ev.get("eventType") or ev.get("event_type") or "status"
                ),
                "payload_json": _json_str(
                    ev.get("payload") if "payload" in ev else ev.get("payload_json"),
                    "{}",
                ),
                "created_at": str(
                    ev.get("createdAt")
                    or ev.get("created_at")
                    or iso_utc(now - timedelta(minutes=8) + timedelta(seconds=idx * 10))
                ),
            }
        )
    return row, events


def populate_sandbox(
    sandbox_dir: Path,
    port: int | None = None,
    preset: str = "full",
    fixture: Path | str | dict[str, Any] | None = None,
) -> dict[str, Any]:
    if preset not in VALID_PRESETS:
        raise ValueError(f"invalid preset {preset!r}, expected one of {VALID_PRESETS}")

    root = validate_sandbox_dir(sandbox_dir)
    resolved_port = _resolve_port_from_config(root, port)
    fixture_data = load_fixture_overlay(fixture)

    db_path = root / "state" / "hub.db"
    if not db_path.is_file():
        raise FileNotFoundError(
            f"SQLite database does not exist at {db_path}; bootstrap pebble serve first "
            "so Go internal/state creates and migrates the live schema"
        )

    (root / "state" / "messages").mkdir(parents=True, exist_ok=True)
    (root / "state" / "media").mkdir(parents=True, exist_ok=True)

    now = datetime.now(timezone.utc)
    conn = sqlite3.connect(str(db_path))
    try:
        conn.execute("PRAGMA foreign_keys=ON;")
        conn.execute("PRAGMA busy_timeout=5000;")

        schema = _LiveSchemaHelper(conn)
        schema.verify_required_tables()
        _clear_seeded_tables(conn)

        conn.execute(
            "INSERT OR REPLACE INTO meta(key, value) VALUES ('legacy_imported', '1')"
        )

        s_asst_old = "ses_regress_asst_0"
        s_asst_cur = "ses_regress_asst_1"
        s_coder_cur = "ses_regress_coder_1"

        default_sessions: list[dict[str, Any]] = [
            {
                "id": s_asst_old,
                "bot_id": "assistant",
                "runtime_session_id": "rt_asst_old_01",
                "harness": "opencode",
                "provider": "anthropic",
                "model": "anthropic/claude-sonnet-4",
                "status": "superseded",
                "title": "Summarize regression checks and latency table",
                "last_error": "",
                "handoff_note": "Rotated after idle prompt cache window expired.",
                "turn_count": 4,
                "total_cost_usd": 0.0842,
                "last_input_tokens": 21400,
                "last_cache_read_tokens": 16800,
                "last_cache_write_tokens": 1400,
                "last_context_tokens": 68400,
                "last_context_window_tokens": 300000,
                "last_cache_touch_at": iso_utc(now - timedelta(minutes=42)),
                "created_at": iso_utc(now - timedelta(hours=2)),
                "last_active_at": iso_utc(now - timedelta(minutes=42)),
                "ended_at": iso_utc(now - timedelta(minutes=20)),
            },
            {
                "id": s_asst_cur,
                "bot_id": "assistant",
                "runtime_session_id": "rt_asst_cur_02",
                "harness": "opencode",
                "provider": "anthropic",
                "model": "anthropic/claude-sonnet-4",
                "status": "active",
                "title": "Check README.md and summarize workspace status",
                "last_error": "",
                "handoff_note": "",
                "turn_count": 3,
                "total_cost_usd": 0.0528,
                "last_input_tokens": 18200,
                "last_cache_read_tokens": 14900,
                "last_cache_write_tokens": 1200,
                "last_context_tokens": 34300,
                "last_context_window_tokens": 300000,
                "last_cache_touch_at": iso_utc(now - timedelta(minutes=2)),
                "created_at": iso_utc(now - timedelta(minutes=20)),
                "last_active_at": iso_utc(now - timedelta(minutes=2)),
                "ended_at": "",
            },
            {
                "id": s_coder_cur,
                "bot_id": "coder",
                "runtime_session_id": "rt_coder_cur_01",
                "harness": "claude",
                "provider": "anthropic",
                "model": "claude-sonnet-4",
                "status": "active",
                "title": "Review sample.go error handling and concurrency",
                "last_error": "",
                "handoff_note": "",
                "turn_count": 2,
                "total_cost_usd": 0.0315,
                "last_input_tokens": 12400,
                "last_cache_read_tokens": 9600,
                "last_cache_write_tokens": 800,
                "last_context_tokens": 22800,
                "last_context_window_tokens": 200000,
                "last_cache_touch_at": iso_utc(now - timedelta(minutes=8)),
                "created_at": iso_utc(now - timedelta(minutes=30)),
                "last_active_at": iso_utc(now - timedelta(minutes=8)),
                "ended_at": "",
            },
        ]

        active_session_by_bot: dict[str, str] = {
            "assistant": s_asst_cur,
            "coder": s_coder_cur,
        }
        for s_row in default_sessions:
            schema.insert("sessions", s_row, replace=True)

        fixture_sessions = fixture_data.get("sessions") or []
        if not isinstance(fixture_sessions, list):
            raise ValueError("fixture 'sessions' must be a list")
        for idx, raw_s in enumerate(fixture_sessions, start=1):
            if not isinstance(raw_s, dict):
                raise ValueError("each entry in fixture 'sessions' must be an object")
            sid = str(raw_s.get("id") or f"ses_fixture_{idx}")
            s_bot = str(raw_s.get("botId") or raw_s.get("bot_id") or "assistant")
            s_status = str(raw_s.get("status") or "active")
            s_created = str(
                raw_s.get("createdAt")
                or raw_s.get("created_at")
                or iso_utc(now - timedelta(minutes=15))
            )
            s_active = str(
                raw_s.get("lastActiveAt")
                or raw_s.get("last_active_at")
                or iso_utc(now - timedelta(minutes=1))
            )
            schema.insert(
                "sessions",
                {
                    "id": sid,
                    "bot_id": s_bot,
                    "runtime_session_id": str(
                        raw_s.get("runtimeSessionId")
                        or raw_s.get("runtime_session_id")
                        or f"rt_{sid}"
                    ),
                    "harness": str(raw_s.get("harness") or "opencode"),
                    "provider": str(raw_s.get("provider") or "anthropic"),
                    "model": str(raw_s.get("model") or "anthropic/claude-sonnet-4"),
                    "status": s_status,
                    "title": str(raw_s.get("title") or f"Session {sid}"),
                    "last_error": str(raw_s.get("lastError") or raw_s.get("last_error") or ""),
                    "handoff_note": str(raw_s.get("handoffNote") or raw_s.get("handoff_note") or ""),
                    "turn_count": int(raw_s.get("turnCount") or raw_s.get("turn_count") or 1),
                    "total_cost_usd": float(raw_s.get("totalCostUsd") or raw_s.get("total_cost_usd") or 0.0),
                    "last_input_tokens": int(raw_s.get("lastInputTokens") or raw_s.get("last_input_tokens") or 0),
                    "last_cache_read_tokens": int(raw_s.get("lastCacheReadTokens") or raw_s.get("last_cache_read_tokens") or 0),
                    "last_cache_write_tokens": int(raw_s.get("lastCacheWriteTokens") or raw_s.get("last_cache_write_tokens") or 0),
                    "last_context_tokens": int(raw_s.get("lastContextTokens") or raw_s.get("last_context_tokens") or 0),
                    "last_context_window_tokens": int(raw_s.get("lastContextWindowTokens") or raw_s.get("last_context_window_tokens") or 300000),
                    "last_cache_touch_at": str(raw_s.get("lastCacheTouchAt") or raw_s.get("last_cache_touch_at") or s_active),
                    "created_at": s_created,
                    "last_active_at": s_active,
                    "ended_at": str(raw_s.get("endedAt") or raw_s.get("ended_at") or ""),
                },
                replace=True,
            )
            if s_status == "active":
                active_session_by_bot[s_bot] = sid

        rot_created = iso_utc(now - timedelta(minutes=20))
        rot_completed = iso_utc(now - timedelta(minutes=19))
        rot_payload = {
            "id": "rot_regress_1",
            "botId": "assistant",
            "oldSessionId": s_asst_old,
            "newSessionId": s_asst_cur,
            "harness": "opencode",
            "provider": "anthropic",
            "model": "anthropic/claude-sonnet-4",
            "reason": "cache_expired",
            "idleSec": 1320,
            "effectiveTtlSec": 300,
            "hitProb": 0.08,
            "prevContextTokens": 68400,
            "seedMessages": 8,
            "seedChars": 4200,
            "memorySnapshotChars": 1850,
            "estSeedTokens": 19800,
            "actualFirstTurnContextTokens": 21200,
            "savedTokens": 47200,
            "createdAt": rot_created,
            "completedAt": rot_completed,
        }

        stage_ref_asst = {
            "id": "stg_regress_asst_1",
            "kind": "file",
            "title": "README.md",
            "subtitle": "Workspace preview",
            "path": "README.md",
            "createdAt": iso_utc(now - timedelta(minutes=4)),
        }
        stage_ref_coder = {
            "id": "stg_regress_coder_1",
            "kind": "file",
            "title": "sample.go",
            "subtitle": "Go source preview",
            "path": "sample.go",
            "createdAt": iso_utc(now - timedelta(minutes=9)),
        }

        assistant_markdown_reply = (
            "Here is the current regression pipeline overview:\n\n"
            "| Suite | Target | Avg Duration | Status |\n"
            "| --- | --- | ---: | --- |\n"
            "| Go Unit | `make test-fast` | 4.2s | Pass |\n"
            "| Static Native Gate | `make check-native` | 0.4s | Pass |\n"
            "| Web Unit | `make test-web` | 0.6s | Pass |\n"
            "| UI Parallel Capture | `make regress-ui` | 18.5s | Ready |\n\n"
            "Example loopback probe in `sample.go`:\n\n"
            "```go\n"
            "res, err := sample.RunProbe(ctx, \"http://127.0.0.1:41023/healthz\")\n"
            "if err != nil {\n"
            "    return fmt.Errorf(\"sandbox probe failed: %w\", err)\n"
            "}\n"
            "fmt.Printf(\"healthy=%v latency=%dms\\n\", res.Healthy, res.LatencyMs)\n"
            "```\n\n"
            "- Isolated sandbox binds strictly to `127.0.0.1`.\n"
            "- Never reuses port `3789` or real user state directories."
        )

        folded_agent_reply = (
            "Inspected workspace fixtures and validated schema parity.\n\n"
            "- Checked `config/bots.json` loopback settings\n"
            "- Verified `README.md`, `sample.go`, and `notes.txt` exist\n"
            "- Confirmed SQLite FTS5 trigram triggers are active"
        )

        structured_error_text = (
            'Execution failed (turn retryable): opencode failed for bot "assistant": '
            '{"error":{"message":"Upstream rate limit exceeded. Please retry in 15s."}} '
            "(HTTP 429, rate_limit_exceeded)\n"
            "request_id=req_regress_429_demo"
        )

        seeded_media: list[dict[str, Any]] = []
        messages: list[dict[str, Any]] = [
            {
                "msg_uid": "msg_regress_01",
                "session_id": s_asst_old,
                "bot_id": "assistant",
                "turn": 1,
                "role": "user",
                "sender": "web",
                "recipient": "",
                "text": "Summarize the fast regression pipeline and show a probe snippet.",
                "media_json": "[]",
                "stage_json": "",
                "tools_json": "[]",
                "duration_ms": 0,
                "cost_usd": 0.0,
                "input_tokens": 0,
                "output_tokens": 0,
                "cache_read_tokens": 0,
                "cache_write_tokens": 0,
                "context_tokens": 0,
                "cache_hit_rate": -1.0,
                "rotation_json": "",
                "created_at": iso_utc(now - timedelta(minutes=45)),
            },
            {
                "msg_uid": "msg_regress_02",
                "session_id": s_asst_old,
                "bot_id": "assistant",
                "turn": 1,
                "role": "assistant",
                "sender": "assistant",
                "recipient": "",
                "text": assistant_markdown_reply,
                "media_json": "[]",
                "stage_json": "",
                "tools_json": json.dumps(["read_file", "grep"]),
                "duration_ms": 2840,
                "cost_usd": 0.0184,
                "input_tokens": 14200,
                "output_tokens": 420,
                "cache_read_tokens": 11600,
                "cache_write_tokens": 800,
                "context_tokens": 26600,
                "cache_hit_rate": 0.8169,
                "rotation_json": "",
                "created_at": iso_utc(now - timedelta(minutes=44)),
            },
            {
                "msg_uid": "msg_regress_03",
                "session_id": s_asst_old,
                "bot_id": "assistant",
                "turn": 1,
                "role": "agent_reply",
                "sender": "assistant",
                "recipient": "",
                "text": folded_agent_reply,
                "media_json": "[]",
                "stage_json": "",
                "tools_json": json.dumps(["read_file", "grep", "bash"]),
                "duration_ms": 1920,
                "cost_usd": 0.0062,
                "input_tokens": 6400,
                "output_tokens": 210,
                "cache_read_tokens": 5200,
                "cache_write_tokens": 0,
                "context_tokens": 26600,
                "cache_hit_rate": 0.8125,
                "rotation_json": "",
                "created_at": iso_utc(now - timedelta(minutes=43)),
            },
            {
                "msg_uid": "msg_regress_04",
                "session_id": s_asst_cur,
                "bot_id": "assistant",
                "turn": 0,
                "role": "context_rotation",
                "sender": "system",
                "recipient": "",
                "text": "Context rotated to a fresh session",
                "media_json": "[]",
                "stage_json": "",
                "tools_json": "[]",
                "duration_ms": 0,
                "cost_usd": 0.0,
                "input_tokens": 0,
                "output_tokens": 0,
                "cache_read_tokens": 0,
                "cache_write_tokens": 0,
                "context_tokens": 0,
                "cache_hit_rate": -1.0,
                "rotation_json": json.dumps(rot_payload),
                "created_at": rot_created,
            },
            {
                "msg_uid": "msg_regress_05",
                "session_id": s_asst_cur,
                "bot_id": "assistant",
                "turn": 1,
                "role": "user",
                "sender": "web",
                "recipient": "",
                "text": "Open README.md in the Stage and check whether the previous rate limit cleared.",
                "media_json": "[]",
                "stage_json": "",
                "tools_json": "[]",
                "duration_ms": 0,
                "cost_usd": 0.0,
                "input_tokens": 0,
                "output_tokens": 0,
                "cache_read_tokens": 0,
                "cache_write_tokens": 0,
                "context_tokens": 0,
                "cache_hit_rate": -1.0,
                "rotation_json": "",
                "created_at": iso_utc(now - timedelta(minutes=19)),
            },
            {
                "msg_uid": "msg_regress_06",
                "session_id": s_asst_cur,
                "bot_id": "assistant",
                "turn": 1,
                "role": "system",
                "sender": "error",
                "recipient": "",
                "text": structured_error_text,
                "media_json": "[]",
                "stage_json": "",
                "tools_json": "[]",
                "duration_ms": 0,
                "cost_usd": 0.0,
                "input_tokens": 0,
                "output_tokens": 0,
                "cache_read_tokens": 0,
                "cache_write_tokens": 0,
                "context_tokens": 0,
                "cache_hit_rate": -1.0,
                "rotation_json": "",
                "created_at": iso_utc(now - timedelta(minutes=18)),
            },
            {
                "msg_uid": "msg_regress_07",
                "session_id": s_asst_cur,
                "bot_id": "assistant",
                "turn": 2,
                "role": "assistant",
                "sender": "assistant",
                "recipient": "",
                "text": (
                    "The retry succeeded. `README.md`, `sample.go`, and `notes.txt` are ready "
                    "for preview in the workspace Stage, and prompt cache hit rate recovered to **88%**."
                ),
                "media_json": "[]",
                "stage_json": "",
                "tools_json": json.dumps(["read_file", "stage_open"]),
                "duration_ms": 1460,
                "cost_usd": 0.0112,
                "input_tokens": 18200,
                "output_tokens": 185,
                "cache_read_tokens": 14900,
                "cache_write_tokens": 1200,
                "context_tokens": 34300,
                "cache_hit_rate": 0.884,
                "rotation_json": "",
                "created_at": iso_utc(now - timedelta(minutes=5)),
            },
        ]

        if preset in ("stage", "full"):
            seeded_media.extend(_seed_default_media(root))
            messages.append(
                {
                    "msg_uid": "msg_regress_08",
                    "session_id": s_asst_cur,
                    "bot_id": "assistant",
                    "turn": 2,
                    "role": "stage",
                    "sender": "assistant",
                    "recipient": "",
                    "text": "Opened README.md in Stage",
                    "media_json": "[]",
                    "stage_json": json.dumps(stage_ref_asst),
                    "tools_json": "[]",
                    "duration_ms": 0,
                    "cost_usd": 0.0,
                    "input_tokens": 0,
                    "output_tokens": 0,
                    "cache_read_tokens": 0,
                    "cache_write_tokens": 0,
                    "context_tokens": 0,
                    "cache_hit_rate": -1.0,
                    "rotation_json": "",
                    "created_at": iso_utc(now - timedelta(minutes=4)),
                }
            )
            messages.append(
                {
                    "msg_uid": "msg_regress_09",
                    "session_id": s_asst_cur,
                    "bot_id": "assistant",
                    "turn": 3,
                    "role": "user",
                    "sender": "web",
                    "recipient": "",
                    "text": (
                        "Compare the dark theme layout in [Image #1] with the light theme layout "
                        "in [Image #2] and verify thumbnail alignment."
                    ),
                    "media_json": json.dumps(seeded_media),
                    "stage_json": "",
                    "tools_json": "[]",
                    "duration_ms": 0,
                    "cost_usd": 0.0,
                    "input_tokens": 0,
                    "output_tokens": 0,
                    "cache_read_tokens": 0,
                    "cache_write_tokens": 0,
                    "context_tokens": 0,
                    "cache_hit_rate": -1.0,
                    "rotation_json": "",
                    "created_at": iso_utc(now - timedelta(minutes=3)),
                }
            )
            schema.insert(
                "bot_stage_latest",
                {
                    "bot_id": "assistant",
                    "stage_json": json.dumps(stage_ref_asst),
                    "updated_at": stage_ref_asst["createdAt"],
                },
                replace=True,
            )
            schema.insert(
                "bot_stage_latest",
                {
                    "bot_id": "coder",
                    "stage_json": json.dumps(stage_ref_coder),
                    "updated_at": stage_ref_coder["createdAt"],
                },
                replace=True,
            )

        seeded_media.extend(_seed_fixture_media(root, fixture_data))

        messages.extend(
            [
                {
                    "msg_uid": "msg_regress_coder_01",
                    "session_id": s_coder_cur,
                    "bot_id": "coder",
                    "turn": 1,
                    "role": "user",
                    "sender": "web",
                    "recipient": "",
                    "text": "Review sample.go for context cancellation and error wrapping.",
                    "media_json": "[]",
                    "stage_json": "",
                    "tools_json": "[]",
                    "duration_ms": 0,
                    "cost_usd": 0.0,
                    "input_tokens": 0,
                    "output_tokens": 0,
                    "cache_read_tokens": 0,
                    "cache_write_tokens": 0,
                    "context_tokens": 0,
                    "cache_hit_rate": -1.0,
                    "rotation_json": "",
                    "created_at": iso_utc(now - timedelta(minutes=12)),
                },
                {
                    "msg_uid": "msg_regress_coder_02",
                    "session_id": s_coder_cur,
                    "bot_id": "coder",
                    "turn": 1,
                    "role": "assistant",
                    "sender": "coder",
                    "recipient": "",
                    "text": (
                        "Reviewed `sample.go`:\n\n"
                        "- Context cancellation is propagated with `%w`.\n"
                        "- No background goroutines are leaked.\n\n"
                        "```go\n"
                        "if err := ctx.Err(); err != nil {\n"
                        "    return ProbeResult{}, err\n"
                        "}\n"
                        "```"
                    ),
                    "media_json": "[]",
                    "stage_json": "",
                    "tools_json": json.dumps(["read_file"]),
                    "duration_ms": 1150,
                    "cost_usd": 0.0098,
                    "input_tokens": 12400,
                    "output_tokens": 160,
                    "cache_read_tokens": 9600,
                    "cache_write_tokens": 800,
                    "context_tokens": 22800,
                    "cache_hit_rate": 0.7742,
                    "rotation_json": "",
                    "created_at": iso_utc(now - timedelta(minutes=10)),
                },
            ]
        )

        fixture_messages = fixture_data.get("messages") or []
        if not isinstance(fixture_messages, list):
            raise ValueError("fixture 'messages' must be a list")
        for idx, raw_m in enumerate(fixture_messages, start=1):
            if not isinstance(raw_m, dict):
                raise ValueError("each entry in fixture 'messages' must be an object")
            m_bot = str(raw_m.get("botId") or raw_m.get("bot_id") or "assistant")
            m_role = str(raw_m.get("role") or "user")
            m_uid = str(raw_m.get("id") or raw_m.get("msg_uid") or f"msg_fixture_{idx:03d}")
            m_sid = str(
                raw_m.get("sessionId")
                or raw_m.get("session_id")
                or active_session_by_bot.get(m_bot, "")
            )
            m_sender = str(
                raw_m.get("from")
                or raw_m.get("sender")
                or ("web" if m_role == "user" else m_bot)
            )
            m_recip = str(raw_m.get("to") or raw_m.get("recipient") or "")
            m_media = _json_str(
                raw_m.get("media") if "media" in raw_m else raw_m.get("media_json"),
                "[]",
            )
            m_stage = _json_str(
                raw_m.get("stage") if "stage" in raw_m else raw_m.get("stage_json"),
                "",
            )
            m_tools = _json_str(
                raw_m.get("tools") if "tools" in raw_m else raw_m.get("tools_json"),
                "[]",
            )
            m_rot = _json_str(
                raw_m.get("rotation")
                if "rotation" in raw_m
                else raw_m.get("rotation_json"),
                "",
            )
            m_created = str(
                raw_m.get("createdAt")
                or raw_m.get("created_at")
                or iso_utc(now - timedelta(minutes=1) + timedelta(seconds=idx))
            )
            messages.append(
                {
                    "msg_uid": m_uid,
                    "session_id": m_sid,
                    "bot_id": m_bot,
                    "turn": int(raw_m.get("turn") or 1),
                    "role": m_role,
                    "sender": m_sender,
                    "recipient": m_recip,
                    "text": str(raw_m.get("text") or ""),
                    "media_json": m_media,
                    "stage_json": m_stage,
                    "tools_json": m_tools,
                    "duration_ms": int(raw_m.get("durationMs") or raw_m.get("duration_ms") or 0),
                    "cost_usd": float(raw_m.get("costUsd") or raw_m.get("cost_usd") or 0.0),
                    "input_tokens": int(raw_m.get("inputTokens") or raw_m.get("input_tokens") or 0),
                    "output_tokens": int(raw_m.get("outputTokens") or raw_m.get("output_tokens") or 0),
                    "cache_read_tokens": int(raw_m.get("cacheReadTokens") or raw_m.get("cache_read_tokens") or 0),
                    "cache_write_tokens": int(raw_m.get("cacheWriteTokens") or raw_m.get("cache_write_tokens") or 0),
                    "context_tokens": int(raw_m.get("contextTokens") or raw_m.get("context_tokens") or 0),
                    "cache_hit_rate": float(
                        raw_m["cacheHitRate"]
                        if "cacheHitRate" in raw_m
                        else raw_m.get("cache_hit_rate", -1.0)
                    ),
                    "rotation_json": m_rot,
                    "steered": 1 if raw_m.get("steered") else 0,
                    "bot_read_at": str(raw_m.get("botReadAt") or raw_m.get("bot_read_at") or ""),
                    "created_at": m_created,
                }
            )

        for m in messages:
            schema.insert(
                "messages",
                {
                    "steered": 0,
                    "bot_read_at": "",
                    **m,
                    "client_msg_id": "",
                    "origin_host": "",
                },
            )

        fixture_deliveries = fixture_data.get("deliveries") or []
        if isinstance(fixture_deliveries, list):
            for idx, raw_d in enumerate(fixture_deliveries, start=1):
                if not isinstance(raw_d, dict):
                    continue
                d_payload = raw_d.get("payload")
                d_payload_json = (
                    json.dumps(d_payload, ensure_ascii=False)
                    if isinstance(d_payload, dict)
                    else str(raw_d.get("payloadJson") or raw_d.get("payload_json") or "{}")
                )
                schema.insert(
                    "agent_deliveries",
                    {
                        "target_kind": str(raw_d.get("targetKind") or raw_d.get("target_kind") or "bot"),
                        "target_id": str(raw_d.get("targetId") or raw_d.get("target_id") or "assistant"),
                        "source": str(raw_d.get("source") or ""),
                        "board_seq": int(raw_d.get("boardSeq") or raw_d.get("board_seq") or 0),
                        "payload_json": d_payload_json,
                        "status": str(raw_d.get("status") or "pending"),
                        "dispatch_seq": int(raw_d.get("dispatchSeq") or raw_d.get("dispatch_seq") or 0),
                        "priority": int(raw_d.get("priority") or 20),
                        "mode": str(raw_d.get("mode") or "queue"),
                        "created_at": str(
                            raw_d.get("createdAt")
                            or raw_d.get("created_at")
                            or iso_utc(now - timedelta(seconds=30 - idx))
                        ),
                        "updated_at": "",
                    },
                )

        by_bot: dict[str, list[dict[str, Any]]] = {}
        for m in messages:
            by_bot.setdefault(m["bot_id"], []).append(m)
        for bot_id, bot_msgs in by_bot.items():
            jsonl_lines: list[str] = []
            for m in bot_msgs:
                entry: dict[str, Any] = {
                    "id": m["msg_uid"],
                    "botId": m["bot_id"],
                    "role": m["role"],
                    "text": m["text"],
                    "sessionId": m["session_id"],
                    "turn": m["turn"],
                    "createdAt": m["created_at"],
                }
                if m["sender"]:
                    entry["from"] = m["sender"]
                if m["recipient"]:
                    entry["to"] = m["recipient"]
                media_items = json.loads(m["media_json"]) if m["media_json"] else []
                if media_items:
                    entry["media"] = media_items
                if m["stage_json"]:
                    entry["stage"] = json.loads(m["stage_json"])
                tools = json.loads(m["tools_json"]) if m["tools_json"] else []
                if tools:
                    entry["tools"] = tools
                if m["duration_ms"]:
                    entry["durationMs"] = m["duration_ms"]
                if m["cost_usd"]:
                    entry["costUsd"] = m["cost_usd"]
                if m["input_tokens"]:
                    entry["inputTokens"] = m["input_tokens"]
                if m["output_tokens"]:
                    entry["outputTokens"] = m["output_tokens"]
                if m["cache_read_tokens"]:
                    entry["cacheReadTokens"] = m["cache_read_tokens"]
                if m["cache_write_tokens"]:
                    entry["cacheWriteTokens"] = m["cache_write_tokens"]
                if m["context_tokens"]:
                    entry["contextTokens"] = m["context_tokens"]
                if m["cache_hit_rate"] >= 0:
                    entry["cacheHitRate"] = m["cache_hit_rate"]
                if m["rotation_json"]:
                    entry["rotation"] = json.loads(m["rotation_json"])
                jsonl_lines.append(json.dumps(entry, ensure_ascii=False))
            _write_text_file(
                root / "state" / "messages" / f"{bot_id}.jsonl",
                "\n".join(jsonl_lines) + "\n",
            )

        seeded_tasks_count = 0
        seeded_ripples_count = 0

        if preset in ("settings", "stage", "full"):
            t_created = iso_utc(now - timedelta(hours=1, minutes=5))
            t_started = iso_utc(now - timedelta(hours=1, minutes=4))
            t_finished = iso_utc(now - timedelta(hours=1, minutes=2))
            schema.insert(
                "bot_tasks",
                {
                    "id": "tsk_regress_worker_1",
                    "bot_id": "assistant",
                    "kind": "worker",
                    "title": "Verify workspace fixtures",
                    "prompt": "Check README.md and sample.go integrity.",
                    "status": "completed",
                    "device_id": "local",
                    "harness": "opencode",
                    "model": "anthropic/claude-sonnet-4",
                    "permission_mode": "auto",
                    "workdir": str(root / "workspaces" / "assistant"),
                    "workspace_id": "",
                    "isolation": "current",
                    "worktree_branch": "",
                    "worktree_path": "",
                    "checkpoint_ref": "",
                    "base_ref": "",
                    "ripple_id": "",
                    "alias": "",
                    "role": "",
                    "group_name": "",
                    "last_read_seq": 0,
                    "forked_from": "",
                    "delivery": "receipt",
                    "depends_on_json": "[]",
                    "parent_task_id": "",
                    "routine_id": "",
                    "routine_name": "",
                    "trigger": "manual",
                    "slot_key": "",
                    "runtime_session_id": "rt_tsk_01",
                    "output": "All 3 workspace fixtures verified with 0 errors.",
                    "error": "",
                    "tools_json": '["read_file","bash"]',
                    "duration_ms": 3420,
                    "cost_usd": 0.0085,
                    "input_tokens": 5200,
                    "output_tokens": 140,
                    "created_at": t_created,
                    "started_at": t_started,
                    "finished_at": t_finished,
                    "injected_at": t_finished,
                },
                replace=True,
            )
            seeded_tasks_count += 1
            for ev_payload, ev_ts in (
                ({"status": "running"}, t_started),
                ({"status": "completed"}, t_finished),
            ):
                schema.insert(
                    "bot_task_events",
                    {
                        "task_id": "tsk_regress_worker_1",
                        "bot_id": "assistant",
                        "event_type": "status",
                        "payload_json": json.dumps(ev_payload),
                        "created_at": ev_ts,
                    },
                )

            r_start = iso_utc(now - timedelta(hours=6))
            r_end = iso_utc(now - timedelta(hours=5, minutes=59))
            schema.insert(
                "routine_runs",
                {
                    "id": "run_regress_digest_1",
                    "bot_id": "assistant",
                    "routine_id": "daily-digest",
                    "routine_name": "Daily Digest",
                    "trigger": "schedule",
                    "status": "ok",
                    "delivery": "receipt",
                    "harness": "opencode",
                    "model": "anthropic/claude-sonnet-4",
                    "output": "Daily digest complete: 2 active bots, 0 unresolved alerts.",
                    "error": "",
                    "duration_ms": 2150,
                    "cost_usd": 0.0061,
                    "input_tokens": 4100,
                    "output_tokens": 120,
                    "started_at": r_start,
                    "finished_at": r_end,
                    "injected_at": r_end,
                    "slot_key": "daily:2026-11-30",
                },
                replace=True,
            )
            schema.insert(
                "routine_runs",
                {
                    "id": "run_regress_audit_1",
                    "bot_id": "coder",
                    "routine_id": "nightly-audit",
                    "routine_name": "Nightly Audit",
                    "trigger": "schedule",
                    "status": "ok",
                    "delivery": "none",
                    "harness": "codex",
                    "model": "gpt-5.3-codex",
                    "output": "Static audit passed with 0 warnings.",
                    "error": "",
                    "duration_ms": 1840,
                    "cost_usd": 0.0049,
                    "input_tokens": 3200,
                    "output_tokens": 95,
                    "started_at": r_start,
                    "finished_at": r_end,
                    "injected_at": r_end,
                    "slot_key": "cron:2026-11-30T02:00",
                },
                replace=True,
            )

        if preset in ("stage", "full"):
            rpl_created = iso_utc(now - timedelta(minutes=15))
            rpl_updated = iso_utc(now - timedelta(minutes=2))
            p_created = iso_utc(now - timedelta(minutes=14))
            p_started = iso_utc(now - timedelta(minutes=13, seconds=50))
            v_created = iso_utc(now - timedelta(minutes=11))
            v_started = iso_utc(now - timedelta(minutes=10, seconds=50))
            v_finished = iso_utc(now - timedelta(minutes=3))
            wt_meta = _seed_stage_worktree(root)

            schema.insert(
                "ripples",
                {
                    "id": "rpl_regress_1",
                    "bot_id": "assistant",
                    "title": "Stage Routing & Fixture Audit",
                    "goal": (
                        "Verify Stage sub-tab deep links, inline image previews, "
                        "and workspace fixtures across Web, Apple, and Android clients."
                    ),
                    "status": "active",
                    "workdir": wt_meta["workdir"],
                    "repo_root": wt_meta["repo_root"],
                    "target_branch": wt_meta["target_branch"],
                    "coordinator_read_seq": 3,
                    "max_turns": 80,
                    "total_turns": 3,
                    "total_cost_usd": 0.0148,
                    "stall_timeout_sec": 86400,
                    "created_at": rpl_created,
                    "updated_at": rpl_updated,
                    "finished_at": "",
                },
                replace=True,
            )
            seeded_ripples_count += 1

            schema.insert(
                "bot_tasks",
                {
                    "id": "tsk_regress_parser",
                    "bot_id": "assistant",
                    "kind": "worker",
                    "title": "Parse Stage routes & fixtures",
                    "prompt": (
                        "Inspect README.md and docs/architecture.md, then verify Stage "
                        "sub-tab query parameters (panel, kind, taskId, rippleId, path, scroll)."
                    ),
                    "status": "waiting",
                    "device_id": "local",
                    "harness": "opencode",
                    "model": "anthropic/claude-sonnet-4",
                    "permission_mode": "auto",
                    "workdir": wt_meta["workdir"],
                    "workspace_id": "",
                    "isolation": "worktree",
                    "worktree_branch": wt_meta["worktree_branch"],
                    "worktree_path": wt_meta["worktree_path"],
                    "checkpoint_ref": "",
                    "base_ref": wt_meta["base_ref"],
                    "ripple_id": "rpl_regress_1",
                    "alias": "parser",
                    "role": "worker",
                    "group_name": "",
                    "last_read_seq": 2,
                    "forked_from": "",
                    "delivery": "receipt",
                    "depends_on_json": "[]",
                    "parent_task_id": "",
                    "routine_id": "",
                    "routine_name": "",
                    "trigger": "manual",
                    "slot_key": "",
                    "runtime_session_id": "rt_tsk_parser_01",
                    "output": (
                        "Verified Stage sub-tab query parameter rules (`taskId`, `rippleId`, `path`, `scroll`) "
                        "and confirmed `token` is always stripped. Waiting for follow-up instructions."
                    ),
                    "error": "",
                    "tools_json": '["read_file","grep"]',
                    "duration_ms": 2680,
                    "cost_usd": 0.0074,
                    "input_tokens": 4800,
                    "output_tokens": 195,
                    "created_at": p_created,
                    "started_at": p_started,
                    "finished_at": "",
                    "injected_at": "",
                },
                replace=True,
            )
            seeded_tasks_count += 1

            parser_events = [
                ("status", {"status": "queued"}, p_created),
                ("status", {"status": "running"}, p_started),
                ("tool_use", {"tool": "read_file"}, iso_utc(now - timedelta(minutes=13, seconds=20))),
                (
                    "message",
                    {
                        "role": "assistant",
                        "text": (
                            "Parsed `README.md` and `docs/architecture.md`.\n\n"
                            "- Found 4 Stage sub-tab contracts (`file`, `files`, `task`, `ripple`).\n"
                            "- Confirmed `bot_stage_latest` persists the latest Stage reference."
                        ),
                        "runtimeSessionId": "rt_tsk_parser_01",
                    },
                    iso_utc(now - timedelta(minutes=12, seconds=30)),
                ),
                (
                    "message",
                    {
                        "role": "user",
                        "text": "Double-check query passthrough for `taskId`, `rippleId`, and `scroll`.",
                    },
                    iso_utc(now - timedelta(minutes=8)),
                ),
                ("tool_use", {"tool": "grep"}, iso_utc(now - timedelta(minutes=7, seconds=40))),
                (
                    "message",
                    {
                        "role": "assistant",
                        "text": (
                            "Verified query parameter passthrough:\n\n"
                            "- `bot/assistant?panel=stage&kind=task&taskId=tsk_regress_parser`\n"
                            "- `bot/assistant?panel=stage&kind=ripple&rippleId=rpl_regress_1`\n"
                            "- `bot/assistant?panel=stage&kind=file&path=README.md&scroll=top`\n\n"
                            "Auth `token` parameters are stripped before route URL construction."
                        ),
                        "runtimeSessionId": "rt_tsk_parser_01",
                    },
                    iso_utc(now - timedelta(minutes=6, seconds=30)),
                ),
                ("status", {"status": "waiting"}, iso_utc(now - timedelta(minutes=6, seconds=20))),
            ]
            for ev_type, ev_payload, ev_ts in parser_events:
                schema.insert(
                    "bot_task_events",
                    {
                        "task_id": "tsk_regress_parser",
                        "bot_id": "assistant",
                        "event_type": ev_type,
                        "payload_json": json.dumps(ev_payload, ensure_ascii=False),
                        "created_at": ev_ts,
                    },
                )

            schema.insert(
                "bot_tasks",
                {
                    "id": "tsk_regress_verifier",
                    "bot_id": "assistant",
                    "kind": "worker",
                    "title": "Verify parser route findings",
                    "prompt": "Cross-check @parser findings against sample.go and Stage contracts.",
                    "status": "completed",
                    "device_id": "local",
                    "harness": "claude",
                    "model": "claude-sonnet-4",
                    "permission_mode": "auto",
                    "workdir": str(root / "workspaces" / "assistant"),
                    "workspace_id": "",
                    "isolation": "current",
                    "worktree_branch": "",
                    "worktree_path": "",
                    "checkpoint_ref": "",
                    "base_ref": "",
                    "ripple_id": "rpl_regress_1",
                    "alias": "verifier",
                    "role": "verifier",
                    "group_name": "",
                    "last_read_seq": 3,
                    "forked_from": "",
                    "delivery": "receipt",
                    "depends_on_json": "[]",
                    "parent_task_id": "",
                    "routine_id": "",
                    "routine_name": "",
                    "trigger": "manual",
                    "slot_key": "",
                    "runtime_session_id": "rt_tsk_verifier_01",
                    "output": "Cross-checked parser findings: all Stage route assertions and token stripping rules pass.",
                    "error": "",
                    "tools_json": '["read_file"]',
                    "duration_ms": 1890,
                    "cost_usd": 0.0074,
                    "input_tokens": 3900,
                    "output_tokens": 130,
                    "created_at": v_created,
                    "started_at": v_started,
                    "finished_at": v_finished,
                    "injected_at": v_finished,
                },
                replace=True,
            )
            seeded_tasks_count += 1
            for ev_type, ev_payload, ev_ts in (
                ("status", {"status": "running"}, v_started),
                (
                    "message",
                    {
                        "role": "assistant",
                        "text": "Cross-checked `@parser` findings against `sample.go` and `docs/architecture.md`. All assertions pass.",
                        "runtimeSessionId": "rt_tsk_verifier_01",
                    },
                    iso_utc(now - timedelta(minutes=3, seconds=15)),
                ),
                ("status", {"status": "completed"}, v_finished),
            ):
                schema.insert(
                    "bot_task_events",
                    {
                        "task_id": "tsk_regress_verifier",
                        "bot_id": "assistant",
                        "event_type": ev_type,
                        "payload_json": json.dumps(ev_payload, ensure_ascii=False),
                        "created_at": ev_ts,
                    },
                )

            ripple_posts = [
                {
                    "ripple_id": "rpl_regress_1",
                    "bot_id": "assistant",
                    "author_kind": "coordinator",
                    "author_id": "coordinator",
                    "author_alias": "coordinator",
                    "mentions_json": json.dumps(["parser"]),
                    "kind": "brief",
                    "body": (
                        "@parser Inspect `README.md` and `docs/architecture.md` and verify "
                        "Stage sub-tab query parameters (`taskId`, `rippleId`, `path`, `scroll`)."
                    ),
                    "attachments_json": "{}",
                    "hop": 0,
                    "created_at": rpl_created,
                },
                {
                    "ripple_id": "rpl_regress_1",
                    "bot_id": "assistant",
                    "author_kind": "worker",
                    "author_id": "tsk_regress_parser",
                    "author_alias": "parser",
                    "mentions_json": json.dumps(["verifier"]),
                    "kind": "update",
                    "body": (
                        "@verifier Completed fixture & route audit for `tsk_regress_parser` and "
                        "`rpl_regress_1`. Confirmed `token` stripping and Stage query passthrough."
                    ),
                    "attachments_json": "{}",
                    "hop": 1,
                    "created_at": iso_utc(now - timedelta(minutes=6)),
                },
                {
                    "ripple_id": "rpl_regress_1",
                    "bot_id": "assistant",
                    "author_kind": "worker",
                    "author_id": "tsk_regress_verifier",
                    "author_alias": "verifier",
                    "mentions_json": json.dumps(["coordinator"]),
                    "kind": "review",
                    "body": (
                        "@coordinator Verified `@parser` output against workspace fixtures. "
                        "All Stage sub-tab routes and inline image assets are ready."
                    ),
                    "attachments_json": "{}",
                    "hop": 2,
                    "created_at": rpl_updated,
                },
            ]
            last_post_seq = 0
            for post in ripple_posts:
                last_post_seq = schema.insert("ripple_posts", post)
            conn.execute(
                "UPDATE ripples SET coordinator_read_seq = ? WHERE id = 'rpl_regress_1'",
                (last_post_seq,),
            )

        fixture_tasks = fixture_data.get("tasks") or []
        if not isinstance(fixture_tasks, list):
            raise ValueError("fixture 'tasks' must be a list")
        for idx, raw_t in enumerate(fixture_tasks, start=1):
            if not isinstance(raw_t, dict):
                raise ValueError("each entry in fixture 'tasks' must be an object")
            task_row, task_events = _normalize_task_row(raw_t, root, now, idx)
            schema.insert("bot_tasks", task_row, replace=True)
            seeded_tasks_count += 1
            for ev in task_events:
                schema.insert("bot_task_events", ev)

        fixture_task_events = fixture_data.get("taskEvents") or []
        if not isinstance(fixture_task_events, list):
            raise ValueError("fixture 'taskEvents' must be a list")
        for idx, ev in enumerate(fixture_task_events, start=1):
            if not isinstance(ev, dict):
                raise ValueError("each entry in fixture 'taskEvents' must be an object")
            schema.insert(
                "bot_task_events",
                {
                    "task_id": str(ev.get("taskId") or ev.get("task_id") or ""),
                    "bot_id": str(ev.get("botId") or ev.get("bot_id") or "assistant"),
                    "event_type": str(
                        ev.get("eventType") or ev.get("event_type") or "status"
                    ),
                    "payload_json": _json_str(
                        ev.get("payload") if "payload" in ev else ev.get("payload_json"),
                        "{}",
                    ),
                    "created_at": str(
                        ev.get("createdAt")
                        or ev.get("created_at")
                        or iso_utc(now - timedelta(minutes=2) + timedelta(seconds=idx))
                    ),
                },
            )

        fixture_ripples = fixture_data.get("ripples") or []
        if not isinstance(fixture_ripples, list):
            raise ValueError("fixture 'ripples' must be a list")
        for idx, raw_r in enumerate(fixture_ripples, start=1):
            if not isinstance(raw_r, dict):
                raise ValueError("each entry in fixture 'ripples' must be an object")
            rid = str(raw_r.get("id") or f"rpl_fixture_{idx}")
            r_bot = str(raw_r.get("botId") or raw_r.get("bot_id") or "assistant")
            r_created = str(
                raw_r.get("createdAt")
                or raw_r.get("created_at")
                or iso_utc(now - timedelta(minutes=10))
            )
            r_updated = str(
                raw_r.get("updatedAt")
                or raw_r.get("updated_at")
                or iso_utc(now - timedelta(minutes=1))
            )
            schema.insert(
                "ripples",
                {
                    "id": rid,
                    "bot_id": r_bot,
                    "title": str(raw_r.get("title") or rid),
                    "goal": str(raw_r.get("goal") or raw_r.get("title") or rid),
                    "status": str(raw_r.get("status") or "active"),
                    "coordinator_read_seq": int(
                        raw_r.get("coordinatorReadSeq")
                        or raw_r.get("coordinator_read_seq")
                        or 0
                    ),
                    "max_turns": int(raw_r.get("maxTurns") or raw_r.get("max_turns") or 80),
                    "total_turns": int(raw_r.get("totalTurns") or raw_r.get("total_turns") or 0),
                    "total_cost_usd": float(raw_r.get("totalCostUsd") or raw_r.get("total_cost_usd") or 0.0),
                    "stall_timeout_sec": int(
                        raw_r.get("stallTimeoutSec")
                        or raw_r.get("stall_timeout_sec")
                        or 86400
                    ),
                    "created_at": r_created,
                    "updated_at": r_updated,
                    "finished_at": str(raw_r.get("finishedAt") or raw_r.get("finished_at") or ""),
                },
                replace=True,
            )
            seeded_ripples_count += 1

            raw_members = raw_r.get("members") or []
            if not isinstance(raw_members, list):
                raise ValueError(f"fixture ripple {rid!r} 'members' must be a list")
            for m_idx, raw_member in enumerate(raw_members, start=1):
                if not isinstance(raw_member, dict):
                    raise ValueError(f"fixture ripple {rid!r} member must be an object")
                merged_member = dict(raw_member)
                merged_member.setdefault("botId", r_bot)
                merged_member.setdefault("rippleId", rid)
                merged_member.setdefault("status", "waiting")
                t_row, t_evs = _normalize_task_row(
                    merged_member, root, now, 1000 * idx + m_idx
                )
                schema.insert("bot_tasks", t_row, replace=True)
                seeded_tasks_count += 1
                for ev in t_evs:
                    schema.insert("bot_task_events", ev)

            raw_posts = raw_r.get("posts") or []
            if not isinstance(raw_posts, list):
                raise ValueError(f"fixture ripple {rid!r} 'posts' must be a list")
            last_seq = 0
            for p_idx, raw_p in enumerate(raw_posts, start=1):
                if not isinstance(raw_p, dict):
                    raise ValueError(f"fixture ripple {rid!r} post must be an object")
                last_seq = schema.insert(
                    "ripple_posts",
                    {
                        "ripple_id": rid,
                        "bot_id": str(raw_p.get("botId") or raw_p.get("bot_id") or r_bot),
                        "author_kind": str(
                            raw_p.get("authorKind") or raw_p.get("author_kind") or "worker"
                        ),
                        "author_id": str(raw_p.get("authorId") or raw_p.get("author_id") or ""),
                        "author_alias": str(
                            raw_p.get("authorAlias") or raw_p.get("author_alias") or "worker"
                        ),
                        "mentions_json": _json_str(
                            raw_p.get("mentions")
                            if "mentions" in raw_p
                            else raw_p.get("mentions_json"),
                            "[]",
                        ),
                        "kind": str(raw_p.get("kind") or "update"),
                        "body": str(raw_p.get("body") or ""),
                        "attachments_json": _json_str(
                            raw_p.get("attachments")
                            if "attachments" in raw_p
                            else raw_p.get("attachments_json"),
                            "{}",
                        ),
                        "hop": int(raw_p.get("hop") or 0),
                        "created_at": str(
                            raw_p.get("createdAt")
                            or raw_p.get("created_at")
                            or iso_utc(now - timedelta(minutes=2) + timedelta(seconds=p_idx * 5))
                        ),
                    },
                )
            if last_seq and not (
                raw_r.get("coordinatorReadSeq") or raw_r.get("coordinator_read_seq")
            ):
                conn.execute(
                    "UPDATE ripples SET coordinator_read_seq = ? WHERE id = ?",
                    (last_seq, rid),
                )

        fixture_ripple_posts = fixture_data.get("ripplePosts") or []
        if not isinstance(fixture_ripple_posts, list):
            raise ValueError("fixture 'ripplePosts' must be a list")
        for p_idx, raw_p in enumerate(fixture_ripple_posts, start=1):
            if not isinstance(raw_p, dict):
                raise ValueError("each entry in fixture 'ripplePosts' must be an object")
            schema.insert(
                "ripple_posts",
                {
                    "ripple_id": str(raw_p.get("rippleId") or raw_p.get("ripple_id") or ""),
                    "bot_id": str(raw_p.get("botId") or raw_p.get("bot_id") or "assistant"),
                    "author_kind": str(
                        raw_p.get("authorKind") or raw_p.get("author_kind") or "worker"
                    ),
                    "author_id": str(raw_p.get("authorId") or raw_p.get("author_id") or ""),
                    "author_alias": str(
                        raw_p.get("authorAlias") or raw_p.get("author_alias") or "worker"
                    ),
                    "mentions_json": _json_str(
                        raw_p.get("mentions")
                        if "mentions" in raw_p
                        else raw_p.get("mentions_json"),
                        "[]",
                    ),
                    "kind": str(raw_p.get("kind") or "update"),
                    "body": str(raw_p.get("body") or ""),
                    "attachments_json": _json_str(
                        raw_p.get("attachments")
                        if "attachments" in raw_p
                        else raw_p.get("attachments_json"),
                        "{}",
                    ),
                    "hop": int(raw_p.get("hop") or 0),
                    "created_at": str(
                        raw_p.get("createdAt")
                        or raw_p.get("created_at")
                        or iso_utc(now - timedelta(minutes=1) + timedelta(seconds=p_idx))
                    ),
                },
            )

        fixture_stages = fixture_data.get("stageLatest") or {}
        if fixture_stages:
            if not isinstance(fixture_stages, dict):
                raise ValueError("fixture 'stageLatest' must be an object mapping botId -> stageRef")
            for s_bot, stage_ref in fixture_stages.items():
                if not isinstance(stage_ref, dict):
                    raise ValueError(f"fixture stageLatest[{s_bot!r}] must be an object")
                stage_obj = dict(stage_ref)
                stage_obj.setdefault("createdAt", iso_utc(now - timedelta(minutes=1)))
                schema.insert(
                    "bot_stage_latest",
                    {
                        "bot_id": str(s_bot),
                        "stage_json": json.dumps(stage_obj, ensure_ascii=False),
                        "updated_at": str(stage_obj["createdAt"]),
                    },
                    replace=True,
                )

        seeded_memories: list[dict[str, Any]] = []
        if preset in ("settings", "full"):
            for prof in (
                {
                    "profile_key": "opencode|anthropic|claude-sonnet-4",
                    "harness": "opencode",
                    "provider": "anthropic",
                    "model": "claude-sonnet-4",
                    "status": "probed",
                    "lower_bound_sec": 270,
                    "upper_bound_sec": 330,
                    "estimated_ttl_sec": 300,
                    "confidence": 0.92,
                    "sample_count": 18,
                    "last_probed_at": iso_utc(now - timedelta(hours=12)),
                    "last_observed_at": iso_utc(now - timedelta(minutes=5)),
                    "updated_at": iso_utc(now - timedelta(minutes=5)),
                },
                {
                    "profile_key": "claude|anthropic|claude-sonnet-4",
                    "harness": "claude",
                    "provider": "anthropic",
                    "model": "claude-sonnet-4",
                    "status": "learning",
                    "lower_bound_sec": 240,
                    "upper_bound_sec": 360,
                    "estimated_ttl_sec": 300,
                    "confidence": 0.78,
                    "sample_count": 9,
                    "last_probed_at": "",
                    "last_observed_at": iso_utc(now - timedelta(minutes=10)),
                    "updated_at": iso_utc(now - timedelta(minutes=10)),
                },
            ):
                schema.insert("cache_window_profiles", prof, replace=True)

            obs_rows = [
                ("opencode|anthropic|claude-sonnet-4", "assistant", "opencode", "anthropic", "claude-sonnet-4", "passive", 45, 1, 34300, 14900, 1200, iso_utc(now - timedelta(minutes=5))),
                ("opencode|anthropic|claude-sonnet-4", "assistant", "opencode", "anthropic", "claude-sonnet-4", "passive", 120, 1, 29800, 13400, 600, iso_utc(now - timedelta(minutes=18))),
                ("opencode|anthropic|claude-sonnet-4", "assistant", "opencode", "anthropic", "claude-sonnet-4", "passive", 190, 1, 26600, 11600, 800, iso_utc(now - timedelta(minutes=44))),
                ("opencode|anthropic|claude-sonnet-4", "assistant", "opencode", "anthropic", "claude-sonnet-4", "passive", 410, 0, 68400, 0, 18400, iso_utc(now - timedelta(hours=3))),
                ("claude|anthropic|claude-sonnet-4", "coder", "claude", "anthropic", "claude-sonnet-4", "passive", 85, 1, 22800, 9600, 800, iso_utc(now - timedelta(minutes=10))),
                ("claude|anthropic|claude-sonnet-4", "coder", "claude", "anthropic", "claude-sonnet-4", "passive", 150, 1, 20400, 8900, 500, iso_utc(now - timedelta(hours=1))),
            ]
            for (
                profile_key,
                bot_id,
                harness,
                provider,
                model,
                source,
                idle_sec,
                hit,
                context_tokens,
                cache_read_tokens,
                cache_write_tokens,
                created_at,
            ) in obs_rows:
                schema.insert(
                    "cache_window_observations",
                    {
                        "profile_key": profile_key,
                        "bot_id": bot_id,
                        "harness": harness,
                        "provider": provider,
                        "model": model,
                        "source": source,
                        "idle_sec": idle_sec,
                        "hit": hit,
                        "context_tokens": context_tokens,
                        "cache_read_tokens": cache_read_tokens,
                        "cache_write_tokens": cache_write_tokens,
                        "created_at": created_at,
                    },
                )

            rot2_created = iso_utc(now - timedelta(days=1, hours=2))
            rot2_completed = iso_utc(now - timedelta(days=1, hours=1, minutes=59))
            for rot_row in (
                {
                    "id": rot_payload["id"],
                    "bot_id": rot_payload["botId"],
                    "old_session_id": rot_payload["oldSessionId"],
                    "new_session_id": rot_payload["newSessionId"],
                    "harness": rot_payload["harness"],
                    "provider": rot_payload["provider"],
                    "model": rot_payload["model"],
                    "reason": rot_payload["reason"],
                    "idle_sec": rot_payload["idleSec"],
                    "effective_ttl_sec": rot_payload["effectiveTtlSec"],
                    "hit_prob": rot_payload["hitProb"],
                    "prev_context_tokens": rot_payload["prevContextTokens"],
                    "seed_messages": rot_payload["seedMessages"],
                    "seed_chars": rot_payload["seedChars"],
                    "memory_snapshot_chars": rot_payload["memorySnapshotChars"],
                    "est_seed_tokens": rot_payload["estSeedTokens"],
                    "actual_first_turn_context_tokens": rot_payload["actualFirstTurnContextTokens"],
                    "saved_tokens": rot_payload["savedTokens"],
                    "divider_msg_uid": "msg_regress_04",
                    "created_at": rot_created,
                    "completed_at": rot_completed,
                },
                {
                    "id": "rot_regress_2",
                    "bot_id": "coder",
                    "old_session_id": "ses_regress_coder_0",
                    "new_session_id": s_coder_cur,
                    "harness": "claude",
                    "provider": "anthropic",
                    "model": "claude-sonnet-4",
                    "reason": "cache_expired",
                    "idle_sec": 960,
                    "effective_ttl_sec": 300,
                    "hit_prob": 0.12,
                    "prev_context_tokens": 54200,
                    "seed_messages": 6,
                    "seed_chars": 3100,
                    "memory_snapshot_chars": 1200,
                    "est_seed_tokens": 17400,
                    "actual_first_turn_context_tokens": 18600,
                    "saved_tokens": 35600,
                    "divider_msg_uid": "",
                    "created_at": rot2_created,
                    "completed_at": rot2_completed,
                },
            ):
                schema.insert("context_rotations", rot_row, replace=True)

            seeded_memories = _seed_memory_files_and_db(schema, root, now)

        conn.commit()
    finally:
        conn.close()

    return {
        "dir": str(root),
        "port": resolved_port,
        "preset": preset,
        "dbPath": str(db_path),
        "messagesCount": len(messages),
        "mediaCount": len(seeded_media),
        "tasksCount": seeded_tasks_count,
        "ripplesCount": seeded_ripples_count,
        "memoryDocsCount": len(seeded_memories),
    }


def _find_pebble_binary(explicit: Path | str | None = None) -> Path | None:
    if explicit:
        p = Path(explicit).resolve()
        return p if p.is_file() and os.access(p, os.X_OK) else None
    repo_root = Path(__file__).resolve().parent.parent
    local_bin = repo_root / "bin" / "pebble"
    if local_bin.is_file() and os.access(local_bin, os.X_OK):
        return local_bin
    try:
        proc = subprocess.run(
            ["git", "-C", str(repo_root), "worktree", "list", "--porcelain"],
            capture_output=True,
            text=True,
            check=False,
        )
        if proc.returncode == 0:
            for line in proc.stdout.splitlines():
                if line.startswith("worktree "):
                    main_bin = Path(line[len("worktree ") :].strip()) / "bin" / "pebble"
                    if main_bin.is_file() and os.access(main_bin, os.X_OK):
                        return main_bin
                    break
    except OSError:
        pass
    return None


def _bootstrap_db_with_pebble(
    root: Path, port: int, pebble_bin: Path | str | None = None
) -> None:
    exe = _find_pebble_binary(pebble_bin)
    if exe is None:
        raise RuntimeError(
            "state/hub.db does not exist and no pebble binary was found; "
            "use 'prepare' + pebble serve bootstrap + 'populate', or pass --bin / --db-already-initialized"
        )
    env = dict(os.environ)
    for key in (
        "PEBBLE_API_TOKEN",
        "BOT_HUB_API_TOKEN",
        "PEBBLE_HUB_URL",
        "BOT_HUB_URL",
        "PEBBLE_CONFIG",
        "BOT_HUB_CONFIG",
        "PEBBLE_WEB_DIST_DIR",
    ):
        env.pop(key, None)

    log_path = root / "bootstrap.log"
    with log_path.open("wb") as log_fp:
        proc = subprocess.Popen(
            [str(exe), "serve", "-config", str(root / "config" / "bots.json")],
            cwd=str(root),
            env=env,
            stdin=subprocess.DEVNULL,
            stdout=log_fp,
            stderr=subprocess.STDOUT,
        )
    try:
        health_url = f"http://127.0.0.1:{port}/healthz"
        deadline = time.monotonic() + 15.0
        ready = False
        while time.monotonic() < deadline:
            if proc.poll() is not None:
                tail = log_path.read_text(encoding="utf-8", errors="replace")[-2000:]
                raise RuntimeError(
                    f"bootstrap pebble serve exited prematurely ({proc.returncode}): {tail}"
                )
            try:
                with urllib.request.urlopen(health_url, timeout=1.0) as resp:
                    if resp.status == 200:
                        ready = True
                        break
            except (urllib.error.URLError, TimeoutError, OSError):
                time.sleep(0.05)
        if not ready:
            raise RuntimeError(f"bootstrap pebble serve timed out waiting for {health_url}")
    finally:
        if proc.poll() is None:
            proc.send_signal(signal.SIGTERM)
            try:
                proc.wait(timeout=5.0)
            except subprocess.TimeoutExpired:
                proc.kill()
                proc.wait(timeout=3.0)
        wait_port_free(port, host="127.0.0.1", timeout=5.0)


def seed_sandbox(
    sandbox_dir: Path,
    port: int,
    preset: str = "full",
    token: str = "",
    fixture: Path | str | dict[str, Any] | None = None,
    *,
    db_already_initialized: bool = False,
    pebble_bin: Path | str | None = None,
) -> dict[str, Any]:
    prep = prepare_sandbox(
        sandbox_dir=sandbox_dir,
        port=port,
        preset=preset,
        token=token,
        fixture=fixture,
        keep_existing_db=db_already_initialized,
    )
    root = Path(prep["dir"])
    if not db_already_initialized and not (root / "state" / "hub.db").is_file():
        _bootstrap_db_with_pebble(root, port, pebble_bin=pebble_bin)
    pop = populate_sandbox(
        sandbox_dir=root,
        port=port,
        preset=preset,
        fixture=fixture,
    )
    return {
        **prep,
        **pop,
    }


def normalize_route(route: str) -> tuple[str, list[tuple[str, str]]]:
    cleaned = route.strip()
    if cleaned.startswith("#/"):
        cleaned = cleaned[2:]
    elif cleaned.startswith("#"):
        cleaned = cleaned[1:]
    if cleaned.startswith("pebble://"):
        cleaned = cleaned[len("pebble://") :]
    cleaned = cleaned.lstrip("/")

    if "?" in cleaned:
        path_part, query_part = cleaned.split("?", 1)
        params = urllib.parse.parse_qsl(query_part, keep_blank_values=False)
    else:
        path_part = cleaned
        params = []
    return path_part.strip("/"), params


def build_route_url(
    platform: str,
    base_url: str,
    route: str,
    theme: str = "",
    lang: str = "",
) -> str:
    path_part, existing_params = normalize_route(route)
    drop_keys = {"token"}
    if theme:
        drop_keys.add("theme")
    if lang:
        drop_keys.add("lang")
    filtered = [
        (k, v)
        for (k, v) in existing_params
        if k.lower() not in drop_keys
    ]
    if theme:
        filtered.append(("theme", theme))
    if lang:
        filtered.append(("lang", lang))

    query = urllib.parse.urlencode(filtered, quote_via=urllib.parse.quote)
    suffix = f"?{query}" if query else ""

    if platform == "web":
        route_path = path_part or "chat"
        return f"{base_url.rstrip('/')}/#/{route_path}{suffix}"

    if path_part == "chat":
        native_path = "close-settings"
    else:
        native_path = path_part or "close-settings"
    return f"pebble://{native_path}{suffix}"


def build_web_hash(route: str, theme: str = "", lang: str = "") -> str:
    full = build_route_url("web", "http://127.0.0.1", route, theme=theme, lang=lang)
    return full.split("http://127.0.0.1/", 1)[1]


def build_connect_url(
    base_url: str, token: str = "", ephemeral: bool = False
) -> str:
    params = [("link", base_url.rstrip("/"))]
    if token:
        params.append(("token", token))
    if ephemeral:
        params.append(("ephemeral", "1"))
    return "pebble://connect?" + urllib.parse.urlencode(
        params, quote_via=urllib.parse.quote
    )


def validate_png(path: Path) -> tuple[bool, int, str]:
    if not path.exists():
        return False, 0, "file missing"
    size = path.stat().st_size
    if size <= MIN_PNG_BYTES:
        return False, size, f"file too small ({size} bytes <= {MIN_PNG_BYTES})"
    with path.open("rb") as f:
        head = f.read(len(PNG_MAGIC))
    if head != PNG_MAGIC:
        return False, size, "invalid PNG magic header"
    return True, size, ""


DEFAULT_PREFERRED_SIMULATORS: dict[str, str] = {
    "iphone": "iPhone Air",
    "ipad": "iPad Pro 11-inch (M5)",
}

SIMULATOR_NAME_ENV_VARS: dict[str, str] = {
    "iphone": "PEBBLE_IOS_SIM_NAME",
    "ipad": "PEBBLE_IPAD_SIM_NAME",
}


def _simctl_devices_json(extra_args: list[str] | None = None) -> str | None:
    try:
        proc = subprocess.run(
            ["xcrun", "simctl", "list", "devices", *(extra_args or []), "-j"],
            capture_output=True,
            text=True,
            check=False,
        )
    except OSError:
        return None
    if proc.returncode != 0:
        return None
    return proc.stdout


def _collect_sim_candidates(
    devices_map: dict,
    kind_norm: str,
    booted_only: bool,
) -> list[tuple[str, str]]:
    candidates: list[tuple[str, str]] = []
    for runtime in sorted(devices_map.keys(), reverse=True):
        devs = devices_map.get(runtime) or []
        for dev in devs:
            if not isinstance(dev, dict):
                continue
            if booted_only and dev.get("state") != "Booted":
                continue
            name = str(dev.get("name", "")).strip()
            udid = str(dev.get("udid", "")).strip()
            if not udid:
                continue
            lname = name.lower()
            if kind_norm == "ipad" and "ipad" in lname:
                candidates.append((name, udid))
            elif kind_norm == "iphone" and "iphone" in lname:
                candidates.append((name, udid))
    return candidates


def _preferred_sim_name(kind_norm: str, preferred_name: str | None) -> str:
    if preferred_name is not None:
        return preferred_name.strip()
    return (
        os.environ.get(SIMULATOR_NAME_ENV_VARS[kind_norm], "").strip()
        or DEFAULT_PREFERRED_SIMULATORS[kind_norm]
    )


def _choose_sim_candidate(
    candidates: list[tuple[str, str]],
    preferred_name: str | None,
    kind_norm: str,
) -> tuple[str, str]:
    chosen_name, chosen_udid = candidates[0]
    pref = _preferred_sim_name(kind_norm, preferred_name)
    if pref:
        pref_lower = pref.lower()
        exact = [c for c in candidates if c[0].lower() == pref_lower]
        if exact:
            chosen_name, chosen_udid = exact[0]
        else:
            partial = [c for c in candidates if pref_lower in c[0].lower()]
            if partial:
                chosen_name, chosen_udid = partial[0]
    return chosen_name, chosen_udid


def detect_booted_simulator(
    kind: str,
    simctl_json: str | None = None,
    preferred_name: str | None = None,
    warn_stream: Any = None,
) -> str:
    kind_norm = kind.strip().lower()
    if kind_norm not in ("iphone", "ipad"):
        raise ValueError(f"unsupported simulator kind: {kind!r}")
    if simctl_json is None:
        simctl_json = _simctl_devices_json(["booted"])
    if not simctl_json:
        return ""

    try:
        data = json.loads(simctl_json)
    except json.JSONDecodeError:
        return ""

    devices_map = data.get("devices", {})
    if not isinstance(devices_map, dict):
        return ""

    candidates = _collect_sim_candidates(devices_map, kind_norm, booted_only=True)
    if not candidates:
        return ""

    chosen_name, chosen_udid = _choose_sim_candidate(candidates, preferred_name, kind_norm)

    if len(candidates) > 1:
        stream = sys.stderr if warn_stream is None else warn_stream
        if stream:
            listing = ", ".join(f"{n} ({u})" for n, u in candidates)
            stream.write(
                f"WARN: detected {len(candidates)} booted {kind_norm} simulators "
                f"({listing}); selected {chosen_name} ({chosen_udid}). "
                f"Shut down idle extra simulators with 'xcrun simctl shutdown <udid>'.\n"
            )

    return chosen_udid


def resolve_simulator(
    kind: str,
    simctl_json: str | None = None,
    preferred_name: str | None = None,
) -> str:
    kind_norm = kind.strip().lower()
    if kind_norm not in ("iphone", "ipad"):
        raise ValueError(f"unsupported simulator kind: {kind!r}")
    if simctl_json is None:
        simctl_json = _simctl_devices_json()
    if not simctl_json:
        return ""

    try:
        data = json.loads(simctl_json)
    except json.JSONDecodeError:
        return ""

    devices_map = data.get("devices", {})
    if not isinstance(devices_map, dict):
        return ""

    candidates = _collect_sim_candidates(devices_map, kind_norm, booted_only=False)
    if not candidates:
        return ""

    _, chosen_udid = _choose_sim_candidate(candidates, preferred_name, kind_norm)
    return chosen_udid


def parse_agent_desktop_window_ids(raw_json: str) -> list[str]:
    text = raw_json.strip()
    if not text:
        return []
    try:
        parsed = json.loads(text)
    except json.JSONDecodeError:
        return []

    windows: list[Any] = []
    if isinstance(parsed, list):
        windows = parsed
    elif isinstance(parsed, dict):
        if isinstance(parsed.get("data"), list):
            windows = parsed["data"]
        elif isinstance(parsed.get("data"), dict) and isinstance(
            parsed["data"].get("windows"), list
        ):
            windows = parsed["data"]["windows"]
        elif isinstance(parsed.get("windows"), list):
            windows = parsed["windows"]

    out: list[str] = []
    for win in windows:
        if not isinstance(win, dict):
            continue
        wid = win.get("id") or win.get("window_id") or win.get("windowId")
        if wid is not None and str(wid).strip():
            out.append(str(wid).strip())
    return sorted(set(out))


PLATFORM_LABELS = {
    "macos": "macOS",
    "ipad": "iPadOS",
    "ios": "iOS",
    "android": "Android",
    "web": "Web",
    "wails": "Wails Desktop",
}

PLATFORM_FONT_TIERS = {
    "macos": "macOS 桌面 6 档（`12 / 13 / 14 / 15 / 17 / 20`，`AppFont`）",
    "ipad": "iPadOS 移动 6 档（`12 / 13 / 15 / 16 / 17 / 20`，`AppFont`）",
    "ios": "iOS 移动 6 档（`12 / 13 / 15 / 16 / 17 / 20`，`AppFont`）",
    "android": "Android 移动 6 档（`12 / 13 / 15 / 16 / 17 / 20`，`PebbleFont`）",
    "web": "Web CSS Design Tokens（`web/src/styles/tokens.css`）",
    "wails": "Wails WebView（`web/src/styles/tokens.css` + `macShell.ts`）",
}

CANONICAL_PLATFORM_ORDER = ("macos", "ipad", "ios", "android", "web", "wails")


def _theme_label(theme: str) -> str:
    return {"dark": "深色", "light": "浅色", "system": "跟随系统"}.get(theme, theme)


def _append_collage_sections(
    lines: list[str],
    meta: dict[str, Any],
    collage_manifest: dict[str, Any],
    requested_targets: list[str],
    results_by_target: dict[str, dict[str, Any]],
) -> list[str]:
    skipped_notes: list[str] = []
    compare_sheets = list(collage_manifest.get("compareSheets") or [])
    cross_sheets = list(collage_manifest.get("crossSheets") or [])
    platform_sheets: dict[str, list[dict[str, Any]]] = dict(
        collage_manifest.get("platformSheets") or {}
    )

    all_compare_rows = list(collage_manifest.get("compareRows") or [])
    if not all_compare_rows:
        all_compare_rows = [
            row
            for sheet in compare_sheets
            for row in (sheet.get("rows") or [])
        ]

    if compare_sheets or all_compare_rows:
        lines.extend(["## 前后效果对比（Before vs After）", ""])
        if all_compare_rows:
            lines.extend(
                [
                    "| 端 | 路由 | 主题 / 视口 | 变化率 | 状态 |",
                    "|---|---|---|---|---|",
                ]
            )
            for row in all_compare_rows:
                t_key = str(row.get("target", ""))
                t_lbl = PLATFORM_LABELS.get(t_key, t_key or "-")
                route = str(row.get("route", "") or row.get("label", ""))
                th = str(row.get("theme", ""))
                vp = str(row.get("viewport", ""))
                tv_parts = [p for p in (_theme_label(th) if th else "", vp) if p]
                tv_text = " · ".join(tv_parts) if tv_parts else "-"
                st = str(row.get("status", "matched"))
                if st == "added":
                    diff_str, st_zh = "-", "新增"
                elif st == "removed":
                    diff_str, st_zh = "-", "改后缺失"
                else:
                    dp = row.get("diffPercent")
                    diff_str = f"{float(dp):.2f}%" if dp is not None else "-"
                    if row.get("sizeChanged"):
                        diff_str += f" ({row.get('beforeSize', '')} → {row.get('afterSize', '')})"
                    st_zh = "有变动" if row.get("changed") else "无变化"
                lines.append(f"| {t_lbl} | `{route}` | {tv_text} | `{diff_str}` | {st_zh} |")
            lines.append("")

        if compare_sheets:
            for sheet in compare_sheets:
                title = str(sheet.get("title") or "改前 vs 改后 视觉对比")
                lines.append(f"![{title}]({sheet['path']})")
            lines.append("")
        else:
            lines.append("> 所有匹配项均无像素变动（已按 `--only-changed` 跳过对比拼图渲染）。")
            lines.append("")

    if cross_sheets:
        only_mac_ipad = all(
            set(s.get("targets") or []) == {"macos", "ipad"} for s in cross_sheets
        )
        heading = (
            "## 跨端并排对比（macOS vs iPadOS）"
            if only_mac_ipad
            else "## 跨端并排对比"
        )
        lines.extend([heading, ""])
        for sheet in cross_sheets:
            title = str(sheet.get("title") or "跨端并排对比")
            lines.append(f"![{title}]({sheet['path']})")
        lines.append("")

    for target in requested_targets:
        res = results_by_target[target]
        label = PLATFORM_LABELS.get(target, target)
        status = str(res.get("status", "skipped"))
        reason = str(res.get("reason", "")).strip()
        captures = list(res.get("captures") or [])
        valid_caps = [c for c in captures if c.get("valid")]
        invalid_caps = [c for c in captures if not c.get("valid")]

        t_sheets = list(platform_sheets.get(target) or [])
        if t_sheets:
            lines.append(f"## {label}")
            lines.append("")
            for sheet in t_sheets:
                title = str(sheet.get("title") or label)
                lines.append(f"![{title}]({sheet['path']})")
            lines.append("")
        elif not valid_caps:
            skip_msg = reason or "未产出有效截图"
            if not compare_sheets:
                lines.append(f"## {label}")
                lines.append("")
                lines.append(f"> 已跳过：{skip_msg}")
                lines.append("")
            skipped_notes.append(f"- **{label}**：{skip_msg}")
            continue

        if status != "ok" and reason:
            skipped_notes.append(f"- **{label}**：{reason}")
        for bad in invalid_caps:
            b_route = bad.get("route", "")
            b_theme = bad.get("theme", "")
            b_vp = bad.get("viewport", "")
            b_err = bad.get("error", "invalid PNG")
            vp_note = f" / {b_vp}" if b_vp else ""
            skipped_notes.append(
                f"- **{label}**（`{b_route}` / `{b_theme}`{vp_note}）：{b_err}"
            )

    return skipped_notes


def generate_gallery_markdown(
    meta: dict[str, Any],
    collage_manifest: dict[str, Any] | None = None,
) -> str:
    sandbox_url = str(meta.get("url", ""))
    parsed = urllib.parse.urlparse(sandbox_url)
    port_str = str(parsed.port or meta.get("port") or "unknown")
    routes = list(meta.get("routes") or [])
    themes = list(meta.get("themes") or [])
    lang = str(meta.get("lang") or "zh-CN")
    cleanup_status = str(meta.get("cleanupStatus") or "待确认")
    generated_at = str(meta.get("generatedAt") or iso_utc(datetime.now(timezone.utc)))
    results_by_target: dict[str, dict[str, Any]] = {}
    for entry in meta.get("targets") or []:
        t = str(entry.get("target", "")).lower()
        if t:
            results_by_target[t] = entry

    requested_targets = [
        t for t in CANONICAL_PLATFORM_ORDER if t in results_by_target
    ] + [t for t in results_by_target if t not in CANONICAL_PLATFORM_ORDER]

    font_tiers = [
        PLATFORM_FONT_TIERS[t] for t in requested_targets if t in PLATFORM_FONT_TIERS
    ]

    if collage_manifest is None and isinstance(meta.get("collageManifest"), dict):
        collage_manifest = meta["collageManifest"]

    use_collages = bool(
        collage_manifest
        and (
            collage_manifest.get("compareSheets")
            or collage_manifest.get("compareRows")
            or collage_manifest.get("crossSheets")
            or collage_manifest.get("platformSheets")
        )
    )

    lines: list[str] = [
        "# UI 视觉回归截图画廊报告",
        "",
        "## 元数据",
        "",
        f"- **生成时间**：`{generated_at}`",
        f"- **隔离测试服务**：`{sandbox_url}`（端口 `{port_str}`）",
        f"- **字号档位**：{'；'.join(font_tiers) if font_tiers else '按各端规范'}",
        f"- **覆盖路由**：{', '.join(f'`{r}`' for r in routes) if routes else '未指定'}",
        f"- **覆盖主题 / 语言**：{', '.join(f'`{th}`' for th in themes)} / `{lang}`",
    ]
    if use_collages and collage_manifest is not None:
        raw_cnt = int(collage_manifest.get("rawCount") or 0)
        col_cnt = int(collage_manifest.get("collageCount") or 0)
        tok = collage_manifest.get("tokenEstimate") or {}
        tok_suffix = ""
        if tok.get("rawEstTokens"):
            tok_suffix = (
                f"；图片 Token 估算 `{tok['rawEstTokens']}` → `{tok['collageEstTokens']}`"
                f"（节省 `{tok.get('savedPercent', 0)}%`）"
            )
        base_info = collage_manifest.get("baseline")
        if isinstance(base_info, dict):
            lines.append(
                f"- **交付形式**：前后对比拼图（共 `{base_info.get('totalPairs', 0)}` 组，变动 `{base_info.get('changedCount', 0)}` 组，无变化 `{base_info.get('unchangedCount', 0)}` 组；输出 `{col_cnt}` 张拼图{tok_suffix}）"
            )
            base_src = str(base_info.get("sourcePath") or "")
            base_commit = str(base_info.get("gitCommit") or "")
            commit_note = f"（commit `{base_commit}`）" if base_commit else ""
            if base_src:
                lines.append(f"- **对比基线**：`{base_src}`{commit_note}")
        else:
            lines.append(
                f"- **交付形式**：拼图画廊（`{raw_cnt}` 张原图 → `{col_cnt}` 张拼图{tok_suffix}）"
            )
    lines.extend(
        [
            f"- **清理状态**：{cleanup_status}",
            "",
        ]
    )

    if use_collages and collage_manifest is not None:
        skipped_notes = _append_collage_sections(
            lines, meta, collage_manifest, requested_targets, results_by_target
        )
    else:
        macos_res = results_by_target.get("macos")
        ipad_res = results_by_target.get("ipad")
        if macos_res and ipad_res:
            mac_valid = {
                (c.get("route", ""), c.get("theme", "")): c
                for c in (macos_res.get("captures") or [])
                if c.get("valid")
            }
            ipad_valid = {
                (c.get("route", ""), c.get("theme", "")): c
                for c in (ipad_res.get("captures") or [])
                if c.get("valid")
            }
            shared_pairs = [
                (r, th)
                for r in routes
                for th in themes
                if (r, th) in mac_valid and (r, th) in ipad_valid
            ]
            for key in mac_valid:
                if key in ipad_valid and key not in shared_pairs:
                    shared_pairs.append(key)

            if shared_pairs:
                lines.extend(["## 跨端并排对比（macOS vs iPadOS）", ""])
                for route, theme in shared_pairs:
                    mc = mac_valid[(route, theme)]
                    ic = ipad_valid[(route, theme)]
                    th_zh = _theme_label(theme)
                    lines.append(f"### `{route}`（{th_zh}）")
                    lines.append("")
                    lines.append(f"![macOS — {route}（{th_zh}）]({mc['path']})")
                    lines.append(f"![iPadOS — {route}（{th_zh}）]({ic['path']})")
                    lines.append("")

        skipped_notes = []

        for target in requested_targets:
            res = results_by_target[target]
            label = PLATFORM_LABELS.get(target, target)
            status = str(res.get("status", "skipped"))
            reason = str(res.get("reason", "")).strip()
            captures = list(res.get("captures") or [])
            valid_caps = [c for c in captures if c.get("valid")]
            invalid_caps = [c for c in captures if not c.get("valid")]

            lines.append(f"## {label}")
            lines.append("")
            if not valid_caps:
                skip_msg = reason or "未产出有效截图"
                lines.append(f"> 已跳过：{skip_msg}")
                lines.append("")
                skipped_notes.append(f"- **{label}**：{skip_msg}")
                continue

            for cap in valid_caps:
                route = str(cap.get("route", ""))
                theme = str(cap.get("theme", ""))
                viewport = str(cap.get("viewport", "")).strip()
                th_zh = _theme_label(theme)
                vp_suffix = f" · {viewport}" if viewport else ""
                caption = f"{label} — {route}（{th_zh}{vp_suffix}）"
                lines.append(f"![{caption}]({cap['path']})")
            lines.append("")

            if status != "ok" and reason:
                skipped_notes.append(f"- **{label}**：{reason}")
            for bad in invalid_caps:
                b_route = bad.get("route", "")
                b_theme = bad.get("theme", "")
                b_vp = bad.get("viewport", "")
                b_err = bad.get("error", "invalid PNG")
                vp_note = f" / {b_vp}" if b_vp else ""
                skipped_notes.append(
                    f"- **{label}**（`{b_route}` / `{b_theme}`{vp_note}）：{b_err}"
                )

    lines.append("## 未覆盖 / 跳过项")
    lines.append("")
    if skipped_notes:
        lines.extend(skipped_notes)
    else:
        lines.append("- 无（本次请求的全部目标端与状态均已生成有效截图）。")
    lines.append("")

    if use_collages and collage_manifest is not None:
        raw_caps = list(collage_manifest.get("rawCaptures") or [])
        if raw_caps:
            lines.append("<details>")
            lines.append(f"<summary>原始单图索引（共 {len(raw_caps)} 张，按需展开查看原图）</summary>")
            lines.append("")
            for rc in raw_caps:
                lines.append(f"- **{rc.get('label', '')}**：`{rc.get('path', '')}`")
            lines.append("")
            lines.append("</details>")
            lines.append("")

    return "\n".join(lines)


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description="Pebble regression sandbox & gallery helper")
    sub = parser.add_subparsers(dest="cmd", required=True)

    p_port = sub.add_parser("free-port", help="Allocate a free 127.0.0.1 port (!= 3789)")
    p_port.add_argument("--host", default="127.0.0.1")

    p_tok = sub.add_parser("gen-token", help="Generate an ephemeral regression API token")
    p_tok.add_argument("--prefix", default="regress_")

    p_wait = sub.add_parser("wait-port-free", help="Wait until TCP port stops accepting connections")
    p_wait.add_argument("--host", default="127.0.0.1")
    p_wait.add_argument("--port", type=int, required=True)
    p_wait.add_argument("--timeout", type=float, default=5.0)

    p_prep = sub.add_parser(
        "prepare",
        help="Phase 1: Write isolated config/bots.json and workspace files (no SQLite DB yet)",
    )
    p_prep.add_argument("--dir", required=True)
    p_prep.add_argument("--port", type=int, required=True)
    p_prep.add_argument("--preset", default="full", choices=VALID_PRESETS)
    p_prep.add_argument("--token", default="")
    p_prep.add_argument("--fixture", default="")

    p_pop = sub.add_parser(
        "populate",
        help="Phase 2: Populate Go-migrated state/hub.db, media files, and JSONL mirror",
    )
    p_pop.add_argument("--dir", required=True)
    p_pop.add_argument("--port", type=int, default=None)
    p_pop.add_argument("--preset", default="full", choices=VALID_PRESETS)
    p_pop.add_argument("--fixture", default="")

    p_seed = sub.add_parser(
        "seed",
        help="Prepare, bootstrap via pebble serve (unless --db-already-initialized), and populate",
    )
    p_seed.add_argument("--dir", required=True)
    p_seed.add_argument("--port", type=int, required=True)
    p_seed.add_argument("--preset", default="full", choices=VALID_PRESETS)
    p_seed.add_argument("--token", default="")
    p_seed.add_argument("--fixture", default="")
    p_seed.add_argument("--db-already-initialized", action="store_true")
    p_seed.add_argument("--bin", default="")

    p_route = sub.add_parser("route-url", help="Build unified Web or Native route URL")
    p_route.add_argument("--platform", required=True, choices=("web", "macos", "ios", "ipad", "android"))
    p_route.add_argument("--base-url", required=True)
    p_route.add_argument("--route", required=True)
    p_route.add_argument("--theme", default="")
    p_route.add_argument("--lang", default="")
    p_route.add_argument("--hash-only", action="store_true")

    p_conn = sub.add_parser("connect-url", help="Build native pebble://connect deep link")
    p_conn.add_argument("--base-url", required=True)
    p_conn.add_argument("--token", default="")
    p_conn.add_argument(
        "--ephemeral",
        action="store_true",
        help="Append ephemeral=1 so native clients do not overwrite persisted Hub pairing",
    )

    p_sim = sub.add_parser(
        "detect-sim",
        help="Detect booted iPhone or iPad simulator UDID (prefers canonical model)",
    )
    p_sim.add_argument("--kind", required=True, choices=("iphone", "ipad"))
    p_sim.add_argument(
        "--preferred-name",
        default=None,
        help="Preferred simulator device name (defaults to PEBBLE_IOS_SIM_NAME / PEBBLE_IPAD_SIM_NAME or canonical model)",
    )

    p_resolve = sub.add_parser(
        "resolve-sim",
        help="Resolve canonical iPhone or iPad simulator UDID regardless of boot state",
    )
    p_resolve.add_argument("--kind", required=True, choices=("iphone", "ipad"))
    p_resolve.add_argument(
        "--preferred-name",
        default=None,
        help="Preferred simulator device name (defaults to PEBBLE_IOS_SIM_NAME / PEBBLE_IPAD_SIM_NAME or canonical model)",
    )

    sub.add_parser("window-ids", help="Extract window IDs from agent-desktop list-windows JSON on stdin")

    p_png = sub.add_parser("check-png", help="Verify PNG file exists, >1KB, and has valid header")
    p_png.add_argument("path")

    p_gal = sub.add_parser("generate-gallery", help="Generate Markdown gallery report from run JSON")
    p_gal.add_argument("--meta", required=True)
    p_gal.add_argument("--out", required=True)
    p_gal.add_argument("--collage-manifest", default="")

    args = parser.parse_args(argv)

    if args.cmd == "free-port":
        print(pick_free_port(args.host))
        return 0
    if args.cmd == "gen-token":
        print(f"{args.prefix}{secrets.token_hex(12)}")
        return 0
    if args.cmd == "wait-port-free":
        ok = wait_port_free(args.port, host=args.host, timeout=args.timeout)
        return 0 if ok else 1
    if args.cmd == "prepare":
        summary = prepare_sandbox(
            sandbox_dir=Path(args.dir),
            port=args.port,
            preset=args.preset,
            token=args.token,
            fixture=args.fixture or None,
        )
        print(json.dumps(summary))
        return 0
    if args.cmd == "populate":
        summary = populate_sandbox(
            sandbox_dir=Path(args.dir),
            port=args.port,
            preset=args.preset,
            fixture=args.fixture or None,
        )
        print(json.dumps(summary))
        return 0
    if args.cmd == "seed":
        summary = seed_sandbox(
            sandbox_dir=Path(args.dir),
            port=args.port,
            preset=args.preset,
            token=args.token,
            fixture=args.fixture or None,
            db_already_initialized=bool(args.db_already_initialized),
            pebble_bin=args.bin or None,
        )
        print(json.dumps(summary))
        return 0
    if args.cmd == "route-url":
        if args.hash_only and args.platform == "web":
            print(build_web_hash(args.route, theme=args.theme, lang=args.lang))
        else:
            print(
                build_route_url(
                    args.platform,
                    args.base_url,
                    args.route,
                    theme=args.theme,
                    lang=args.lang,
                )
            )
        return 0
    if args.cmd == "connect-url":
        print(
            build_connect_url(
                args.base_url, token=args.token, ephemeral=bool(args.ephemeral)
            )
        )
        return 0
    if args.cmd == "detect-sim":
        print(detect_booted_simulator(args.kind, preferred_name=args.preferred_name))
        return 0
    if args.cmd == "resolve-sim":
        print(resolve_simulator(args.kind, preferred_name=args.preferred_name))
        return 0
    if args.cmd == "window-ids":
        for wid in parse_agent_desktop_window_ids(sys.stdin.read()):
            print(wid)
        return 0
    if args.cmd == "check-png":
        ok, size, err = validate_png(Path(args.path))
        print(json.dumps({"valid": ok, "bytes": size, "error": err}))
        return 0 if ok else 1
    if args.cmd == "generate-gallery":
        meta_data = json.loads(Path(args.meta).read_text(encoding="utf-8"))
        manifest_data = None
        if args.collage_manifest:
            mp = Path(args.collage_manifest)
            if mp.is_file():
                manifest_data = json.loads(mp.read_text(encoding="utf-8"))
        md = generate_gallery_markdown(meta_data, collage_manifest=manifest_data)
        out_path = Path(args.out)
        out_path.parent.mkdir(parents=True, exist_ok=True)
        out_path.write_text(md, encoding="utf-8")
        print(str(out_path.resolve()))
        return 0

    return 2


if __name__ == "__main__":
    raise SystemExit(main())
