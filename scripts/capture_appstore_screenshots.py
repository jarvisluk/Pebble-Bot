#!/usr/bin/env python3
"""
Deterministic bilingual raw screenshot capture for Pebble Bot Hub App Store & Showcase.
Uses an isolated loopback Pebble sandbox (zero real user data, zero LAN hostname leaks)
and cooperates with /tmp/pebble-sim-{ios,ipad}.lock.
"""
import fcntl
import json
import os
import plistlib
import shutil
import signal
import socket
import sqlite3
import subprocess
import sys
import tempfile
import time
import urllib.request
from datetime import datetime, timedelta, timezone
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
sys.path.insert(0, str(ROOT / "scripts"))
import regression_seed  # noqa: E402
IPHONE_UDID = os.environ.get("PEBBLE_SHOWCASE_IPHONE_UDID", "FD006E19-2762-4F7E-8A09-B1345C631024")
IPAD_UDID = os.environ.get("PEBBLE_SHOWCASE_IPAD_UDID", "11B932B3-26F3-4FD2-A89E-5266415D8ABF")


def iso_utc(dt: datetime) -> str:
    return dt.astimezone(timezone.utc).strftime("%Y-%m-%dT%H:%M:%SZ")


def pick_free_port() -> int:
    while True:
        with socket.socket(socket.AF_INET, socket.SOCK_STREAM) as s:
            s.bind(("127.0.0.1", 0))
            port = s.getsockname()[1]
            if port != 3789:
                return port


def find_sim_app() -> Path:
    c = ROOT / "build/apple-ios-sim/Build/Products/Debug-iphonesimulator/Pebble.app"
    if (c / "Pebble").is_file():
        return c
    raise RuntimeError(f"Pebble.app simulator bundle not found at {c}; run make ios-sim in this worktree first")


def find_mac_app() -> Path:
    c = ROOT / "bin/Pebble.app"
    if (c / "Contents/MacOS/Pebble").is_file():
        return c
    raise RuntimeError(f"macOS Pebble.app bundle not found at {c}; run make app-ui in this worktree first")


def find_pebble_bin() -> Path:
    c = ROOT / "bin/pebble"
    if c.is_file() and os.access(c, os.X_OK):
        return c
    raise RuntimeError(f"bin/pebble not found at {c}; run make build in this worktree first")


def png_dimensions(path: Path) -> tuple[int, int]:
    out = subprocess.check_output(["sips", "-g", "pixelWidth", "-g", "pixelHeight", str(path)], text=True)
    w = h = 0
    for line in out.splitlines():
        if "pixelWidth:" in line:
            w = int(line.split(":")[1].strip())
        elif "pixelHeight:" in line:
            h = int(line.split(":")[1].strip())
    return w, h


def api_post(base_url: str, token: str, path: str, payload: dict):
    data = json.dumps(payload).encode("utf-8")
    req = urllib.request.Request(
        f"{base_url}{path}",
        data=data,
        method="POST",
        headers={"Authorization": f"Bearer {token}", "Content-Type": "application/json"},
    )
    with urllib.request.urlopen(req, timeout=10) as resp:
        return json.loads(resp.read().decode("utf-8"))


