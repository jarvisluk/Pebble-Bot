#!/usr/bin/env python3
"""Unit and end-to-end smoke tests for regression sandbox, seeder, and gallery tools."""

from __future__ import annotations

import io
import json
import os
import re
import shutil
import sqlite3
import subprocess
import sys
import tempfile
import unittest
import urllib.error
import urllib.request
from pathlib import Path

SCRIPTS_DIR = Path(__file__).resolve().parent
REPO_ROOT = SCRIPTS_DIR.parent
sys.path.insert(0, str(SCRIPTS_DIR))

import regression_seed as rs  # noqa: E402


def _write_fake_png(path: Path, size: int = 2048) -> Path:
    path.parent.mkdir(parents=True, exist_ok=True)
    payload = rs.PNG_MAGIC + (b"\x00" * max(0, size - len(rs.PNG_MAGIC)))
    path.write_bytes(payload)
    return path


def _parse_go_version_tuple(raw: str) -> tuple[int, int, int] | None:
    m = re.search(r"(\d+)\.(\d+)(?:\.(\d+))?", raw)
    if not m:
        return None
    return int(m.group(1)), int(m.group(2)), int(m.group(3) or 0)


def _go_mod_required_version(repo_root: Path) -> tuple[int, int, int] | None:
    go_mod = repo_root / "go.mod"
    if not go_mod.is_file():
        return None
    for line in go_mod.read_text(encoding="utf-8").splitlines():
        m = re.match(r"^\s*go\s+(\d+\.\d+(?:\.\d+)?)\s*$", line)
        if m:
            return _parse_go_version_tuple(m.group(1))
    return None


def _installed_go_version(go_bin: str) -> tuple[int, int, int] | None:
    env = dict(os.environ)
    env["GOTOOLCHAIN"] = "local"
    proc = subprocess.run(
        [go_bin, "version"],
        capture_output=True,
        text=True,
        env=env,
        check=False,
    )
    if proc.returncode != 0:
        return None
    m = re.search(r"\bgo(\d+\.\d+(?:\.\d+)?)\b", proc.stdout)
    return _parse_go_version_tuple(m.group(1)) if m else None


def _resolve_or_build_pebble_bin() -> tuple[str, tempfile.TemporaryDirectory[str] | None]:
    """Locate bin/pebble (current worktree or main worktree) or build ./cmd/pebble once."""
    local_bin = REPO_ROOT / "bin" / "pebble"
    if local_bin.is_file() and os.access(local_bin, os.X_OK):
        return str(local_bin), None

    found = rs._find_pebble_binary()
    if found is not None:
        return str(found), None

    go_bin = shutil.which("go")
    if not go_bin:
        raise unittest.SkipTest("go toolchain and bin/pebble unavailable")

    req_ver = _go_mod_required_version(REPO_ROOT)
    got_ver = _installed_go_version(go_bin)
    if req_ver is not None and (got_ver is None or got_ver < req_ver):
        raise unittest.SkipTest(
            f"bin/pebble not built and installed Go {got_ver} < go.mod requirement {req_ver}"
        )

    temp_dir = tempfile.TemporaryDirectory(prefix="pebble-test-bin-")
    built = Path(temp_dir.name) / "pebble"
    tags_file = SCRIPTS_DIR / "go-build-tags.txt"
    cmd = [go_bin, "build"]
    if tags_file.is_file():
        tags = [
            ln.strip()
            for ln in tags_file.read_text(encoding="utf-8").splitlines()
            if ln.strip() and not ln.strip().startswith("#")
        ]
        if tags:
            cmd.append(f"-tags={','.join(tags)}")
    cmd.extend(["-o", str(built), "./cmd/pebble"])
    env = dict(os.environ)
    env["GOTOOLCHAIN"] = "local"
    subprocess.run(cmd, cwd=REPO_ROOT, env=env, check=True, capture_output=True, text=True)
    return str(built), temp_dir