def build_showcase_data(is_zh: bool) -> dict:
    if is_zh:
        bots = [
            {
                "id": "architect",
                "name": "系统架构师",
                "description": "统筹跨仓架构演进与性能基准验证",
                "avatar": "pebble-1",
                "color": "#5B8BB5",
                "workspace": "./workspaces/architect",
                "harness": "claude",
                "model": "claude-sonnet-4",
                "permissionMode": "auto",
                "schedules": [],
            },
            {
                "id": "swarm",
                "name": "并行研发组",
                "description": "Git Worktree 多子智能体并发协作",
                "avatar": "pebble-2",
                "color": "#7AAA98",
                "workspace": "./workspaces/swarm",
                "harness": "codex",
                "model": "gpt-5.3-codex",
                "permissionMode": "auto",
                "schedules": [],
            },
            {
                "id": "vault-guard",
                "name": "安全与密钥审计",
                "description": "后量子 Vault 凭据边界与权限校验",
                "avatar": "pebble-3",
                "color": "#D9774B",
                "workspace": "./workspaces/vault-guard",
                "harness": "opencode",
                "model": "anthropic/claude-sonnet-4",
                "permissionMode": "ask",
                "schedules": [],
            },
            {
                "id": "release",
                "name": "多端发版守卫",
                "description": "Apple、Android 与桌面端发版门禁核验",
                "avatar": "pebble-4",
                "color": "#9A7BC0",
                "workspace": "./workspaces/release",
                "harness": "claude",
                "model": "claude-sonnet-4",
                "permissionMode": "auto",
                "schedules": [],
            },
        ]
        user_msg_1 = "把 QUIC 网格的 5 阶段回落延迟实测汇总一下，并把 mesh_router.go 打开到 Stage 方便核对。"
        asst_msg_1 = (
            "已完成局域网与跨网多协议回落压测，`mesh_router.go` 已同步挂载至右侧 **Stage** 工作台：\n\n"
            "| 传输链路 | 首包建连 | 端到端 RTT | 状态 |\n"
            "| --- | ---: | ---: | --- |\n"
            "| LAN QUIC 直连 | 4.1 ms | 0.8 ms | 已就绪 |\n"
            "| WAN QUIC / UDP | 18.6 ms | 14.2 ms | 已就绪 |\n"
            "| TLS 443 + Yamux | 29.4 ms | 21.5 ms | 零丢包 |\n\n"
            "核心竞速选择器已切至零拷贝帧复用：\n\n"
            "```go\n"
            "conn, stage, err := mesh.DialHappyEyeballs(ctx, peer, mesh.WithPQM())\n"
            "if err != nil {\n"
            "    return fmt.Errorf(\"mesh dial %s: %w\", peer.ID, err)\n"
            "}\n"
            "```"
        )
        user_msg_2 = "拉起并行 Ripple 让 @builder 和 @verifier 在独立 Worktree 跑完竞态回归。"
        asst_msg_2 = "已在隔离 Git Worktree 启动 **QUIC 网格与凭据库加固** 协作组，`@builder` 与 `@verifier` 正并行执行 `-race` 回归验证，上下文缓存命中率 **91%**。"
        ripple_title = "QUIC 网格与凭据库加固"
        ripple_goal = "在隔离 Git Worktree 中并行验证 5 阶段 QUIC 竞速回落与后量子 Vault 零上下文注入。"
        ripple_members = [
            ("tsk_sc_planner", "planner", "worker", "opencode", "anthropic/claude-sonnet-4", "completed", "拆解传输层与密钥边界测试矩阵", "已输出 4 组并发测试矩阵与零明文断言清单。"),
            ("tsk_sc_builder", "builder", "worker", "codex", "gpt-5.3-codex", "completed", "补齐 Happy Eyeballs 零拷贝竞速单测", "在独立 Worktree 完成 12 组 QUIC/TLS 回落单测，0 冲突。"),
            ("tsk_sc_verifier", "verifier", "verifier", "claude", "claude-sonnet-4", "completed", "执行 go test -race -count=5 独立复核", "已完成 5 轮 -race 独立复核，零竞态通过，Vault 密钥零上下文泄露。"),
        ]
        ripple_posts = [
            ("coordinator", "coordinator", ["planner", "builder"], "brief", "@planner @builder 请在各自隔离的 Git Worktree 中完成 QUIC 5 阶段回落压测与 Vault 注入边界验证，完成后交由 @verifier 独立跑 `-race` 复核。"),
            ("worker", "planner", ["builder"], "update", "@builder 路由与密钥隔离清单已就绪：重点覆盖 `DialHappyEyeballs` 并发取消以及 `X25519 + ML-KEM-1024` 握手机制。"),
            ("worker", "builder", ["verifier"], "update", "@verifier 已在 `pebble/rpl-mesh-builder` 分支提交零拷贝帧复用补丁与 12 项边界单测，请独立复核。"),
            ("worker", "verifier", ["coordinator"], "review", "@coordinator 已交叉审查 `@builder` 的 Worktree Diff，`go test -race` 连续通过，Vault 密钥零上下文泄露断言全部绿灯，可一键合入主分支。"),
        ]
        vault_items = [
            {"kind": "ssh_key", "title": "GitHub 发版部署密钥", "generateSsh": True, "sshHost": "github.com", "sshPort": 22, "tags": ["release", "git"]},
            {"kind": "system_key", "subkind": "api_env", "title": "Anthropic 生产环境密钥", "env": {"ANTHROPIC_API_KEY": "sk-ant-demo-showcase-key"}, "allowedBots": ["architect", "swarm"], "tags": ["llm", "scoped"]},
            {"kind": "website_login", "title": "Cloudflare 核心域名控制台", "url": "https://dash.cloudflare.com", "username": "infra@pebble.local", "password": "demo-showcase-password", "totpSecret": "JBSWY3DPEHPK3PXP", "tags": ["dns", "totp"]},
            {"kind": "ssh_key", "title": "构建集群编译主机", "generateSsh": True, "sshHost": "build-node.mesh.local", "sshPort": 22, "tags": ["mesh", "ci"]},
        ]
        memories = [
            ("mem_sc_1", "_shared/memory/items/worktree-isolation.md", "global", "", "preference", "Git Worktree 并行隔离规范", "所有多智能体 Ripple 任务统一在独立 Git Worktree 中并发修改并经独立 Verifier 跑通 -race 后再合入主分支。", ["worktree", "ripple", "ci"], 1),
            ("mem_sc_2", "_shared/memory/items/pq-vault-policy.md", "global", "", "decision", "Vault 密钥零上下文泄露策略", "API Token、SSH 私钥与 TOTP 统一托管于后量子加密 Vault，通过受控环境变量或 MCP 按需注入，严禁明文进入提示词。", ["vault", "security", "pqc"], 1),
            ("mem_sc_3", "architect/memory/items/quic-happy-eyeballs.md", "bot", "architect", "fact", "5 阶段多协议 Mesh 竞速回落顺序", "优先尝试局域网 QUIC 直连，25ms 窗口平滑回落至 WAN QUIC、Tailcat、TLS 443 Yamux 与 HTTP/2 流传输。", ["mesh", "quic", "network"], 1),
            ("mem_sc_4", "architect/memory/items/native-apple-craft.md", "bot", "architect", "preference", "Apple 原生端多屏同构体验", "iPhone 与 iPad 采用统一 SwiftUI 状态机与原生分栏导航，保持 60/120Hz 跟手滚动与清晰代码排版。", ["swiftui", "ios", "ipad"], 0),
        ]
    else:
        bots = [
            {
                "id": "architect",
                "name": "System Architect",
                "description": "Cross-repo architecture & latency verification",
                "avatar": "pebble-1",
                "color": "#5B8BB5",
                "workspace": "./workspaces/architect",
                "harness": "claude",
                "model": "claude-sonnet-4",
                "permissionMode": "auto",
                "schedules": [],
            },
            {
                "id": "swarm",
                "name": "Parallel Swarm",
                "description": "Isolated Git worktree sub-agent coordinator",
                "avatar": "pebble-2",
                "color": "#7AAA98",
                "workspace": "./workspaces/swarm",
                "harness": "codex",
                "model": "gpt-5.3-codex",
                "permissionMode": "auto",
                "schedules": [],
            },
            {
                "id": "vault-guard",
                "name": "Vault & Security",
                "description": "Post-quantum Vault & sandbox boundary auditor",
                "avatar": "pebble-3",
                "color": "#D9774B",
                "workspace": "./workspaces/vault-guard",
                "harness": "opencode",
                "model": "anthropic/claude-sonnet-4",
                "permissionMode": "ask",
                "schedules": [],
            },
            {
                "id": "release",
                "name": "Release Guardian",
                "description": "Apple, Android & desktop release gatekeeper",
                "avatar": "pebble-4",
                "color": "#9A7BC0",
                "workspace": "./workspaces/release",
                "harness": "claude",
                "model": "claude-sonnet-4",
                "permissionMode": "auto",
                "schedules": [],
            },
        ]
        user_msg_1 = "Benchmark the 5-stage QUIC mesh fallback paths and open mesh_router.go in Stage."
        asst_msg_1 = (
            "Completed multi-protocol fallback benchmarks and mounted `mesh_router.go` in the **Stage** workbench:\n\n"
            "| Transport Path | Handshake | Median RTT | Status |\n"
            "| --- | ---: | ---: | --- |\n"
            "| Direct LAN QUIC | 4.1 ms | 0.8 ms | Active |\n"
            "| WAN QUIC / UDP | 18.6 ms | 14.2 ms | Ready |\n"
            "| TLS 443 + Yamux | 29.4 ms | 21.5 ms | Verified |\n\n"
            "Zero-copy Happy Eyeballs dialer in `mesh_router.go`:\n\n"
            "```go\n"
            "conn, stage, err := mesh.DialHappyEyeballs(ctx, peer, mesh.WithPQM())\n"
            "if err != nil {\n"
            "    return fmt.Errorf(\"mesh dial %s: %w\", peer.ID, err)\n"
            "}\n"
            "```"
        )
        user_msg_2 = "Spawn a parallel Ripple so @builder and @verifier run race checks in isolated worktrees."
        asst_msg_2 = "Launched Ripple **QUIC Mesh & Vault Hardening** across isolated Git worktrees. `@builder` and `@verifier` are running `-race` verification with **91%** prompt-cache hit rate."
        ripple_title = "QUIC Mesh & Vault Hardening"
        ripple_goal = "Verify 5-stage Happy Eyeballs QUIC fallback and post-quantum Vault secret injection across isolated Git worktrees."
        ripple_members = [
            ("tsk_sc_planner", "planner", "worker", "opencode", "anthropic/claude-sonnet-4", "completed", "Map transport & Vault boundary matrix", "Published 4-stage transport test plan and zero-leak assertions."),
            ("tsk_sc_builder", "builder", "worker", "codex", "gpt-5.3-codex", "completed", "Implement zero-copy Happy Eyeballs tests", "Committed 12 QUIC/TLS fallback tests in isolated worktree with 0 conflicts."),
            ("tsk_sc_verifier", "verifier", "verifier", "claude", "claude-sonnet-4", "completed", "Run go test -race -count=5 peer audit", "Verified @builder worktree diff; 5/5 race passes clean with zero leaks."),
        ]
        ripple_posts = [
            ("coordinator", "coordinator", ["planner", "builder"], "brief", "@planner @builder Validate 5-stage QUIC fallback cancellation and scoped Vault secret injection in isolated Git worktrees, then hand off to @verifier."),
            ("worker", "planner", ["builder"], "update", "@builder Test matrix ready: cover `DialHappyEyeballs` context teardown and `X25519 + ML-KEM-1024` hybrid handshake rotation."),
            ("worker", "builder", ["verifier"], "update", "@verifier Landed zero-copy frame multiplexing and 12 fallback unit tests on branch `pebble/rpl-mesh-builder`. Ready for independent audit."),
            ("worker", "verifier", ["coordinator"], "review", "@coordinator Verified `@builder` worktree diff: `go test -race` passed cleanly and plaintext secrets never enter prompt context. Ready to land."),
        ]
        vault_items = [
            {"kind": "ssh_key", "title": "GitHub Release Deploy Key", "generateSsh": True, "sshHost": "github.com", "sshPort": 22, "tags": ["release", "git"]},
            {"kind": "system_key", "subkind": "api_env", "title": "Anthropic Production API", "env": {"ANTHROPIC_API_KEY": "sk-ant-demo-showcase-key"}, "allowedBots": ["architect", "swarm"], "tags": ["llm", "scoped"]},
            {"kind": "website_login", "title": "Cloudflare Core DNS", "url": "https://dash.cloudflare.com", "username": "infra@pebble.local", "password": "demo-showcase-password", "totpSecret": "JBSWY3DPEHPK3PXP", "tags": ["dns", "totp"]},
            {"kind": "ssh_key", "title": "Build Cluster Bastion", "generateSsh": True, "sshHost": "build-node.mesh.local", "sshPort": 22, "tags": ["mesh", "ci"]},
        ]
        memories = [
            ("mem_sc_1", "_shared/memory/items/worktree-isolation.md", "global", "", "preference", "Isolated Git worktree Ripples", "Run parallel sub-agents in isolated Git worktrees and require an independent verifier pass with -race before landing to main.", ["worktree", "ripple", "ci"], 1),
            ("mem_sc_2", "_shared/memory/items/pq-vault-policy.md", "global", "", "decision", "Zero-context Vault secret injection", "Store SSH keys, API tokens, and TOTP seeds in post-quantum Pebble Vault; inject via scoped MCP or 0600 TTL files without exposing plaintext to prompts.", ["vault", "security", "pqc"], 1),
            ("mem_sc_3", "architect/memory/items/quic-happy-eyeballs.md", "bot", "architect", "fact", "5-stage Mesh Happy Eyeballs order", "Prefer direct LAN QUIC first, racing WAN QUIC/UDP, Tailcat, TLS 443 Yamux, and HTTP/2 streaming within a 25ms fallback budget.", ["mesh", "quic", "network"], 1),
            ("mem_sc_4", "architect/memory/items/native-apple-craft.md", "bot", "architect", "preference", "Native SwiftUI multi-device parity", "Keep iPhone and iPad navigation native with shared state machines, crisp code typography, and instant session handoff.", ["swiftui", "ios", "ipad"], 0),
        ]

    go_source = '''package mesh

import (
\t"context"
\t"fmt"
\t"time"
)

// TransportStage enumerates Pebble's 5-stage Happy Eyeballs fallback order.
type TransportStage string

const (
\tStageDirectLAN  TransportStage = "lan-quic"
\tStageWANQUIC    TransportStage = "wan-quic"
\tStageTailcatUDP TransportStage = "tailcat-udp"
\tStageTLS443     TransportStage = "tls443-yamux"
\tStageHTTP2Relay TransportStage = "h2-stream"
)

// DialHappyEyeballs races direct QUIC against resilient TLS 443 fallback
// using hybrid X25519 + ML-KEM-1024 post-quantum mutual authentication.
func DialHappyEyeballs(ctx context.Context, peer PeerEndpoint, opts ...DialOption) (*Conn, TransportStage, error) {
\tcfg := defaultDialConfig(opts...)
\twinners := make(chan dialResult, len(cfg.Stages))

\tfor idx, stage := range cfg.Stages {
\t\tgo func(delay time.Duration, st TransportStage) {
\t\t\tif delay > 0 {
\t\t\t\ttimer := time.NewTimer(delay)
\t\t\t\tdefer timer.Stop()
\t\t\t\tselect {
\t\t\t\tcase <-ctx.Done():
\t\t\t\t\treturn
\t\t\t\tcase <-timer.C:
\t\t\t\t}
\t\t\t}
\t\t\tc, err := dialStagePQM(ctx, peer, st, cfg.Identity)
\t\t\twinners <- dialResult{conn: c, stage: st, err: err}
\t\t}(time.Duration(idx)*25*time.Millisecond, stage)
\t}

\tvar lastErr error
\tfor range cfg.Stages {
\t\tselect {
\t\tcase <-ctx.Done():
\t\t\treturn nil, "", ctx.Err()
\t\tcase res := <-winners:
\t\t\tif res.err == nil {
\t\t\t\treturn res.conn, res.stage, nil
\t\t\t}
\t\t\tlastErr = res.err
\t\t}
\t}
\treturn nil, "", fmt.Errorf("all mesh stages exhausted for %s: %w", peer.ID, lastErr)
}
'''
    return {
        "bots": bots,
        "user_msg_1": user_msg_1,
        "asst_msg_1": asst_msg_1,
        "user_msg_2": user_msg_2,
        "asst_msg_2": asst_msg_2,
        "ripple_title": ripple_title,
        "ripple_goal": ripple_goal,
        "ripple_members": ripple_members,
        "ripple_posts": ripple_posts,
        "vault_items": vault_items,
        "memories": memories,
        "go_source": go_source,
    }


def customize_sandbox(sdir: Path, port: int, token: str, pebble_bin: Path, pid: int, is_zh: bool) -> int:
    data = build_showcase_data(is_zh)
    # 1. Stop initial pebble process so we can rewrite config + SQLite cleanly without lock contention
    try:
        os.kill(pid, signal.SIGTERM)
        for _ in range(40):
            try:
                os.kill(pid, 0)
                time.sleep(0.05)
            except OSError:
                break
    except OSError:
        pass

    # 2. Rewrite config/bots.json with only our 4 showcase bots (absolute workspace paths!)
    cfg_path = sdir / "config/bots.json"
    cfg = json.loads(cfg_path.read_text(encoding="utf-8"))
    for b in data["bots"]:
        wdir = (sdir / "workspaces" / b["id"]).resolve()
        wdir.mkdir(parents=True, exist_ok=True)
        b["workspace"] = str(wdir)
    cfg["bots"] = data["bots"]
    cfg_path.write_text(json.dumps(cfg, ensure_ascii=False, indent=2) + "\n", encoding="utf-8")

    # 3. Write workspaces/architect/mesh_router.go
    (sdir / "workspaces/architect/mesh_router.go").write_text(data["go_source"], encoding="utf-8")

    # 4. Clean & re-seed SQLite tables in state/hub.db using _LiveSchemaHelper (zero NULL string columns!)
    now = datetime.now(timezone.utc)
    db_path = sdir / "state/hub.db"
    conn = sqlite3.connect(str(db_path))
    schema = regression_seed._LiveSchemaHelper(conn)
    try:
        for tbl in ("messages", "sessions", "bot_tasks", "bot_task_events", "ripples", "ripple_posts", "bot_stage_latest", "memory_docs", "memory_chunks", "context_rotations", "turn_telemetry"):
            try:
                conn.execute(f"DELETE FROM {tbl}")
            except sqlite3.OperationalError:
                pass

        for old_jsonl in (sdir / "state/messages").glob("*.jsonl"):
            old_jsonl.unlink()

        sid = "ses_showcase_arch"
        conn.execute(
            """INSERT INTO sessions (id, bot_id, runtime_session_id, harness, provider, model, status, title,
               last_error, handoff_note, turn_count, total_cost_usd, last_input_tokens, last_cache_read_tokens,
               last_cache_write_tokens, last_context_tokens, last_context_window_tokens, last_cache_touch_at,
               created_at, last_active_at, ended_at)
               VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)""",
            (
                sid, "architect", "rt_sc_01", "claude", "anthropic", "claude-sonnet-4", "active",
                data["ripple_title"], "", "", 2, 0.024, 18400, 16800, 900, 28400, 200000,
                iso_utc(now - timedelta(minutes=1)), iso_utc(now - timedelta(minutes=18)),
                iso_utc(now - timedelta(minutes=1)), "",
            ),
        )

        stage_ref = {
            "id": "stg_sc_1",
            "kind": "file",
            "title": "mesh_router.go",
            "subtitle": "internal/mesh",
            "path": "mesh_router.go",
            "createdAt": iso_utc(now - timedelta(minutes=4)),
        }
        conn.execute(
            "INSERT INTO bot_stage_latest (bot_id, stage_json, updated_at) VALUES (?,?,?)",
            ("architect", json.dumps(stage_ref, ensure_ascii=False), stage_ref["createdAt"]),
        )

        msgs = [
            ("msg_sc_1", 1, "user", "ios", data["user_msg_1"], "[]", "", 0, 0.0, 0, 0, 0, 0, 0, -1.0, iso_utc(now - timedelta(minutes=12))),
            ("msg_sc_2", 1, "assistant", "architect", data["asst_msg_1"], '["read_file","bash","stage_open"]', "", 1680, 0.014, 14200, 310, 12800, 600, 22400, 0.901, iso_utc(now - timedelta(minutes=11))),
            ("msg_sc_3", 2, "user", "ios", data["user_msg_2"], "[]", "", 0, 0.0, 0, 0, 0, 0, 0, -1.0, iso_utc(now - timedelta(minutes=4))),
            ("msg_sc_4", 2, "assistant", "architect", data["asst_msg_2"], '["ripple_spawn","worktree"]', "", 1240, 0.010, 18400, 145, 16800, 900, 28400, 0.913, iso_utc(now - timedelta(minutes=3))),
        ]
        jsonl_lines = []
        for uid, turn, role, sender, text, tools, stg, dur, cost, inp, outp, cr, cw, ctx_t, hit, ts in msgs:
            conn.execute(
                """INSERT INTO messages (msg_uid, session_id, bot_id, turn, role, sender, recipient, text,
                   media_json, stage_json, tools_json, duration_ms, cost_usd, input_tokens, output_tokens,
                   cache_read_tokens, cache_write_tokens, context_tokens, cache_hit_rate, rotation_json,
                   steered, bot_read_at, client_msg_id, origin_host, created_at)
                   VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,0,'','','',?)""",
                (uid, sid, "architect", turn, role, sender, "", text, "[]", stg, tools, dur, cost, inp, outp, cr, cw, ctx_t, hit, "", ts),
            )
            entry = {"id": uid, "botId": "architect", "role": role, "from": sender, "text": text, "sessionId": sid, "turn": turn, "createdAt": ts}
            tlist = json.loads(tools)
            if tlist:
                entry["tools"] = tlist
            if dur:
                entry["durationMs"] = dur
            if hit >= 0:
                entry["cacheHitRate"] = hit
            jsonl_lines.append(json.dumps(entry, ensure_ascii=False))
        (sdir / "state/messages/architect.jsonl").write_text("\n".join(jsonl_lines) + "\n", encoding="utf-8")

        # Ripple & parallel members (via _LiveSchemaHelper so every NOT NULL column gets default)
        rid = "rpl_showcase_1"
        r_created = iso_utc(now - timedelta(minutes=9))
        r_updated = iso_utc(now - timedelta(minutes=1))
        schema.insert(
            "ripples",
            {
                "id": rid,
                "bot_id": "architect",
                "title": data["ripple_title"],
                "goal": data["ripple_goal"],
                "status": "active",
                "workdir": str((sdir / "workspaces/architect").resolve()),
                "repo_root": str((sdir / "workspaces/architect").resolve()),
                "target_branch": "pebble/rpl-mesh",
                "coordinator_read_seq": 4,
                "max_turns": 80,
                "total_turns": 6,
                "total_cost_usd": 0.032,
                "stall_timeout_sec": 86400,
                "created_at": r_created,
                "updated_at": r_updated,
                "finished_at": "",
            },
            replace=True,
        )
        for idx, (tid, alias, role, harness, model, st, title, output) in enumerate(data["ripple_members"]):
            tc = iso_utc(now - timedelta(minutes=8 - idx * 2))
            tf = "" if st == "running" else iso_utc(now - timedelta(minutes=6 - idx * 2))
            schema.insert(
                "bot_tasks",
                {
                    "id": tid,
                    "bot_id": "architect",
                    "kind": "worker",
                    "title": title,
                    "prompt": title,
                    "status": st,
                    "device_id": "local",
                    "harness": harness,
                    "model": model,
                    "permission_mode": "auto",
                    "workdir": str((sdir / "workspaces/architect").resolve()),
                    "workspace_id": "",
                    "isolation": "worktree",
                    "worktree_branch": f"pebble/rpl-{alias}",
                    "worktree_path": str((sdir / f"workspaces/architect/.wt-{alias}").resolve()),
                    "checkpoint_ref": "",
                    "base_ref": "HEAD",
                    "ripple_id": rid,
                    "alias": alias,
                    "role": role,
                    "group_name": "",
                    "last_read_seq": idx + 1,
                    "forked_from": "",
                    "delivery": "receipt",
                    "depends_on_json": "[]",
                    "parent_task_id": "",
                    "routine_id": "",
                    "routine_name": "",
                    "trigger": "manual",
                    "slot_key": "",
                    "runtime_session_id": f"rt_{tid}",
                    "output": output,
                    "error": "",
                    "tools_json": '["read_file","bash"]',
                    "duration_ms": 2400,
                    "cost_usd": 0.009,
                    "input_tokens": 6400,
                    "output_tokens": 210,
                    "created_at": tc,
                    "started_at": tc,
                    "finished_at": tf,
                    "injected_at": tf,
                },
                replace=True,
            )

        for idx, (akind, aalias, mentions, kind, body) in enumerate(data["ripple_posts"], start=1):
            schema.insert(
                "ripple_posts",
                {
                    "ripple_id": rid,
                    "bot_id": "architect",
                    "author_kind": akind,
                    "author_id": aalias,
                    "author_alias": aalias,
                    "mentions_json": json.dumps(mentions),
                    "kind": kind,
                    "body": body,
                    "attachments_json": "{}",
                    "hop": idx - 1,
                    "created_at": iso_utc(now - timedelta(minutes=8 - idx)),
                },
            )

        # Memories
        for idx, (doc_id, rel_path, scope, bot_id, kind, title, body, tags, pin) in enumerate(data["memories"]):
            f_path = sdir / "workspaces" / rel_path
            f_path.parent.mkdir(parents=True, exist_ok=True)
            f_path.write_text(f"# {title}\n\n{body}\n", encoding="utf-8")
            ts = iso_utc(now - timedelta(minutes=25 - idx * 4))
            conn.execute(
                """INSERT INTO memory_docs (doc_id, path, scope, bot_id, doc_type, kind, title, body, why,
                   tags_json, status, pin, confidence, valid_from, valid_until, superseded_by,
                   source_session, source_author, created_at, updated_at, mtime_unix, size, sha256)
                   VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,'','','','','user',?,?,0,?,?)""",
                (doc_id, rel_path, scope, bot_id, "item", kind, title, body, "", json.dumps(tags),
                 "active", pin, 0.95, ts, ts, len(body.encode("utf-8")), f"sha_{doc_id}"),
            )

        conn.commit()
    finally:
        conn.close()

    # 5. Relaunch pebble serve isolated on same port
    env = os.environ.copy()
    for k in ("PEBBLE_API_TOKEN", "BOT_HUB_API_TOKEN", "PEBBLE_HUB_URL", "BOT_HUB_URL", "PEBBLE_CONFIG", "BOT_HUB_CONFIG"):
        env.pop(k, None)
    log_f = open(sdir / "showcase-serve.log", "ab")
    proc = subprocess.Popen(
        [str(pebble_bin), "serve", "-config", str(cfg_path)],
        cwd=str(sdir),
        env=env,
        stdout=log_f,
        stderr=subprocess.STDOUT,
        stdin=subprocess.DEVNULL,
    )
    base_url = f"http://127.0.0.1:{port}"
    for _ in range(60):
        try:
            req = urllib.request.Request(f"{base_url}/api/meta", headers={"Authorization": f"Bearer {token}"})
            with urllib.request.urlopen(req, timeout=2) as r:
                if r.status == 200:
                    break
        except Exception:
            time.sleep(0.1)

    # 6. Seed Vault credentials via live API & assert Ripple + File endpoints return HTTP 200
    for item in data["vault_items"]:
        try:
            api_post(base_url, token, "/api/vault/items", item)
        except Exception as e:
            print(f"  [warn] vault seed {item['title']}: {e}", file=sys.stderr)

    for probe in ("/api/ripples/rpl_showcase_1", "/api/bots/architect/files/content?path=mesh_router.go"):
        req = urllib.request.Request(f"{base_url}{probe}", headers={"Authorization": f"Bearer {token}"})
        with urllib.request.urlopen(req, timeout=5) as r:
            assert r.status == 200, f"Probe {probe} failed: {r.status}"
        print(f"  [verified HTTP 200] {probe}")

    return proc.pid