class RegressionSeedTests(unittest.TestCase):
    _temp_bin_dir: tempfile.TemporaryDirectory[str] | None = None
    _temp_db_dir: tempfile.TemporaryDirectory[str] | None = None
    _pebble_bin: str = ""
    _template_db: Path | None = None

    @classmethod
    def setUpClass(cls) -> None:
        cls._pebble_bin, cls._temp_bin_dir = _resolve_or_build_pebble_bin()
        # Bootstrap ONE real Go-migrated SQLite hub.db template for fast unit tests.
        cls._temp_db_dir = tempfile.TemporaryDirectory(prefix="pebble-schema-tpl-")
        tpl_root = Path(cls._temp_db_dir.name)
        port = rs.pick_free_port()
        rs.prepare_sandbox(tpl_root, port=port, preset="chat", token="tok_tpl")
        rs._bootstrap_db_with_pebble(tpl_root, port=port, pebble_bin=cls._pebble_bin)
        cls._template_db = tpl_root / "state" / "hub.db"
        assert cls._template_db.is_file()

    @classmethod
    def tearDownClass(cls) -> None:
        if cls._temp_db_dir is not None:
            cls._temp_db_dir.cleanup()
        if cls._temp_bin_dir is not None:
            cls._temp_bin_dir.cleanup()

    def _copy_template_db(self, root: Path) -> Path:
        assert self._template_db is not None
        dst = root / "state" / "hub.db"
        dst.parent.mkdir(parents=True, exist_ok=True)
        shutil.copy2(self._template_db, dst)
        return dst

    def test_no_hardcoded_ddl_in_seeder(self) -> None:
        src = (SCRIPTS_DIR / "regression_seed.py").read_text(encoding="utf-8")
        self.assertIsNone(
            re.search(r"\bCREATE\s+(?:VIRTUAL\s+)?(?:TABLE|INDEX|TRIGGER)\b", src, re.IGNORECASE)
        )
        self.assertNotIn("SCHEMA_SQL", src)

    def test_pick_free_port_avoids_default_and_non_loopback(self) -> None:
        port = rs.pick_free_port("127.0.0.1")
        self.assertGreater(port, 1024)
        self.assertLessEqual(port, 65535)
        self.assertNotEqual(port, rs.FORBIDDEN_DEFAULT_PORT)

        with self.assertRaises(ValueError):
            rs.pick_free_port("0.0.0.0")

    def test_prepare_and_seed_reject_default_port_and_repo_root(self) -> None:
        with tempfile.TemporaryDirectory() as td:
            with self.assertRaises(ValueError):
                rs.prepare_sandbox(Path(td), port=3789, preset="full")
            with self.assertRaises(ValueError):
                rs.seed_sandbox(Path(td), port=3789, preset="full")

        with self.assertRaises(ValueError):
            rs.prepare_sandbox(REPO_ROOT, port=41234, preset="full")
        with self.assertRaises(ValueError):
            rs.seed_sandbox(REPO_ROOT, port=41234, preset="full")

    def test_prepare_writes_config_and_workspaces_without_db(self) -> None:
        with tempfile.TemporaryDirectory() as td:
            root = Path(td)
            port = rs.pick_free_port()
            summary = rs.prepare_sandbox(root, port=port, preset="full", token="tok_prep")
            self.assertEqual(summary["port"], port)
            self.assertEqual(summary["botsCount"], 2)
            self.assertTrue((root / "config" / "bots.json").is_file())
            self.assertTrue((root / "workspaces" / "assistant" / "README.md").is_file())
            self.assertTrue((root / "workspaces" / "assistant" / "docs" / "architecture.md").is_file())
            self.assertFalse((root / "state" / "hub.db").exists())

    def test_populate_requires_go_migrated_db(self) -> None:
        with tempfile.TemporaryDirectory() as td:
            root = Path(td)
            port = rs.pick_free_port()
            rs.prepare_sandbox(root, port=port, preset="full")
            with self.assertRaises(FileNotFoundError):
                rs.populate_sandbox(root, port=port, preset="full")

            # Empty SQLite file without Go-created tables must fail cleanly
            empty_db = root / "state" / "hub.db"
            sqlite3.connect(str(empty_db)).close()
            with self.assertRaises(RuntimeError) as ctx:
                rs.populate_sandbox(root, port=port, preset="full")
            self.assertIn("missing required tables", str(ctx.exception))

    def test_seed_full_preset_schema_and_fixtures(self) -> None:
        with tempfile.TemporaryDirectory() as td:
            root = Path(td)
            port = rs.pick_free_port()
            self._copy_template_db(root)
            summary = rs.seed_sandbox(
                root,
                port=port,
                preset="full",
                token="tok_test_123",
                db_already_initialized=True,
            )
            self.assertEqual(summary["port"], port)
            self.assertGreaterEqual(summary["messagesCount"], 10)
            self.assertGreaterEqual(summary["mediaCount"], 2)
            self.assertGreaterEqual(summary["tasksCount"], 3)
            self.assertGreaterEqual(summary["ripplesCount"], 1)
            self.assertGreaterEqual(summary["memoryDocsCount"], 5)

            # Verify config/bots.json structure and disabled background jobs
            cfg = json.loads((root / "config" / "bots.json").read_text(encoding="utf-8"))
            self.assertEqual(cfg["http"]["host"], "127.0.0.1")
            self.assertEqual(cfg["http"]["port"], port)
            self.assertEqual(cfg["http"]["apiToken"], "tok_test_123")
            self.assertTrue(cfg["onboardingCompleted"])
            self.assertFalse(cfg["sessionContext"]["autoRotate"])
            self.assertFalse(cfg["sessionContext"]["autoCompact"])
            self.assertTrue(cfg["sessionContext"]["showContextStats"])
            self.assertFalse(cfg["memory"]["dream"]["enabled"])
            self.assertFalse(cfg["memory"]["embedding"]["enabled"])
            self.assertFalse(cfg["push"]["enabled"])
            self.assertFalse(cfg["desktop"]["autoInstall"])

            bot_ids = [b["id"] for b in cfg["bots"]]
            self.assertEqual(bot_ids, ["assistant", "coder"])
            for bot in cfg["bots"]:
                for sched in bot.get("schedules", []):
                    self.assertFalse(sched["enabled"])

            # Verify workspace fixtures, memory files, and 2 real PNG media assets
            for bot_id in ("assistant", "coder"):
                ws = root / "workspaces" / bot_id
                self.assertTrue((ws / "README.md").is_file())
                self.assertTrue((ws / "sample.go").is_file())
                self.assertTrue((ws / "notes.txt").is_file())
                self.assertTrue((ws / "docs" / "architecture.md").is_file())
            self.assertTrue((root / "workspaces" / "_shared" / "USER.md").is_file())
            self.assertTrue(
                (root / "workspaces" / "_shared" / "memory" / "MEMORY.md").is_file()
            )

            for mid, fname in (
                ("med_1733000001001_a1b2c3d4.png", "layout-dark.png"),
                ("med_1733000001002_e5f60718.png", "layout-light.png"),
            ):
                mpath = root / "state" / "media" / mid
                self.assertTrue(mpath.is_file())
                raw = mpath.read_bytes()
                self.assertTrue(raw.startswith(rs.PNG_MAGIC))
                self.assertIn(b"IHDR", raw[:32])
                self.assertIn(b"IEND", raw[-16:])
                upath = root / "workspaces" / "assistant" / ".uploads" / f"{mid}-{fname}"
                self.assertTrue(upath.is_file())

            # Verify SQLite integrity, tables, columns, FTS triggers, and seeded rows
            conn = sqlite3.connect(str(root / "state" / "hub.db"))
            try:
                integrity = conn.execute("PRAGMA integrity_check").fetchone()[0]
                self.assertEqual(integrity, "ok")

                legacy_flag = conn.execute(
                    "SELECT value FROM meta WHERE key = 'legacy_imported'"
                ).fetchone()[0]
                self.assertEqual(legacy_flag, "1")

                roles = {
                    r[0]
                    for r in conn.execute(
                        "SELECT DISTINCT role FROM messages WHERE bot_id = 'assistant'"
                    ).fetchall()
                }
                self.assertTrue(
                    {"user", "assistant", "agent_reply", "context_rotation", "system", "stage"}.issubset(
                        roles
                    )
                )

                # User message with [Image #1] and [Image #2] inline references
                img_msg = conn.execute(
                    "SELECT text, media_json FROM messages WHERE msg_uid = 'msg_regress_09'"
                ).fetchone()
                self.assertIsNotNone(img_msg)
                self.assertIn("[Image #1]", img_msg[0])
                self.assertIn("[Image #2]", img_msg[0])
                media_list = json.loads(img_msg[1])
                self.assertEqual(len(media_list), 2)
                self.assertEqual(media_list[0]["url"], "/api/media/med_1733000001001_a1b2c3d4.png")
                self.assertEqual(media_list[1]["url"], "/api/media/med_1733000001002_e5f60718.png")

                err_row = conn.execute(
                    "SELECT text FROM messages WHERE role = 'system' AND sender = 'error'"
                ).fetchone()
                self.assertIsNotNone(err_row)
                self.assertIn("HTTP 429", err_row[0])

                # FTS5 trigger populated messages_fts
                fts_hits = conn.execute(
                    "SELECT COUNT(*) FROM messages_fts WHERE messages_fts MATCH '\"sandbox\"'"
                ).fetchone()[0]
                self.assertGreaterEqual(fts_hits, 1)

                # Sub-bot task tsk_regress_parser & Ripple rpl_regress_1
                parser_row = conn.execute(
                    "SELECT bot_id, status, alias, role, ripple_id FROM bot_tasks WHERE id = 'tsk_regress_parser'"
                ).fetchone()
                self.assertEqual(
                    parser_row, ("assistant", "waiting", "parser", "worker", "rpl_regress_1")
                )
                parser_ev_types = [
                    r[0]
                    for r in conn.execute(
                        "SELECT event_type FROM bot_task_events WHERE task_id = 'tsk_regress_parser' ORDER BY seq ASC"
                    ).fetchall()
                ]
                self.assertIn("message", parser_ev_types)
                self.assertIn("tool_use", parser_ev_types)
                self.assertIn("status", parser_ev_types)
                self.assertGreaterEqual(len(parser_ev_types), 6)

                ripple_row = conn.execute(
                    "SELECT bot_id, status, stall_timeout_sec FROM ripples WHERE id = 'rpl_regress_1'"
                ).fetchone()
                self.assertEqual(ripple_row[0], "assistant")
                self.assertEqual(ripple_row[1], "active")
                self.assertGreaterEqual(ripple_row[2], 86400)

                member_aliases = [
                    r[0]
                    for r in conn.execute(
                        "SELECT alias FROM bot_tasks WHERE ripple_id = 'rpl_regress_1' ORDER BY created_at ASC"
                    ).fetchall()
                ]
                self.assertIn("parser", member_aliases)
                self.assertGreaterEqual(
                    conn.execute(
                        "SELECT COUNT(*) FROM ripple_posts WHERE ripple_id = 'rpl_regress_1'"
                    ).fetchone()[0],
                    3,
                )

                # Tasks, routines, context stats, cache windows, stage, and memory
                self.assertGreaterEqual(
                    conn.execute(
                        "SELECT COUNT(*) FROM bot_tasks WHERE status = 'completed'"
                    ).fetchone()[0],
                    1,
                )
                self.assertGreaterEqual(
                    conn.execute("SELECT COUNT(*) FROM routine_runs").fetchone()[0], 2
                )
                self.assertGreaterEqual(
                    conn.execute("SELECT COUNT(*) FROM cache_window_profiles").fetchone()[0],
                    2,
                )
                self.assertGreaterEqual(
                    conn.execute(
                        "SELECT COUNT(*) FROM cache_window_observations"
                    ).fetchone()[0],
                    6,
                )
                self.assertGreaterEqual(
                    conn.execute("SELECT COUNT(*) FROM context_rotations").fetchone()[0],
                    2,
                )
                self.assertGreaterEqual(
                    conn.execute("SELECT COUNT(*) FROM bot_stage_latest").fetchone()[0],
                    2,
                )
                self.assertGreaterEqual(
                    conn.execute("SELECT COUNT(*) FROM memory_docs").fetchone()[0], 5
                )
                self.assertGreaterEqual(
                    conn.execute("SELECT COUNT(*) FROM memory_fts_uni").fetchone()[0], 5
                )
            finally:
                conn.close()

            # Verify JSONL mirror files preserve media array
            jsonl_lines = [
                json.loads(line)
                for line in (root / "state" / "messages" / "assistant.jsonl")
                .read_text(encoding="utf-8")
                .splitlines()
                if line.strip()
            ]
            self.assertGreaterEqual(len(jsonl_lines), 9)
            img_jsonl = [m for m in jsonl_lines if m.get("id") == "msg_regress_09"]
            self.assertEqual(len(img_jsonl), 1)
            self.assertEqual(len(img_jsonl[0].get("media") or []), 2)

    def test_all_presets_seed_cleanly(self) -> None:
        for preset in rs.VALID_PRESETS:
            with tempfile.TemporaryDirectory() as td:
                root = Path(td)
                port = rs.pick_free_port()
                self._copy_template_db(root)
                summary = rs.seed_sandbox(
                    root, port=port, preset=preset, db_already_initialized=True
                )
                self.assertEqual(summary["preset"], preset)
                self.assertTrue((root / "state" / "hub.db").is_file())
                if preset in ("stage", "full"):
                    self.assertGreaterEqual(summary["mediaCount"], 2)
                    self.assertGreaterEqual(summary["ripplesCount"], 1)

    def test_fixture_overlay_bots_files_messages_tasks_ripples(self) -> None:
        with tempfile.TemporaryDirectory() as td:
            root = Path(td) / "sandbox"
            fixture_path = Path(td) / "overlay.json"
            fixture_payload = {
                "bots": [
                    {
                        "id": "designer",
                        "name": "UI Designer",
                        "description": "Checks visual spacing",
                        "color": "#e07a5f",
                    }
                ],
                "workspaceFiles": [
                    {
                        "botId": "designer",
                        "path": "spec/tokens.md",
                        "content": "# Design Tokens\n",
                    },
                    {
                        "path": "_shared/OVERLAY.md",
                        "content": "Shared overlay doc\n",
                    },
                ],
                "media": [
                    {
                        "id": "med_1733000009001_deadbeef.png",
                        "name": "custom-card.png",
                        "botId": "designer",
                        "color": "#3d5a80",
                    }
                ],
                "sessions": [
                    {
                        "id": "ses_designer_1",
                        "botId": "designer",
                        "title": "Design tokens audit",
                    }
                ],
                "messages": [
                    {
                        "id": "msg_designer_01",
                        "botId": "designer",
                        "role": "user",
                        "text": "Inspect [Image #1] card contrast.",
                        "media": [
                            {
                                "id": "med_1733000009001_deadbeef.png",
                                "kind": "image",
                                "url": "/api/media/med_1733000009001_deadbeef.png",
                                "mimeType": "image/png",
                                "name": "custom-card.png",
                            }
                        ],
                    }
                ],
                "tasks": [
                    {
                        "id": "tsk_custom_audit",
                        "botId": "designer",
                        "title": "Audit tokens",
                        "prompt": "Check spec/tokens.md",
                        "status": "waiting",
                        "alias": "auditor",
                        "events": [
                            {"eventType": "status", "payload": {"status": "running"}},
                            {
                                "eventType": "message",
                                "payload": {"role": "assistant", "text": "Tokens look good."},
                            },
                            {"eventType": "status", "payload": {"status": "waiting"}},
                        ],
                    }
                ],
                "ripples": [
                    {
                        "id": "rpl_custom_1",
                        "botId": "designer",
                        "title": "Token Review",
                        "goal": "Review token hierarchy",
                        "members": [
                            {
                                "id": "tsk_custom_member",
                                "alias": "reviewer",
                                "role": "reviewer",
                                "title": "Review spacing",
                                "status": "waiting",
                            }
                        ],
                        "posts": [
                            {
                                "authorKind": "coordinator",
                                "authorAlias": "coordinator",
                                "mentions": ["reviewer"],
                                "kind": "brief",
                                "body": "@reviewer Check spacing tokens.",
                            }
                        ],
                    }
                ],
                "stageLatest": {
                    "designer": {
                        "id": "stg_designer_1",
                        "kind": "file",
                        "title": "tokens.md",
                        "path": "spec/tokens.md",
                    }
                },
            }
            fixture_path.write_text(json.dumps(fixture_payload), encoding="utf-8")

            port = rs.pick_free_port()
            self._copy_template_db(root)
            rs.seed_sandbox(
                root,
                port=port,
                preset="stage",
                token="tok_fx",
                fixture=fixture_path,
                db_already_initialized=True,
            )

            cfg = json.loads((root / "config" / "bots.json").read_text(encoding="utf-8"))
            self.assertEqual([b["id"] for b in cfg["bots"]], ["assistant", "coder", "designer"])
            self.assertTrue((root / "workspaces" / "designer" / "spec" / "tokens.md").is_file())
            self.assertTrue((root / "workspaces" / "_shared" / "OVERLAY.md").is_file())
            self.assertTrue((root / "state" / "media" / "med_1733000009001_deadbeef.png").is_file())

            conn = sqlite3.connect(str(root / "state" / "hub.db"))
            try:
                self.assertIsNotNone(
                    conn.execute(
                        "SELECT id FROM messages WHERE msg_uid = 'msg_designer_01'"
                    ).fetchone()
                )
                self.assertEqual(
                    conn.execute(
                        "SELECT alias, status FROM bot_tasks WHERE id = 'tsk_custom_audit'"
                    ).fetchone(),
                    ("auditor", "waiting"),
                )
                self.assertEqual(
                    conn.execute(
                        "SELECT COUNT(*) FROM bot_task_events WHERE task_id = 'tsk_custom_audit'"
                    ).fetchone()[0],
                    3,
                )
                self.assertEqual(
                    conn.execute(
                        "SELECT ripple_id, alias FROM bot_tasks WHERE id = 'tsk_custom_member'"
                    ).fetchone(),
                    ("rpl_custom_1", "reviewer"),
                )
                self.assertEqual(
                    conn.execute(
                        "SELECT COUNT(*) FROM ripple_posts WHERE ripple_id = 'rpl_custom_1'"
                    ).fetchone()[0],
                    1,
                )
                self.assertIsNotNone(
                    conn.execute(
                        "SELECT stage_json FROM bot_stage_latest WHERE bot_id = 'designer'"
                    ).fetchone()
                )
            finally:
                conn.close()

            # Path traversal in fixture workspaceFiles must be rejected
            bad_fixture = {"workspaceFiles": [{"path": "../../escape.txt", "content": "nope"}]}
            with self.assertRaises(ValueError):
                rs.prepare_sandbox(
                    Path(td) / "bad_sandbox", port=port, preset="chat", fixture=bad_fixture
                )


class RouteAndUtilityTests(unittest.TestCase):
    def test_web_hash_routes_never_embed_token(self) -> None:
        u1 = rs.build_route_url(
            "web",
            "http://127.0.0.1:41234",
            "bot/assistant?panel=detail&token=LEAK",
            theme="dark",
            lang="zh-CN",
        )
        self.assertEqual(
            u1,
            "http://127.0.0.1:41234/#/bot/assistant?panel=detail&theme=dark&lang=zh-CN",
        )
        self.assertNotIn("LEAK", u1)
        self.assertNotIn("token=", u1)

        u2 = rs.build_route_url(
            "web",
            "http://127.0.0.1:41234/",
            "#/settings/context",
            theme="light",
            lang="en",
        )
        self.assertEqual(
            u2,
            "http://127.0.0.1:41234/#/settings/context?theme=light&lang=en",
        )
        self.assertEqual(
            rs.build_web_hash("create-bot", theme="dark", lang="zh-CN"),
            "#/create-bot?theme=dark&lang=zh-CN",
        )

    def test_route_url_preserves_stage_query_params_and_strips_token(self) -> None:
        task_route = "bot/assistant?panel=stage&kind=task&taskId=tsk_regress_parser&scroll=bottom&token=SECRET"
        web_task = rs.build_route_url(
            "web", "http://127.0.0.1:41234", task_route, theme="dark", lang="zh-CN"
        )
        self.assertEqual(
            web_task,
            "http://127.0.0.1:41234/#/bot/assistant?panel=stage&kind=task&taskId=tsk_regress_parser&scroll=bottom&theme=dark&lang=zh-CN",
        )
        self.assertNotIn("SECRET", web_task)
        self.assertNotIn("token=", web_task)

        for plat in ("macos", "ios", "ipad", "android"):
            native_task = rs.build_route_url(
                plat, "http://127.0.0.1:41234", task_route, theme="light", lang="en"
            )
            self.assertEqual(
                native_task,
                "pebble://bot/assistant?panel=stage&kind=task&taskId=tsk_regress_parser&scroll=bottom&theme=light&lang=en",
            )
            self.assertNotIn("SECRET", native_task)

        ripple_route = "bot/assistant?panel=stage&kind=ripple&rippleId=rpl_regress_1&scroll=top&Token=LEAK2"
        self.assertEqual(
            rs.build_web_hash(ripple_route, theme="dark", lang="zh-CN"),
            "#/bot/assistant?panel=stage&kind=ripple&rippleId=rpl_regress_1&scroll=top&theme=dark&lang=zh-CN",
        )
        self.assertEqual(
            rs.build_route_url(
                "macos", "http://127.0.0.1:41234", ripple_route, theme="dark", lang="zh-CN"
            ),
            "pebble://bot/assistant?panel=stage&kind=ripple&rippleId=rpl_regress_1&scroll=top&theme=dark&lang=zh-CN",
        )

        # File path with space uses RFC 3986 %20 (compatible with Swift URLComponents & Android Uri)
        file_route = "bot/assistant?panel=stage&kind=file&path=docs/My Notes.md"
        file_native = rs.build_route_url(
            "ios", "http://127.0.0.1:41234", file_route, theme="dark", lang="en"
        )
        self.assertIn("path=docs%2FMy%20Notes.md", file_native)
        self.assertNotIn("+", file_native)

    def test_native_deeplink_routes_and_connect(self) -> None:
        self.assertEqual(
            rs.build_route_url(
                "macos",
                "http://127.0.0.1:41234",
                "bot/assistant?panel=files",
                theme="dark",
                lang="zh-CN",
            ),
            "pebble://bot/assistant?panel=files&theme=dark&lang=zh-CN",
        )
        self.assertEqual(
            rs.build_route_url(
                "ios",
                "http://127.0.0.1:41234",
                "settings/models",
                theme="light",
                lang="en",
            ),
            "pebble://settings/models?theme=light&lang=en",
        )
        self.assertEqual(
            rs.build_route_url(
                "android",
                "http://127.0.0.1:41234",
                "desktop?target=local&bot=assistant",
                theme="dark",
                lang="zh-CN",
            ),
            "pebble://desktop?target=local&bot=assistant&theme=dark&lang=zh-CN",
        )
        self.assertEqual(
            rs.build_route_url(
                "ipad",
                "http://127.0.0.1:41234",
                "close-settings",
                theme="light",
                lang="zh-CN",
            ),
            "pebble://close-settings?theme=light&lang=zh-CN",
        )
        self.assertEqual(
            rs.build_connect_url("http://127.0.0.1:41234", "tok_abc"),
            "pebble://connect?link=http%3A%2F%2F127.0.0.1%3A41234&token=tok_abc",
        )
        self.assertEqual(
            rs.build_connect_url("http://127.0.0.1:41234", "tok_abc", ephemeral=True),
            "pebble://connect?link=http%3A%2F%2F127.0.0.1%3A41234&token=tok_abc&ephemeral=1",
        )

        # CLI connect-url --ephemeral contract
        proc = subprocess.run(
            [
                sys.executable,
                str(SCRIPTS_DIR / "regression_seed.py"),
                "connect-url",
                "--base-url",
                "http://127.0.0.1:41234",
                "--token",
                "tok_cli",
                "--ephemeral",
            ],
            capture_output=True,
            text=True,
            check=True,
        )
        self.assertEqual(
            proc.stdout.strip(),
            "pebble://connect?link=http%3A%2F%2F127.0.0.1%3A41234&token=tok_cli&ephemeral=1",
        )

    def test_detect_simulator_and_window_ids_and_png_validation(self) -> None:
        sim_payload = json.dumps(
            {
                "devices": {
                    "com.apple.CoreSimulator.SimRuntime.iOS-18-4": [
                        {"udid": "IPHONE-UDID-1", "name": "iPhone 16 Pro", "state": "Booted"},
                        {"udid": "IPAD-UDID-2", "name": "iPad Pro 13-inch (M4)", "state": "Booted"},
                    ]
                }
            }
        )
        self.assertEqual(rs.detect_booted_simulator("iphone", sim_payload), "IPHONE-UDID-1")
        self.assertEqual(rs.detect_booted_simulator("ipad", sim_payload), "IPAD-UDID-2")

        multi_payload = json.dumps(
            {
                "devices": {
                    "com.apple.CoreSimulator.SimRuntime.iOS-26-5": [
                        {"udid": "IPHONE-BASE", "name": "iPhone 17", "state": "Booted"},
                        {"udid": "IPHONE-PRO", "name": "iPhone 17 Pro", "state": "Booted"},
                        {"udid": "IPAD-AIR", "name": "iPad Air 13-inch (M4)", "state": "Booted"},
                        {"udid": "IPAD-PRO-11", "name": "iPad Pro 11-inch (M5)", "state": "Booted"},
                    ]
                }
            }
        )
        warn_ios = io.StringIO()
        self.assertEqual(
            rs.detect_booted_simulator("iphone", multi_payload, warn_stream=warn_ios),
            "IPHONE-PRO",
        )
        self.assertIn("detected 2 booted iphone simulators", warn_ios.getvalue())
        self.assertIn("IPHONE-PRO", warn_ios.getvalue())

        warn_ipad = io.StringIO()
        self.assertEqual(
            rs.detect_booted_simulator("ipad", multi_payload, warn_stream=warn_ipad),
            "IPAD-PRO-11",
        )
        self.assertIn("detected 2 booted ipad simulators", warn_ipad.getvalue())
        self.assertIn("IPAD-PRO-11", warn_ipad.getvalue())

        # Custom preferred name (including substring match) and env override.
        warn_custom = io.StringIO()
        self.assertEqual(
            rs.detect_booted_simulator(
                "ipad",
                multi_payload,
                preferred_name="iPad Air 13-inch",
                warn_stream=warn_custom,
            ),
            "IPAD-AIR",
        )
        old_env = os.environ.get("PEBBLE_IPAD_SIM_NAME")
        try:
            os.environ["PEBBLE_IPAD_SIM_NAME"] = "iPad Air 13-inch (M4)"
            self.assertEqual(
                rs.detect_booted_simulator("ipad", multi_payload, warn_stream=io.StringIO()),
                "IPAD-AIR",
            )
        finally:
            if old_env is None:
                os.environ.pop("PEBBLE_IPAD_SIM_NAME", None)
            else:
                os.environ["PEBBLE_IPAD_SIM_NAME"] = old_env

        # Single booted simulator emits no warning even when it is a fallback model.
        warn_single = io.StringIO()
        self.assertEqual(
            rs.detect_booted_simulator("ipad", sim_payload, warn_stream=warn_single),
            "IPAD-UDID-2",
        )
        self.assertEqual(warn_single.getvalue(), "")

        win_env = json.dumps(
            {
                "ok": True,
                "data": {
                    "windows": [
                        {"windowId": "w-202"},
                        {"id": "w-101", "app": "Pebble"},
                        {"window_id": "w-202"},
                    ]
                },
            }
        )
        self.assertEqual(rs.parse_agent_desktop_window_ids(win_env), ["w-101", "w-202"])

        with tempfile.TemporaryDirectory() as td:
            good = _write_fake_png(Path(td) / "good.png", size=2048)
            ok, sz, err = rs.validate_png(good)
            self.assertTrue(ok)
            self.assertEqual(sz, 2048)
            self.assertEqual(err, "")

            tiny = _write_fake_png(Path(td) / "tiny.png", size=128)
            ok_tiny, _, err_tiny = rs.validate_png(tiny)
            self.assertFalse(ok_tiny)
            self.assertIn("too small", err_tiny)

            bad_hdr = Path(td) / "bad.png"
            bad_hdr.write_bytes(b"NOT_A_PNG" * 300)
            ok_bad, _, err_bad = rs.validate_png(bad_hdr)
            self.assertFalse(ok_bad)
            self.assertIn("magic", err_bad)