def send_regression_cmd(
    cmd_file: Path,
    ack_file: Path,
    seq: int,
    route_url: str,
    timeout_sec: float = 12.0,
    screenshot_path: str | None = None,
    settle_ms: int | None = None,
):
    payload: dict = {"seq": seq, "url": route_url}
    if screenshot_path:
        payload["screenshotPath"] = screenshot_path
    if settle_ms is not None:
        payload["settleMs"] = settle_ms
    tmp = cmd_file.with_suffix(f".tmp.{os.getpid()}")
    tmp.write_text(json.dumps(payload) + "\n", encoding="utf-8")
    os.replace(tmp, cmd_file)
    deadline = time.time() + timeout_sec
    while time.time() < deadline:
        if ack_file.is_file():
            try:
                ack = json.loads(ack_file.read_text(encoding="utf-8"))
                if int(ack.get("seq", -1)) == seq:
                    if not ack.get("ok", False):
                        raise RuntimeError(f"Regression route rejected (seq={seq}): {route_url}")
                    return
            except (ValueError, OSError):
                pass
        time.sleep(0.08)
    raise RuntimeError(f"Timed out waiting for regression ack seq={seq} url={route_url}")


def capture_device(
    udid: str,
    bundle_id: str,
    app_path: Path,
    base_url: str,
    token: str,
    lang_param: str,
    apple_lang: str,
    theme: str,
    out_dir: Path,
    expect_landscape: bool,
):
    out_dir.mkdir(parents=True, exist_ok=True)
    subprocess.run(["xcrun", "simctl", "terminate", udid, bundle_id], check=False, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
    subprocess.run(["xcrun", "simctl", "install", udid, str(app_path)], check=True)
    subprocess.run(["xcrun", "simctl", "ui", udid, "appearance", theme], check=False)
    subprocess.run([
        "xcrun", "simctl", "status_bar", udid, "override",
        "--time", "9:41", "--batteryState", "charged", "--batteryLevel", "100",
        "--wifiBars", "3", "--cellularMode", "active", "--cellularBars", "4",
    ], check=False)

    routes = [
        ("01_orchestrator.png", f"pebble://bot/architect?panel=chat&scroll=bottom&theme={theme}&lang={lang_param}"),
        ("02_ripples.png", f"pebble://bot/architect?panel=stage&kind=ripple&rippleId=rpl_showcase_1&theme={theme}&lang={lang_param}"),
        ("03_stage.png", f"pebble://bot/architect?panel=stage&kind=file&path=mesh_router.go&scroll=top&theme={theme}&lang={lang_param}"),
        ("04_vault.png", f"pebble://settings/vault?theme={theme}&lang={lang_param}"),
        ("05_memory_mesh.png", f"pebble://settings/memory?theme={theme}&lang={lang_param}"),
    ]

    only_filter = set(filter(None, os.environ.get("PEBBLE_ONLY_SLIDES", "").split(",")))
    if only_filter:
        routes = [r for r in routes if r[0] in only_filter]

    tag = f"{udid[:8]}_{theme}_{lang_param}_{os.getpid()}"
    cmd_file = Path(f"/tmp/pebble_sc_cmd_{tag}.json")
    ack_file = Path(f"/tmp/pebble_sc_ack_{tag}.json")
    for f in (cmd_file, ack_file):
        try:
            f.unlink()
        except OSError:
            pass
    ack_file.write_text('{"seq":0,"ok":true,"url":""}\n', encoding="utf-8")

    launch_env = os.environ.copy()
    launch_env.update({
        "SIMCTL_CHILD_PEBBLE_REGRESSION_URL": base_url,
        "SIMCTL_CHILD_PEBBLE_REGRESSION_TOKEN": token,
        "SIMCTL_CHILD_PEBBLE_REGRESSION_THEME": theme,
        "SIMCTL_CHILD_PEBBLE_REGRESSION_LANG": lang_param,
        "SIMCTL_CHILD_PEBBLE_REGRESSION_ROUTE": routes[0][1],
        "SIMCTL_CHILD_PEBBLE_REGRESSION_CMD_FILE": str(cmd_file),
        "SIMCTL_CHILD_PEBBLE_REGRESSION_ACK_FILE": str(ack_file),
    })
    try:
        subprocess.run(
            ["xcrun", "simctl", "launch", "--terminate-running-process", udid, bundle_id, "-AppleLanguages", apple_lang],
            env=launch_env,
            check=True,
            stdout=subprocess.DEVNULL,
        )
        time.sleep(2.4)

        for seq, (fname, route_url) in enumerate(routes, start=1):
            send_regression_cmd(cmd_file, ack_file, seq, route_url, timeout_sec=8.0)
            time.sleep(2.0 if "stage" in route_url or "vault" in route_url else 1.6)
            dest = out_dir / fname
            subprocess.run(["xcrun", "simctl", "io", udid, "screenshot", str(dest)], check=True, stdout=subprocess.DEVNULL)
            w, h = png_dimensions(dest)
            if expect_landscape and w <= h:
                raise RuntimeError(f"Expected landscape screenshot for {dest}, got {w}x{h}")
            if not expect_landscape and h <= w:
                raise RuntimeError(f"Expected portrait screenshot for {dest}, got {w}x{h}")
            print(f"  captured [{theme}] {dest.relative_to(ROOT)} ({w}x{h})")
    finally:
        subprocess.run(["xcrun", "simctl", "terminate", udid, bundle_id], check=False, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
        subprocess.run(["xcrun", "simctl", "status_bar", udid, "clear"], check=False)
        for f in (cmd_file, ack_file):
            try:
                f.unlink()
            except OSError:
                pass


def list_pids_for_exec(exec_path: str) -> set[int]:
    out = subprocess.run(["pgrep", "-f", exec_path], capture_output=True, text=True)
    pids = set()
    for line in out.stdout.splitlines():
        line = line.strip()
        if line.isdigit():
            pids.add(int(line))
    return pids


def resolve_agent_desktop_bin() -> str:
    found = shutil.which("agent-desktop")
    if found:
        return found
    cand = Path("/Users/junrong/.nvm/versions/node/v24.14.1/bin/agent-desktop")
    return str(cand) if cand.is_file() else ""


def list_agent_desktop_window_ids(desktop_bin: str) -> set[int]:
    if not desktop_bin:
        return set()
    res = subprocess.run([desktop_bin, "list-windows", "--app", "Pebble"], capture_output=True, text=True)
    if res.returncode != 0:
        return set()
    out = set()
    for raw_id in regression_seed.parse_agent_desktop_window_ids(res.stdout):
        s = str(raw_id).strip()
        if s.isdigit() and int(s) > 0:
            out.add(int(s))
    return out


def find_macos_window_id(pid: int) -> int:
    swift_code = f"""
import CoreGraphics
import Foundation
let targetPID = {pid}
let opts = CGWindowListOption(arrayLiteral: .optionOnScreenOnly, .excludeDesktopElements)
let lists: [[[String: Any]]] = [
    (CGWindowListCopyWindowInfo(opts, kCGNullWindowID) as? [[String: Any]]) ?? [],
    (CGWindowListCopyWindowInfo([.optionAll, .excludeDesktopElements], kCGNullWindowID) as? [[String: Any]]) ?? [],
]
var bestID = 0
var bestArea = 0.0
for list in lists {{
    for w in list {{
        guard let ownerNum = w[kCGWindowOwnerPID as String] as? NSNumber, ownerNum.intValue == targetPID,
              let widNum = w[kCGWindowNumber as String] as? NSNumber,
              let rawBounds = w[kCGWindowBounds as String],
              let rect = CGRect(dictionaryRepresentation: rawBounds as! CFDictionary) else {{
            continue
        }}
        let layer = (w[kCGWindowLayer as String] as? NSNumber)?.intValue ?? 0
        let area = Double(rect.width * rect.height)
        if layer == 0 && rect.width >= 600 && rect.height >= 400 && area > bestArea {{
            bestArea = area
            bestID = widNum.intValue
        }}
    }}
    if bestID > 0 {{ break }}
}}
if bestID > 0 {{ print(bestID) }}
"""
    out = subprocess.check_output(["swift", "-e", swift_code], text=True).strip()
    return int(out) if out.isdigit() else 0


def capture_macos(
    mac_app: Path,
    base_url: str,
    token: str,
    lang_param: str,
    apple_lang: str,
    theme: str,
    out_dir: Path,
):
    out_dir.mkdir(parents=True, exist_ok=True)
    routes = [
        ("01_orchestrator.png", f"pebble://bot/architect?panel=chat&scroll=bottom&theme={theme}&lang={lang_param}"),
        ("02_stage.png", f"pebble://bot/architect?panel=stage&kind=file&path=mesh_router.go&scroll=top&theme={theme}&lang={lang_param}"),
        ("03_ripples.png", f"pebble://bot/architect?panel=stage&kind=ripple&rippleId=rpl_showcase_1&theme={theme}&lang={lang_param}"),
        ("04_vault.png", f"pebble://settings/vault?theme={theme}&lang={lang_param}"),
    ]
    only_filter = set(filter(None, os.environ.get("PEBBLE_ONLY_SLIDES", "").split(",")))
    if only_filter:
        routes = [r for r in routes if r[0] in only_filter]
    if not routes:
        return

    tag = f"mac_{theme}_{lang_param}_{os.getpid()}"
    cmd_file = Path(f"/tmp/pebble_sc_cmd_{tag}.json")
    ack_file = Path(f"/tmp/pebble_sc_ack_{tag}.json")
    for f in (cmd_file, ack_file):
        try:
            f.unlink()
        except OSError:
            pass
    cmd_file.write_text('{"seq":0,"url":""}\n', encoding="utf-8")
    ack_file.write_text('{"seq":0,"ok":true,"url":""}\n', encoding="utf-8")

    exec_bin = str((mac_app / "Contents/MacOS/Pebble").resolve())
    before_pids = list_pids_for_exec(exec_bin)
    spawned_pid = 0
    try:
        subprocess.run(
            [
                "open", "-n", "-F", str(mac_app.resolve()),
                "--env", f"PEBBLE_REGRESSION_URL={base_url}",
                "--env", f"PEBBLE_REGRESSION_TOKEN={token}",
                "--env", f"PEBBLE_REGRESSION_THEME={theme}",
                "--env", f"PEBBLE_REGRESSION_LANG={lang_param}",
                "--env", f"PEBBLE_REGRESSION_ROUTE={routes[0][1]}",
                "--env", f"PEBBLE_REGRESSION_CMD_FILE={cmd_file}",
                "--env", f"PEBBLE_REGRESSION_ACK_FILE={ack_file}",
            ],
            check=True,
        )
        for _ in range(30):
            new_pids = list_pids_for_exec(exec_bin) - before_pids
            if new_pids:
                spawned_pid = sorted(new_pids)[-1]
                break
            time.sleep(0.2)
        if not spawned_pid:
            raise RuntimeError("Failed to spawn background macOS Pebble regression process")

        time.sleep(1.8)
        for seq, (fname, route_url) in enumerate(routes, start=1):
            dest = (out_dir / fname).resolve()
            settle = 2100 if ("stage" in route_url or "vault" in route_url) else 1700
            send_regression_cmd(
                cmd_file,
                ack_file,
                seq,
                route_url,
                timeout_sec=16.0,
                screenshot_path=str(dest),
                settle_ms=settle,
            )
            wid = 0
            for _ in range(12):
                wid = find_macos_window_id(spawned_pid)
                if wid > 0:
                    break
                time.sleep(0.25)
            used_ws = False
            if wid > 0:
                time.sleep(0.35)
                sc_tmp = dest.with_suffix(".metal.png")
                sc_res = subprocess.run(["/usr/sbin/screencapture", "-x", "-o", "-l", str(wid), str(sc_tmp)], capture_output=True)
                if sc_res.returncode == 0 and sc_tmp.is_file() and sc_tmp.stat().st_size > 16384:
                    mw, mh = png_dimensions(sc_tmp)
                    if mw >= 1000 and mh >= 600:
                        sc_tmp.replace(dest)
                        used_ws = True
                sc_tmp.unlink(missing_ok=True)
            if not used_ws:
                raise RuntimeError(f"WindowServer Metal screencapture failed for {dest} (pid={spawned_pid}, wid={wid})")
            w, h = png_dimensions(dest)
            if w < 1000 or h < 600:
                raise RuntimeError(f"Unexpected macOS window size for {dest}: {w}x{h}")
            print(f"  captured macOS [{theme}] Metal {dest.relative_to(ROOT)} ({w}x{h}, wid={wid})")
    finally:
        if spawned_pid:
            try:
                os.kill(spawned_pid, signal.SIGTERM)
                for _ in range(25):
                    os.kill(spawned_pid, 0)
                    time.sleep(0.1)
                os.kill(spawned_pid, signal.SIGKILL)
            except OSError:
                pass
        for f in (cmd_file, ack_file):
            try:
                f.unlink()
            except OSError:
                pass


def main():
    sim_app = find_sim_app()
    mac_app = find_mac_app()
    pebble_bin = find_pebble_bin()
    with open(sim_app / "Info.plist", "rb") as f:
        bundle_id = plistlib.load(f)["CFBundleIdentifier"]
    print(f"Using iOS Pebble.app ({bundle_id}) at {sim_app}")
    print(f"Using macOS Pebble.app at {mac_app}")
    print(f"Using pebble daemon at {pebble_bin}")

    ios_lock = open(Path(tempfile.gettempdir()) / "pebble-sim-ios.lock", "w")
    ipad_lock = open(Path(tempfile.gettempdir()) / "pebble-sim-ipad.lock", "w")
    fcntl.flock(ios_lock, fcntl.LOCK_EX)
    fcntl.flock(ipad_lock, fcntl.LOCK_EX)
    try:
        for asc_locale, lang_param, apple_lang, is_zh in [
            ("en-US", "en", "(en)", False),
            ("zh-Hans", "zh-CN", "(zh-Hans)", True),
        ]:
            print(f"\n=== Capturing locale {asc_locale} (lang={lang_param}) ===")
            sb_raw = subprocess.check_output(
                [str(ROOT / "scripts/regression-sandbox.sh"), "start", "--preset=full", f"--bin={pebble_bin}", "--json"],
                text=True,
            )
            sb = json.loads(sb_raw)
            sdir = Path(sb["dir"])
            port = int(sb["port"])
            token = sb["token"]
            pid = int(sb["pid"])
            new_pid = pid
            try:
                new_pid = customize_sandbox(sdir, port, token, pebble_bin, pid, is_zh)
                base_url = f"http://127.0.0.1:{port}"
                for theme, raw_folder in [("light", "raw"), ("dark", "raw-dark")]:
                    raw_root = ROOT / "docs/appstore/screenshots" / raw_folder / asc_locale
                    capture_device(IPHONE_UDID, bundle_id, sim_app, base_url, token, lang_param, apple_lang, theme, raw_root / "iphone-pro", expect_landscape=False)
                    capture_device(IPAD_UDID, bundle_id, sim_app, base_url, token, lang_param, apple_lang, theme, raw_root / "ipad-11-landscape", expect_landscape=True)
                    capture_macos(mac_app, base_url, token, lang_param, apple_lang, theme, raw_root / "macos")
            finally:
                for p in (new_pid, pid):
                    try:
                        os.kill(p, signal.SIGTERM)
                    except OSError:
                        pass
                subprocess.run([str(ROOT / "scripts/regression-sandbox.sh"), "stop", str(sdir)], check=False, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
                shutil.rmtree(sdir, ignore_errors=True)
    finally:
        fcntl.flock(ipad_lock, fcntl.LOCK_UN)
        fcntl.flock(ios_lock, fcntl.LOCK_UN)

    screenshots_dir = ROOT / "docs/appstore/screenshots"
    print("\n=== Composing 34 Light-Canvas Scheme 1 PNGs ===")
    subprocess.run(["swift", str(ROOT / "scripts/compose_appstore_screenshots.swift"), str(screenshots_dir)], cwd=str(ROOT), check=True)
    print("\n=== Composing 34 Dark-Canvas Scheme 1 PNGs ===")
    subprocess.run(["swift", str(ROOT / "scripts/compose_appstore_screenshots.swift"), str(screenshots_dir), "--dark-out", str(screenshots_dir / "dark")], cwd=str(ROOT), check=True)


if __name__ == "__main__":
    main()