class GalleryGeneratorTests(unittest.TestCase):
    def test_gallery_format_side_by_side_and_no_carousel(self) -> None:
        with tempfile.TemporaryDirectory() as td:
            out = Path(td)
            mac_dark = _write_fake_png(out / "macos_bot_assistant_dark.png")
            ipad_dark = _write_fake_png(out / "ipad_bot_assistant_dark.png")
            web_dark = _write_fake_png(out / "web_wide_bot_assistant_dark.png")

            meta = {
                "url": "http://127.0.0.1:45123",
                "routes": ["bot/assistant", "settings/general"],
                "themes": ["dark", "light"],
                "lang": "zh-CN",
                "generatedAt": "2026-11-30T22:00:00Z",
                "gitCommit": "4d654508",
                "cleanupStatus": "已终止隔离测试服务（端口 45123 已释放）",
                "targets": [
                    {
                        "target": "web",
                        "status": "ok",
                        "reason": "",
                        "captures": [
                            {
                                "route": "bot/assistant",
                                "theme": "dark",
                                "lang": "zh-CN",
                                "viewport": "wide (1440x900)",
                                "path": str(web_dark),
                                "bytes": 2048,
                                "valid": True,
                                "error": "",
                            }
                        ],
                    },
                    {
                        "target": "macos",
                        "status": "ok",
                        "reason": "",
                        "captures": [
                            {
                                "route": "bot/assistant",
                                "theme": "dark",
                                "lang": "zh-CN",
                                "viewport": "macOS window",
                                "path": str(mac_dark),
                                "bytes": 2048,
                                "valid": True,
                                "error": "",
                            }
                        ],
                    },
                    {
                        "target": "ipad",
                        "status": "ok",
                        "reason": "",
                        "captures": [
                            {
                                "route": "bot/assistant",
                                "theme": "dark",
                                "lang": "zh-CN",
                                "viewport": "ipad simulator",
                                "path": str(ipad_dark),
                                "bytes": 2048,
                                "valid": True,
                                "error": "",
                            }
                        ],
                    },
                    {
                        "target": "android",
                        "status": "skipped",
                        "reason": "no online Android device",
                        "captures": [],
                    },
                    {
                        "target": "ios",
                        "status": "partial",
                        "reason": "capture failed",
                        "captures": [
                            {
                                "route": "bot/assistant",
                                "theme": "dark",
                                "lang": "zh-CN",
                                "viewport": "iphone simulator",
                                "path": str(out / "missing.png"),
                                "bytes": 0,
                                "valid": False,
                                "error": "file missing",
                            }
                        ],
                    },
                ],
            }

            md = rs.generate_gallery_markdown(meta)
            # Strictly NO carousel blocks (docs/rules/visual-regression.md §4)
            self.assertNotIn("```carousel", md)
            self.assertNotIn("<!-- slide -->", md)

            # Top metadata header checks
            self.assertIn("端口 `45123`", md)
            self.assertIn("12 / 13 / 14 / 15 / 17 / 20", md)
            self.assertIn("12 / 13 / 15 / 16 / 17 / 20", md)
            self.assertIn("已终止隔离测试服务", md)

            # Side-by-side macOS vs iPadOS adjacent ordering
            self.assertIn("## 跨端并排对比（macOS vs iPadOS）", md)
            mac_img = f"![macOS — bot/assistant（深色）]({mac_dark})"
            ipad_img = f"![iPadOS — bot/assistant（深色）]({ipad_dark})"
            self.assertIn(f"{mac_img}\n{ipad_img}", md)

            # Plain Markdown image embedding for Web
            self.assertIn(f"![Web — bot/assistant（深色 · wide (1440x900)）]({web_dark})", md)

            # Explicit skipped section with Android & iOS reasons
            self.assertIn("## 未覆盖 / 跳过项", md)
            self.assertIn("no online Android device", md)
            self.assertIn("iOS", md)


class SandboxEndToEndTests(unittest.TestCase):
    _temp_bin_dir: tempfile.TemporaryDirectory[str] | None = None
    _pebble_bin: str = ""

    @classmethod
    def setUpClass(cls) -> None:
        cls._pebble_bin, cls._temp_bin_dir = _resolve_or_build_pebble_bin()

    @classmethod
    def tearDownClass(cls) -> None:
        if cls._temp_bin_dir is not None:
            cls._temp_bin_dir.cleanup()

    def _http_json(
        self,
        url: str,
        *,
        token: str = "",
        method: str = "GET",
        body: dict | None = None,
    ) -> tuple[int, dict, dict[str, str]]:
        headers: dict[str, str] = {}
        data = None
        if token:
            headers["Authorization"] = f"Bearer {token}"
        if body is not None:
            data = json.dumps(body).encode("utf-8")
            headers["Content-Type"] = "application/json"
        req = urllib.request.Request(url, data=data, headers=headers, method=method)
        try:
            with urllib.request.urlopen(req, timeout=10) as resp:
                raw = resp.read().decode("utf-8")
                return resp.status, json.loads(raw), dict(resp.headers.items())
        except urllib.error.HTTPError as e:
            raw = e.read().decode("utf-8")
            return e.code, json.loads(raw) if raw else {}, dict(e.headers.items())

    def _http_bytes(
        self, url: str, *, token: str = ""
    ) -> tuple[int, bytes, dict[str, str]]:
        headers: dict[str, str] = {}
        if token:
            headers["Authorization"] = f"Bearer {token}"
        req = urllib.request.Request(url, headers=headers, method="GET")
        with urllib.request.urlopen(req, timeout=10) as resp:
            return resp.status, resp.read(), dict(resp.headers.items())

    def test_sandbox_refuses_port_3789(self) -> None:
        proc = subprocess.run(
            [
                str(SCRIPTS_DIR / "regression-sandbox.sh"),
                "start",
                "--port=3789",
                f"--bin={self._pebble_bin}",
            ],
            cwd=REPO_ROOT,
            capture_output=True,
            text=True,
            check=False,
        )
        self.assertNotEqual(proc.returncode, 0)
        self.assertIn("3789", proc.stderr)

    def test_sandbox_start_query_and_stop_lifecycle(self) -> None:
        sandbox_sh = str(SCRIPTS_DIR / "regression-sandbox.sh")
        start_proc = subprocess.run(
            [
                sandbox_sh,
                "start",
                "--preset=full",
                f"--bin={self._pebble_bin}",
                "--json",
            ],
            cwd=REPO_ROOT,
            capture_output=True,
            text=True,
            check=True,
        )
        meta = json.loads(start_proc.stdout)
        url = meta["url"]
        port = int(meta["port"])
        token = meta["token"]
        sdir = Path(meta["dir"])
        pid = int(meta["pid"])

        try:
            self.assertNotEqual(port, 3789)
            self.assertTrue(url.startswith("http://127.0.0.1:"))
            self.assertTrue(token.startswith("regress_"))
            self.assertTrue((sdir / "sandbox.pid").is_file())
            self.assertTrue((sdir / "sandbox.json").is_file())
            self.assertEqual(meta["dbPath"], str(sdir / "state" / "hub.db"))
            self.assertEqual((sdir / "sandbox.json").stat().st_mode & 0o777, 0o600)

            # /healthz works without auth
            st_h, body_h, _ = self._http_json(f"{url}/healthz")
            self.assertEqual(st_h, 200)
            self.assertTrue(body_h.get("ok"))

            # /api/bots requires auth token
            st_unauth, _, _ = self._http_json(f"{url}/api/bots")
            self.assertEqual(st_unauth, 401)

            # POST /api/login sets HttpOnly cookie
            st_login, body_login, login_hdrs = self._http_json(
                f"{url}/api/login", method="POST", body={"token": token}
            )
            self.assertEqual(st_login, 200)
            self.assertTrue(body_login.get("ok"))
            set_cookie = login_hdrs.get("Set-Cookie") or login_hdrs.get("set-cookie") or ""
            self.assertIn("bot_hub_token=", set_cookie)

            # Authenticated /api/bots returns both seeded bots
            st_bots, body_bots, _ = self._http_json(f"{url}/api/bots", token=token)
            self.assertEqual(st_bots, 200)
            bot_ids = [b["id"] for b in body_bots.get("bots", [])]
            self.assertEqual(bot_ids, ["assistant", "coder"])

            # /api/bots/assistant/messages returns seeded rich turns + inline images
            st_msgs, body_msgs, _ = self._http_json(
                f"{url}/api/bots/assistant/messages", token=token
            )
            self.assertEqual(st_msgs, 200)
            msgs = body_msgs.get("messages", [])
            self.assertGreaterEqual(len(msgs), 9)
            roles = {m.get("role") for m in msgs}
            self.assertTrue(
                {"user", "assistant", "agent_reply", "context_rotation", "system", "stage"}.issubset(
                    roles
                )
            )
            img_msgs = [m for m in msgs if "[Image #1]" in (m.get("text") or "")]
            self.assertEqual(len(img_msgs), 1)
            self.assertIn("[Image #2]", img_msgs[0]["text"])
            media_items = img_msgs[0].get("media") or []
            self.assertEqual(len(media_items), 2)
            for item in media_items:
                st_img, raw_img, hdr_img = self._http_bytes(
                    f"{url}{item['url']}", token=token
                )
                self.assertEqual(st_img, 200)
                ctype = hdr_img.get("Content-Type") or hdr_img.get("content-type") or ""
                self.assertIn("image/png", ctype)
                self.assertTrue(raw_img.startswith(rs.PNG_MAGIC))

            # /api/bots/assistant/tasks returns tsk_regress_parser (waiting) + events
            st_tasks, body_tasks, _ = self._http_json(
                f"{url}/api/bots/assistant/tasks", token=token
            )
            self.assertEqual(st_tasks, 200)
            tasks_by_id = {t["id"]: t for t in body_tasks.get("tasks", [])}
            self.assertIn("tsk_regress_parser", tasks_by_id)
            parser_task = tasks_by_id["tsk_regress_parser"]
            self.assertEqual(parser_task["status"], "waiting")
            self.assertEqual(parser_task["alias"], "parser")
            self.assertEqual(parser_task["rippleId"], "rpl_regress_1")

            st_evs, body_evs, _ = self._http_json(
                f"{url}/api/tasks/tsk_regress_parser/events", token=token
            )
            self.assertEqual(st_evs, 200)
            self.assertGreaterEqual(len(body_evs.get("events", [])), 6)

            # /api/bots/assistant/ripples & /api/ripples/rpl_regress_1 & posts
            st_rpls, body_rpls, _ = self._http_json(
                f"{url}/api/bots/assistant/ripples", token=token
            )
            self.assertEqual(st_rpls, 200)
            ripples = body_rpls.get("ripples", [])
            self.assertTrue(any(r.get("id") == "rpl_regress_1" for r in ripples))

            st_rpl, body_rpl, _ = self._http_json(
                f"{url}/api/ripples/rpl_regress_1", token=token
            )
            self.assertEqual(st_rpl, 200)
            self.assertEqual(body_rpl.get("status"), "active")
            member_ids = [m.get("id") for m in body_rpl.get("members", [])]
            self.assertIn("tsk_regress_parser", member_ids)

            st_posts, body_posts, _ = self._http_json(
                f"{url}/api/ripples/rpl_regress_1/posts", token=token
            )
            self.assertEqual(st_posts, 200)
            self.assertGreaterEqual(len(body_posts.get("posts", [])), 3)

            # /api/settings returns onboardingCompleted & showContextStats
            st_set, body_set, _ = self._http_json(f"{url}/api/settings", token=token)
            self.assertEqual(st_set, 200)
            self.assertTrue(body_set["onboarding"]["completed"])
            self.assertTrue(body_set["showContextStats"])

            # /api/context-stats & /api/memory/status & /api/bots/assistant/files
            st_ctx, body_ctx, _ = self._http_json(f"{url}/api/context-stats", token=token)
            self.assertEqual(st_ctx, 200)
            self.assertGreaterEqual(body_ctx.get("rotationCount", 0), 2)
            self.assertGreaterEqual(body_ctx.get("cacheEvalCount", 0), 6)

            st_mem, body_mem, _ = self._http_json(f"{url}/api/memory/status", token=token)
            self.assertEqual(st_mem, 200)
            self.assertGreaterEqual(body_mem.get("docCount", 0), 5)

            st_files, body_files, _ = self._http_json(
                f"{url}/api/bots/assistant/files", token=token
            )
            self.assertEqual(st_files, 200)
            names = {e.get("name") for e in body_files.get("entries", [])}
            self.assertTrue({"README.md", "sample.go", "notes.txt"}.issubset(names))
        finally:
            stop_proc = subprocess.run(
                [sandbox_sh, "stop", str(sdir)],
                cwd=REPO_ROOT,
                capture_output=True,
                text=True,
                check=False,
            )
            self.assertEqual(stop_proc.returncode, 0, msg=stop_proc.stderr)

        # Assert PID exited, port released, and sandbox directory deleted
        with self.assertRaises(ProcessLookupError):
            os.kill(pid, 0)
        self.assertTrue(rs.wait_port_free(port, timeout=2.0))
        self.assertFalse(sdir.exists())

    def test_sandbox_fixture_and_seed_script_e2e(self) -> None:
        sandbox_sh = str(SCRIPTS_DIR / "regression-sandbox.sh")
        with tempfile.TemporaryDirectory() as td:
            fixture_path = Path(td) / "extra_fixture.json"
            fixture_path.write_text(
                json.dumps(
                    {
                        "bots": [
                            {
                                "id": "qa",
                                "name": "QA Bot",
                                "description": "Fixture overlay QA bot",
                            }
                        ],
                        "workspaceFiles": [
                            {
                                "botId": "qa",
                                "path": "checklist.md",
                                "content": "# QA Checklist\n",
                            }
                        ],
                        "tasks": [
                            {
                                "id": "tsk_qa_smoke",
                                "botId": "qa",
                                "title": "QA Smoke Check",
                                "prompt": "Verify fixture overlay",
                                "status": "waiting",
                                "alias": "qa-smoke",
                            }
                        ],
                    }
                ),
                encoding="utf-8",
            )

            seed_script = Path(td) / "hook_seed.py"
            seed_script.write_text(
                "\n".join(
                    [
                        "import json, os, sqlite3, urllib.request",
                        "url = os.environ['PEBBLE_SANDBOX_URL']",
                        "tok = os.environ['PEBBLE_SANDBOX_TOKEN']",
                        "sdir = os.environ['PEBBLE_SANDBOX_DIR']",
                        "db = os.environ['PEBBLE_SANDBOX_DB']",
                        "assert url.startswith('http://127.0.0.1:')",
                        "assert tok and os.path.isdir(sdir) and os.path.isfile(db)",
                        "print('noisy stdout from seed script must not break --json')",
                        "conn = sqlite3.connect(db)",
                        "conn.execute(",
                        "  \"INSERT INTO ripple_posts(ripple_id, bot_id, author_kind, author_id, author_alias, mentions_json, kind, body, attachments_json, hop, created_at) \"",
                        "  \"VALUES ('rpl_regress_1', 'assistant', 'user', 'user', 'user', '[]', 'decision', 'Seed script verified live DB', '{}', 0, '2026-12-01T12:00:00Z')\"",
                        ")",
                        "conn.commit()",
                        "conn.close()",
                    ]
                )
                + "\n",
                encoding="utf-8",
            )

            start_proc = subprocess.run(
                [
                    sandbox_sh,
                    "start",
                    "--preset=stage",
                    f"--bin={self._pebble_bin}",
                    f"--fixture={fixture_path}",
                    f"--seed-script={seed_script}",
                    "--json",
                ],
                cwd=REPO_ROOT,
                capture_output=True,
                text=True,
                check=True,
            )
            meta = json.loads(start_proc.stdout)
            url = meta["url"]
            token = meta["token"]
            sdir = Path(meta["dir"])
            try:
                st_bots, body_bots, _ = self._http_json(f"{url}/api/bots", token=token)
                self.assertEqual(st_bots, 200)
                self.assertEqual(
                    [b["id"] for b in body_bots.get("bots", [])],
                    ["assistant", "coder", "qa"],
                )

                st_qa_tasks, body_qa_tasks, _ = self._http_json(
                    f"{url}/api/bots/qa/tasks", token=token
                )
                self.assertEqual(st_qa_tasks, 200)
                self.assertEqual(
                    [t["id"] for t in body_qa_tasks.get("tasks", [])],
                    ["tsk_qa_smoke"],
                )

                st_posts, body_posts, _ = self._http_json(
                    f"{url}/api/ripples/rpl_regress_1/posts", token=token
                )
                self.assertEqual(st_posts, 200)
                self.assertTrue(
                    any(
                        "Seed script verified live DB" in (p.get("body") or "")
                        for p in body_posts.get("posts", [])
                    )
                )
            finally:
                subprocess.run([sandbox_sh, "stop", str(sdir)], cwd=REPO_ROOT, check=True)

    def test_ui_regress_orchestrator_skips_missing_target_and_refuses_3789(self) -> None:
        ui_sh = str(SCRIPTS_DIR / "ui-regress.sh")
        with tempfile.TemporaryDirectory() as td:
            out_dir = Path(td) / "shots"
            # Must refuse port 3789
            bad = subprocess.run(
                [ui_sh, "--url", "http://127.0.0.1:3789", "--out", str(out_dir), "--targets", "macos"],
                cwd=REPO_ROOT,
                capture_output=True,
                text=True,
                check=False,
            )
            self.assertNotEqual(bad.returncode, 0)
            self.assertIn("3789", bad.stderr)

            # Missing macOS bundle + Wails bundle -> completes gracefully with skipped gallery report
            gallery = Path(td) / "gallery.md"
            ok = subprocess.run(
                [
                    ui_sh,
                    "--url",
                    "http://127.0.0.1:45999",
                    "--out",
                    str(out_dir),
                    "--targets",
                    "macos, wails",
                    "--routes",
                    "bot/assistant, settings/general",
                    "--themes",
                    "dark, light",
                    "--macos-app",
                    str(Path(td) / "nonexistent.app"),
                    "--wails-app",
                    str(Path(td) / "nonexistent-wails.app"),
                    "--gallery",
                    str(gallery),
                ],
                cwd=REPO_ROOT,
                capture_output=True,
                text=True,
                check=False,
            )
            self.assertEqual(ok.returncode, 0, msg=ok.stderr)
            self.assertTrue(gallery.is_file())
            md = gallery.read_text(encoding="utf-8")
            self.assertNotIn("```carousel", md)
            self.assertIn("端口 `45999`", md)
            self.assertIn("## 未覆盖 / 跳过项", md)
            self.assertIn("macOS", md)
            self.assertIn("Wails Desktop", md)

            # End-to-end --auto-sandbox lifecycle: starts sandbox, generates gallery, and cleans up
            auto_gallery = Path(td) / "auto_gallery.md"
            auto_out = Path(td) / "auto_shots"
            auto_proc = subprocess.run(
                [
                    ui_sh,
                    "--auto-sandbox",
                    f"--bin={self._pebble_bin}",
                    "--preset=chat",
                    "--out",
                    str(auto_out),
                    "--targets",
                    "macos",
                    "--macos-app",
                    str(Path(td) / "nonexistent.app"),
                    "--gallery",
                    str(auto_gallery),
                ],
                cwd=REPO_ROOT,
                capture_output=True,
                text=True,
                check=False,
            )
            self.assertEqual(auto_proc.returncode, 0, msg=auto_proc.stderr)
            self.assertTrue(auto_gallery.is_file())
            auto_md = auto_gallery.read_text(encoding="utf-8")
            self.assertIn("已自动终止隔离测试服务", auto_md)
            self.assertNotIn("端口 `3789`", auto_md)
            self.assertNotIn("```carousel", auto_md)

    def test_sandbox_shell_export_mode(self) -> None:
        sandbox_sh = str(SCRIPTS_DIR / "regression-sandbox.sh")
        proc = subprocess.run(
            [
                sandbox_sh,
                "start",
                "--preset=chat",
                "--no-token",
                f"--bin={self._pebble_bin}",
            ],
            cwd=REPO_ROOT,
            capture_output=True,
            text=True,
            check=True,
        )
        exports: dict[str, str] = {}
        for line in proc.stdout.splitlines():
            if line.startswith("export ") and "=" in line:
                k, v = line[len("export ") :].split("=", 1)
                exports[k] = v.strip("'\"")
        self.assertIn("PEBBLE_SANDBOX_URL", exports)
        self.assertIn("PEBBLE_SANDBOX_DIR", exports)
        self.assertIn("PEBBLE_SANDBOX_DB", exports)
        self.assertIn("PEBBLE_SANDBOX_PID", exports)
        self.assertEqual(exports.get("PEBBLE_SANDBOX_TOKEN", ""), "")

        sdir = Path(exports["PEBBLE_SANDBOX_DIR"])
        pid = int(exports["PEBBLE_SANDBOX_PID"])
        try:
            st, body, _ = self._http_json(f"{exports['PEBBLE_SANDBOX_URL']}/api/bots")
            self.assertEqual(st, 200)
            self.assertEqual([b["id"] for b in body.get("bots", [])], ["assistant", "coder"])
        finally:
            subprocess.run([sandbox_sh, "stop", str(sdir)], cwd=REPO_ROOT, check=True)
        with self.assertRaises(ProcessLookupError):
            os.kill(pid, 0)
        self.assertFalse(sdir.exists())


class ScriptHardeningTests(unittest.TestCase):
    def test_sandbox_stop_refuses_to_kill_unrelated_pid(self) -> None:
        sandbox_sh = str(SCRIPTS_DIR / "regression-sandbox.sh")
        unrelated = subprocess.Popen(
            [sys.executable, "-c", "import time; time.sleep(30)"],
            stdout=subprocess.DEVNULL,
            stderr=subprocess.DEVNULL,
        )
        try:
            with tempfile.TemporaryDirectory(prefix="pebble-unrelated-pid-") as td:
                sdir = Path(td) / "sb"
                sdir.mkdir(mode=0o700)
                (sdir / "sandbox.pid").write_text(f"{unrelated.pid}\n", encoding="utf-8")
                (sdir / "sandbox.json").write_text(
                    json.dumps({"pid": unrelated.pid, "dir": str(sdir), "port": 0}) + "\n",
                    encoding="utf-8",
                )
                os.chmod(sdir / "sandbox.json", 0o600)

                proc = subprocess.run(
                    [sandbox_sh, "stop", str(sdir)],
                    cwd=REPO_ROOT,
                    capture_output=True,
                    text=True,
                    check=False,
                )
                self.assertEqual(proc.returncode, 0, msg=proc.stderr)
                self.assertIn("refusing to kill pid", proc.stderr)
                self.assertFalse(sdir.exists())
                # Unrelated process must still be alive.
                self.assertIsNone(unrelated.poll())
                os.kill(unrelated.pid, 0)
        finally:
            unrelated.terminate()
            try:
                unrelated.wait(timeout=5)
            except subprocess.TimeoutExpired:
                unrelated.kill()
                unrelated.wait(timeout=5)

    def test_ui_regress_android_shell_quoting_prevents_injection(self) -> None:
        ui_sh = str(SCRIPTS_DIR / "ui-regress.sh")
        with tempfile.TemporaryDirectory(prefix="pebble-adb-quote-") as td:
            root = Path(td)
            fake_bin = root / "bin"
            fake_bin.mkdir()
            marker = root / "pwned"
            log_file = root / "adb_cmds.log"
            fake_adb = fake_bin / "adb"
            fake_adb.write_text(
                f"""#!/usr/bin/env bash
set -euo pipefail
if [ "$1" = "devices" ]; then
  printf 'List of devices attached\\nemulator-5554\\tdevice\\n'
  exit 0
fi
if [ "$1" = "-s" ]; then
  shift 2
fi
case "$1" in
  shell)
    shift
    if [ "$*" = "pm list packages ai.pebble.android" ]; then
      echo "package:ai.pebble.android"
      exit 0
    fi
    printf '%s\\n' "$*" >> {json.dumps(str(log_file))}
    # Execute under POSIX sh with a dummy `am` function so any shell injection would run.
    sh -c 'am() {{ :; }}; '"$*"
    ;;
  reverse)
    exit 0
    ;;
  exec-out)
    python3 -c 'import sys; sys.stdout.buffer.write(b"\\x89PNG\\r\\n\\x1a\\n" + b"\\x00" * 2040)'
    ;;
esac
""",
                encoding="utf-8",
            )
            os.chmod(fake_adb, 0o755)

            out_dir = root / "shots"
            hostile_token = f"tok'$(touch {marker})';touch {marker};'end"
            env = dict(os.environ)
            env["PATH"] = f"{fake_bin}:{env.get('PATH', '')}"

            proc = subprocess.run(
                [
                    ui_sh,
                    "--url",
                    "http://127.0.0.1:45997",
                    "--token",
                    hostile_token,
                    "--out",
                    str(out_dir),
                    "--targets",
                    "android",
                    "--routes",
                    "bot/assistant",
                    "--themes",
                    "dark",
                    "--settle-ms",
                    "50",
                ],
                cwd=REPO_ROOT,
                env=env,
                capture_output=True,
                text=True,
                check=False,
            )
            self.assertEqual(proc.returncode, 0, msg=proc.stderr)
            self.assertFalse(marker.exists(), "shell injection executed via adb shell")
            cmds = log_file.read_text(encoding="utf-8").splitlines()
            self.assertGreaterEqual(len(cmds), 2)
            self.assertTrue(any("pebble://connect" in c for c in cmds))
            self.assertTrue(any("pebble://bot/assistant" in c for c in cmds))

    def test_build_tunnel_scripts_portable_hash_go_version_and_non_nesting_cache(self) -> None:
        android_script = (SCRIPTS_DIR / "build-tunnel-android.sh").read_text(encoding="utf-8")
        ios_script = (SCRIPTS_DIR / "build-tunnel-ios.sh").read_text(encoding="utf-8")

        for name, text in (("build-tunnel-android.sh", android_script), ("build-tunnel-ios.sh", ios_script)):
            self.assertIn("sha256sum", text, f"{name} missing sha256sum fallback")
            self.assertIn("go version", text, f"{name} missing go version in cache hash")
            self.assertIn("-print0", text, f"{name} must use find -print0")
            self.assertIn("sort -z", text, f"{name} must use sort -z")
            self.assertIn("xargs -0", text, f"{name} must use xargs -0")

        # Exercise space-in-ROOT, sha256sum-only Linux PATH, go-version sensitivity, and
        # concurrent cache publish non-nesting directly using extracted script functions.
        with tempfile.TemporaryDirectory(prefix="pebble tunnel spaces ") as td:
            root = Path(td) / "repo with spaces"
            (root / "cmd" / "libbothub").mkdir(parents=True)
            (root / "internal" / "tunnel").mkdir(parents=True)
            (root / "scripts").mkdir(parents=True)
            (root / "cmd" / "libbothub" / "main.go").write_text("package main\n", encoding="utf-8")
            (root / "internal" / "tunnel" / "t.go").write_text("package tunnel\n", encoding="utf-8")
            (root / "go.mod").write_text("module test\n", encoding="utf-8")
            (root / "go.sum").write_text("", encoding="utf-8")
            (root / "scripts" / "build-tunnel-android.sh").write_text(android_script, encoding="utf-8")
            (root / "scripts" / "go-build-tags.txt").write_text("ts_omit_aws\n", encoding="utf-8")

            # Fake bin exposing sha256sum (wrapping python hashlib) and go, deliberately WITHOUT shasum.
            fake_bin = Path(td) / "linuxbin"
            fake_bin.mkdir()
            for tool in ("find", "sort", "xargs", "awk", "mktemp", "mkdir", "rmdir", "mv", "rm", "bash"):
                src = shutil.which(tool)
                if src:
                    os.symlink(src, fake_bin / tool)
            sha256sum = fake_bin / "sha256sum"
            sha256sum.write_text(
                f"""#!{sys.executable}
import hashlib, sys
paths = sys.argv[1:]
if not paths:
    print(hashlib.sha256(sys.stdin.buffer.read()).hexdigest() + "  -")
else:
    for p in paths:
        with open(p, "rb") as f:
            print(hashlib.sha256(f.read()).hexdigest() + "  " + p)
""",
                encoding="utf-8",
            )
            os.chmod(sha256sum, 0o755)
            fake_go = fake_bin / "go"
            fake_go.write_text(
                '#!/usr/bin/env bash\necho "go version ${FAKE_GO_VER:-go1.25.0} linux/amd64"\n',
                encoding="utf-8",
            )
            os.chmod(fake_go, 0o755)

            harness = """
set -euo pipefail
ROOT="$1"
TAGS_FILE="$ROOT/scripts/go-build-tags.txt"
PREBUILT="/fake/ndk"
GO_TAGS="ts_omit_aws"
ABIS_NORM="arm64-v8a"
CACHE_ROOT="$2"
CACHE_DIR="$CACHE_ROOT/hash1"
TMP_CACHE=""
LOCK_DIR=""
# Extract SHA256_CMD + GO_VERSION + compute_hash + cleanup + publish_cache from script.
eval "$(awk '/^if command -v shasum/,/^}/' "$ROOT/scripts/build-tunnel-android.sh")"
eval "$(awk '/^cleanup\\(\\)/,/^trap cleanup EXIT/' "$ROOT/scripts/build-tunnel-android.sh")"
eval "$(awk '/^publish_cache\\(\\)/,/^}/' "$ROOT/scripts/build-tunnel-android.sh")"
if [ "$3" = "hash" ]; then
  compute_hash
else
  mkdir -p "$CACHE_ROOT"
  TMP_CACHE="$(mktemp -d "$CACHE_ROOT/.tmp.XXXXXX")"
  mkdir -p "$TMP_CACHE/arm64-v8a"
  echo "payload-$4" > "$TMP_CACHE/arm64-v8a/libbothub.so"
  publish_cache "$TMP_CACHE" "$CACHE_DIR" 0
fi
"""
            env1 = {"PATH": str(fake_bin), "FAKE_GO_VER": "go1.25.0"}
            env2 = {"PATH": str(fake_bin), "FAKE_GO_VER": "go1.26.0"}
            cache_root = Path(td) / "cache"
            h1 = subprocess.run(
                ["bash", "-c", harness, "--", str(root), str(cache_root), "hash"],
                env=env1,
                capture_output=True,
                text=True,
                check=True,
            ).stdout.strip()
            h2 = subprocess.run(
                ["bash", "-c", harness, "--", str(root), str(cache_root), "hash"],
                env=env2,
                capture_output=True,
                text=True,
                check=True,
            ).stdout.strip()
            self.assertEqual(len(h1), 64)
            self.assertNotEqual(h1, h2, "changing go version must change cache hash")

            # Simulate concurrent cache-miss publishes and verify zero nested .tmp.* inside CACHE_DIR.
            procs = [
                subprocess.Popen(
                    ["bash", "-c", harness, "--", str(root), str(cache_root), "publish", str(i)],
                    env=env1,
                    stdout=subprocess.PIPE,
                    stderr=subprocess.PIPE,
                    text=True,
                )
                for i in range(6)
            ]
            for p in procs:
                _, err = p.communicate(timeout=15)
                self.assertEqual(p.returncode, 0, msg=err)

            cache_dir = cache_root / "hash1"
            self.assertTrue((cache_dir / "arm64-v8a" / "libbothub.so").is_file())
            entries = [p.name for p in cache_dir.iterdir()]
            self.assertEqual(entries, ["arm64-v8a"], f"unexpected nested entries in cache dir: {entries}")
            leftover = [p.name for p in cache_root.iterdir() if p.name != "hash1"]
            self.assertEqual(leftover, [], f"leftover temp/lock entries in cache root: {leftover}")


if __name__ == "__main__":
    unittest.main()
