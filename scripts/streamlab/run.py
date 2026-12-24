#!/usr/bin/env python3
"""CLI entrypoint for Pebble StreamLab (dual-pass four-platform streaming verification)."""
from __future__ import annotations

import argparse
from datetime import datetime, timezone
import json
from pathlib import Path
import sys
from typing import Any

STREAMLAB_DIR = Path(__file__).resolve().parent
REPO_ROOT = STREAMLAB_DIR.parents[1]
if str(STREAMLAB_DIR) not in sys.path:
    sys.path.insert(0, str(STREAMLAB_DIR))

import apple_driver  # noqa: E402
import chaos_proxy  # noqa: E402
import contracts  # noqa: E402
from orchestrator import (  # noqa: E402
    DEFAULT_CASES,
    DEFAULT_OUT_ROOT,
    VALID_HUB_HOSTS,
    VALID_MODES,
    VALID_TARGETS,
    run_self_test,
    run_streamlab,
    write_summary_report,
)
import report as report_mod  # noqa: E402
import web_android_driver  # noqa: E402


def parse_args(argv: list[str] | None = None) -> argparse.Namespace:
    parser = argparse.ArgumentParser(description="Pebble StreamLab dual-pass orchestrator")
    parser.add_argument("--self-test", action="store_true", help="Run zero-GUI offline self-test")
    parser.add_argument(
        "--targets",
        default=",".join(VALID_TARGETS),
        help="Comma-separated targets (web,macos,ios,android)",
    )
    parser.add_argument(
        "--cases",
        default=",".join(DEFAULT_CASES),
        help="Comma-separated scenario IDs (e.g. ST-01,ST-02)",
    )
    parser.add_argument(
        "--out-dir",
        default=str(DEFAULT_OUT_ROOT),
        help="Output report root outside repo (default: /tmp/pebble-streamlab-report)",
    )
    parser.add_argument(
        "--mode",
        choices=VALID_MODES,
        default="dual",
        help="Execution mode: dual (Pass 1 + Pass 2), perf (Pass 1 only), visual (Pass 2 only)",
    )
    parser.add_argument(
        "--hub-host",
        choices=VALID_HUB_HOSTS,
        default="local",
        help="Hub host target: local|mac-mini|predator",
    )
    parser.add_argument("--ios-host", default="mac-mini", help="Remote macOS host for iOS simulator lookup")
    parser.add_argument("--android-host", default="predator", help="Remote host for adb devices lookup")
    parser.add_argument("--execute", action="store_true", help="Actually execute four-platform dual-pass drivers")
    parser.add_argument("--web-dir", default="", help="Optional path to Web project dir or built dist dir")
    parser.add_argument("--ios-udid", default="", help="Optional explicit booted iOS/iPadOS simulator UDID")
    parser.add_argument("--ios-app", default="", help="Optional path to iOS simulator Pebble.app bundle")
    parser.add_argument("--macos-app", default="", help="Optional path to macOS Pebble.app bundle (default: bin/Pebble.app)")
    parser.add_argument("--android-serial", default="", help="Optional explicit adb device serial")
    parser.add_argument(
        "--android-pkg",
        default=web_android_driver.DEFAULT_ANDROID_PACKAGE,
        help=f"Android applicationId for gfxinfo (default: {web_android_driver.DEFAULT_ANDROID_PACKAGE})",
    )
    parser.add_argument("--pebble-bin", default="", help="Optional path to pebble binary (default: bin/pebble)")
    parser.add_argument(
        "--network-profile",
        choices=chaos_proxy.VALID_NETWORK_PROFILES,
        default="none",
        help="Optional WAN chaos proxy profile: none|wan-relay|mobile-4g-stall|midstream-drop",
    )
    parser.add_argument("--dry-run", action="store_true", help="Emit pre-flight and dual-pass plan without launching apps")
    parser.add_argument("--run-id", default="", help="Optional explicit run identifier")
    parser.add_argument("--json", action="store_true", help="Emit machine-readable JSON output")
    return parser.parse_args(argv)


def _resolve_ios_udid(explicit_udid: str, preflight: dict[str, Any]) -> str:
    if explicit_udid.strip():
        return explicit_udid.strip()
    ios_info = preflight.get("ios") or {}
    booted = ((ios_info.get("details") or {}).get("booted") or [])
    if booted and isinstance(booted[0], dict):
        return str(booted[0].get("udid") or "").strip()
    return ""


def finalize_streamlab_report(
    run_dir: Path,
    result: dict[str, Any],
    *,
    apple_execution: dict[str, dict[str, Any]] | None = None,
    platform_execution: dict[str, dict[str, Any]] | None = None,
) -> dict[str, Any]:
    """Aggregate pass1_perf telemetry JSONL and pass2_visual collages into perf_gate.json, timeline.html, and summary.json."""
    perf_dir = run_dir / "pass1_perf"
    telemetry_dir = perf_dir / "telemetry"
    visual_dir = run_dir / "pass2_visual"
    perf_dir.mkdir(parents=True, exist_ok=True)
    visual_dir.mkdir(parents=True, exist_ok=True)

    thresholds = contracts.GateThresholds()
    platform_stats: dict[str, dict[str, Any]] = {}
    perf_gate_platforms: dict[str, dict[str, Any]] = {}
    frame_series: list[dict[str, Any]] = []
    handoffs: list[dict[str, Any]] = []
    platforms_table: list[dict[str, Any]] = []
    all_gate_passed = True

    if telemetry_dir.is_dir():
        for jsonl_file in sorted(telemetry_dir.glob("*.jsonl")):
            stem = jsonl_file.stem
            platform_name = stem.split("_", 1)[0].lower() if "_" in stem else stem.lower()
            stats = apple_driver.summarize_apple_telemetry(jsonl_file)
            platform_stats[stem] = stats

            frame_summary = contracts.FrameStatsSummary(
                frameCount=int(stats["frames"]),
                avgFps=float(stats["avgFps"]),
                p50FrameMs=float(stats["p50FrameMs"]),
                p95FrameMs=float(stats["p95FrameMs"]),
                p99FrameMs=float(stats["p99FrameMs"]),
                jankPct=float(stats["jankPct"]),
                maxHitchMs=float(stats["maxHitchMs"]),
                longTaskCount=int(stats["longTaskCount"]),
                maxLongTaskMs=float(stats["maxLongTaskMs"]),
                duplicateFrames=int(stats["duplicateFrames"]),
                blankAfterLiveFrames=int(stats["blankAfterLiveFrames"]),
                anchorDriftMaxPx=float(stats["anchorDriftMaxPx"]),
            )
            soft_trend = platform_name == "web"
            gate = contracts.evaluate_perf_gate(frame_summary, thresholds, soft_trend=soft_trend)
            if not gate["passed"]:
                all_gate_passed = False

            perf_gate_platforms[stem] = {
                "platform": platform_name,
                "telemetryFile": str(jsonl_file),
                "stats": stats,
                "gate": gate,
            }
            if stats["deltas"]:
                frame_series.append({
                    "platform": stem,
                    "deltas": stats["deltas"],
                })
            for ho in stats["handoffIndices"]:
                handoffs.append({
                    "frameIndex": ho["frameIndex"],
                    "label": f"{platform_name}:{ho['label']}",
                })
            platforms_table.append({
                "platform": stem,
                "status": "PASS" if gate["passed"] else "FAIL",
                "effectiveFps": stats["avgFps"],
                "p95FrameMs": stats["p95FrameMs"],
                "p99FrameMs": stats["p99FrameMs"],
                "jankPercent": stats["jankPct"],
                "maxHitchMs": stats["maxHitchMs"],
                "longTaskCount": stats["longTaskCount"],
                "maxLongTaskMs": stats["maxLongTaskMs"],
                "note": f"frames={stats['frames']} hitches>50ms={stats['hitchesGt50ms']} dup={stats['duplicateFrames']}",
            })

    # Add skipped/uncollected targets from execution results or preflight so the report stays comprehensive
    merged_exec: dict[str, dict[str, Any]] = {}
    if apple_execution:
        merged_exec.update(apple_execution)
    if platform_execution:
        merged_exec.update(platform_execution)

    represented = {p["platform"].split("_", 1)[0] for p in platforms_table}
    for t_name, t_res in merged_exec.items():
        if t_name in represented or not isinstance(t_res, dict):
            continue
        statuses = [str(v.get("status") or "") for v in t_res.values() if isinstance(v, dict)]
        reasons = [str(v.get("reason") or v.get("error") or "") for v in t_res.values() if isinstance(v, dict) and (v.get("reason") or v.get("error"))]
        if any(s == "FAIL" for s in statuses):
            st = "FAIL"
        elif any(s == "UNAVAILABLE" for s in statuses):
            st = "UNAVAILABLE"
        elif any(s == "SKIPPED" for s in statuses):
            st = "SKIPPED"
        else:
            st = statuses[0] if statuses else "SKIPPED"
        platforms_table.append({
            "platform": t_name,
            "status": st,
            "note": "; ".join(dict.fromkeys(reasons)),
        })
        represented.add(t_name)

    for t_name, pf in (result.get("preflight") or {}).items():
        if t_name not in represented:
            platforms_table.append({
                "platform": t_name,
                "status": str(pf.get("status") or "SKIPPED"),
                "note": str(pf.get("reason") or ""),
            })

    perf_gate_payload = {
        "schema": contracts.SCHEMA_VERSION,
        "runId": result.get("runId", ""),
        "generatedAt": datetime.now(timezone.utc).strftime("%Y-%m-%dT%H:%M:%SZ"),
        "networkProfile": result.get("networkProfile", "none"),
        "passed": all_gate_passed,
        "platforms": perf_gate_platforms,
    }
    proxy_stats = result.get("proxyStats")
    if proxy_stats:
        perf_gate_payload["proxyStats"] = proxy_stats
    perf_gate_path = perf_dir / "perf_gate.json"
    perf_gate_path.write_text(json.dumps(perf_gate_payload, indent=2, ensure_ascii=False) + "\n", encoding="utf-8")

    collages: list[dict[str, Any]] = []
    for png in sorted(visual_dir.glob("collage_*.png")):
        collages.append({"title": png.stem.replace("_", " "), "path": str(png)})

    burst_strips: list[dict[str, Any]] = []
    strip_dir = visual_dir / "burst_strips"
    if strip_dir.is_dir():
        for png in sorted(strip_dir.glob("*.png")):
            burst_strips.append({"title": png.stem, "path": str(png)})

    report_data = {
        "runId": result.get("runId", ""),
        "generatedAt": perf_gate_payload["generatedAt"],
        "platforms": platforms_table,
        "frameSeries": frame_series,
        "handoffs": handoffs,
        "burstStrips": burst_strips,
        "collages": collages,
        "scenarios": [],
    }
    timeline_path = report_mod.generate_timeline_html(report_data, run_dir / "timeline.html")

    result["perfGatePath"] = str(perf_gate_path)
    result["perfGatePassed"] = all_gate_passed
    result["timelinePath"] = str(timeline_path)
    result["platformStats"] = platform_stats
    if apple_execution is not None:
        result["appleExecution"] = apple_execution
    if platform_execution is not None:
        result["platformExecution"] = platform_execution

    exec_ok = True
    for t_res in merged_exec.values():
        if not isinstance(t_res, dict):
            continue
        for p_res in t_res.values():
            if not isinstance(p_res, dict):
                continue
            status_val = str(p_res.get("status") or "").upper()
            if status_val in ("SKIPPED", "UNAVAILABLE", "DRY_RUN"):
                continue
            if not p_res.get("ok", False):
                exec_ok = False
    result["ok"] = bool(result.get("ok", True) and all_gate_passed and exec_ok)

    summary_path = write_summary_report(run_dir, result)
    result["summaryPath"] = str(summary_path)
    return result


def execute_four_platform_passes(
    result: dict[str, Any],
    *,
    targets: list[str],
    cases: list[str],
    mode: str,
    macos_app: Path,
    ios_app: Path | None,
    ios_udid: str,
    pebble_bin: Path,
    web_dir: Path | None = None,
    android_host: str = "predator",
    android_serial: str = "",
    android_pkg: str = web_android_driver.DEFAULT_ANDROID_PACKAGE,
    network_profile: str = "none",
) -> dict[str, Any]:
    """Run real web, macOS, iOS Simulator, and Android dual-pass execution and finalize reports."""
    run_dir = Path(result["outDir"])
    telemetry_dir = run_dir / "pass1_perf" / "telemetry"
    visual_dir = run_dir / "pass2_visual"
    preflight = result.get("preflight") or {}
    run_id = str(result.get("runId") or "streamlab-run")
    apple_execution: dict[str, dict[str, Any]] = {}
    platform_execution: dict[str, dict[str, Any]] = {}

    if "web" in targets:
        web_res: dict[str, Any] = {}
        tel_file = telemetry_dir / "web_streamlab.jsonl"
        if mode in ("dual", "perf"):
            web_res["perf"] = web_android_driver.run_web_pass(
                "perf",
                telemetry_dir,
                tel_file,
                cases=cases,
                web_dir=web_dir,
                pebble_bin=pebble_bin,
                run_id=run_id,
            )
        if mode in ("dual", "visual"):
            web_res["visual_burst"] = web_android_driver.run_web_pass(
                "visual_burst",
                visual_dir,
                cases=cases,
                web_dir=web_dir,
                pebble_bin=pebble_bin,
                run_id=run_id,
            )
        platform_execution["web"] = web_res

    if "macos" in targets and (preflight.get("macos") or {}).get("status") == "READY" or (
        "macos" in targets and macos_app.is_dir() and pebble_bin.is_file()
    ):
        mac_res: dict[str, Any] = {}
        tel_file = telemetry_dir / "macos_roundtrip.jsonl"
        if mode in ("dual", "perf"):
            mac_res["perf"] = apple_driver.run_macos_pass(
                "perf",
                macos_app,
                pebble_bin,
                telemetry_dir,
                tel_file,
                network_profile=network_profile,
            )
            if mac_res["perf"].get("proxyStats"):
                result.setdefault("proxyStats", {})["macos_perf"] = mac_res["perf"]["proxyStats"]
        if mode in ("dual", "visual"):
            mac_res["visual_burst"] = apple_driver.run_macos_pass(
                "visual_burst",
                macos_app,
                pebble_bin,
                visual_dir,
                network_profile=network_profile,
            )
            if mac_res["visual_burst"].get("proxyStats"):
                result.setdefault("proxyStats", {})["macos_visual_burst"] = mac_res["visual_burst"]["proxyStats"]
        apple_execution["macos"] = mac_res
        platform_execution["macos"] = mac_res

    resolved_udid = _resolve_ios_udid(ios_udid, preflight)
    if "ios" in targets and resolved_udid and pebble_bin.is_file():
        ios_res: dict[str, Any] = {}
        tel_file = telemetry_dir / "ios_streamlab.jsonl"
        if mode in ("dual", "perf"):
            ios_res["perf"] = apple_driver.run_ios_sim_pass(
                "perf",
                resolved_udid,
                ios_app,
                pebble_bin,
                telemetry_dir,
                tel_file,
                cases=cases,
            )
        if mode in ("dual", "visual"):
            ios_res["visual_burst"] = apple_driver.run_ios_sim_pass(
                "visual_burst",
                resolved_udid,
                ios_app,
                pebble_bin,
                visual_dir,
                cases=cases,
            )
        apple_execution["ios"] = ios_res
        platform_execution["ios"] = ios_res

    if "android" in targets:
        android_res: dict[str, Any] = {}
        tel_file = telemetry_dir / "android_streamlab.jsonl"
        if mode in ("dual", "perf"):
            android_res["perf"] = web_android_driver.run_android_pass(
                "perf",
                telemetry_dir,
                tel_file,
                cases=cases,
                android_host=android_host,
                android_serial=android_serial,
                android_pkg=android_pkg,
                pebble_bin=pebble_bin,
                run_id=run_id,
            )
        if mode in ("dual", "visual"):
            android_res["visual_burst"] = web_android_driver.run_android_pass(
                "visual_burst",
                visual_dir,
                cases=cases,
                android_host=android_host,
                android_serial=android_serial,
                android_pkg=android_pkg,
                pebble_bin=pebble_bin,
                run_id=run_id,
            )
        platform_execution["android"] = android_res

    return finalize_streamlab_report(
        run_dir,
        result,
        apple_execution=apple_execution,
        platform_execution=platform_execution,
    )


def execute_apple_passes(
    result: dict[str, Any],
    *,
    targets: list[str],
    cases: list[str],
    mode: str,
    macos_app: Path,
    ios_app: Path | None,
    ios_udid: str,
    pebble_bin: Path,
) -> dict[str, Any]:
    """Backward-compatible wrapper for macOS and iOS Simulator dual-pass execution."""
    return execute_four_platform_passes(
        result,
        targets=[t for t in targets if t in ("macos", "ios")],
        cases=cases,
        mode=mode,
        macos_app=macos_app,
        ios_app=ios_app,
        ios_udid=ios_udid,
        pebble_bin=pebble_bin,
    )


def main(argv: list[str] | None = None) -> int:
    args = parse_args(argv)
    if args.self_test:
        result = run_self_test(out_dir=Path(args.out_dir))
    else:
        targets = [t.strip() for t in args.targets.split(",") if t.strip()]
        cases = [c.strip() for c in args.cases.split(",") if c.strip()]
        result = run_streamlab(
            targets=targets,
            cases=cases,
            out_dir=Path(args.out_dir),
            mode=args.mode,
            hub_host=args.hub_host,
            ios_host=args.ios_host,
            android_host=args.android_host,
            macos_app=args.macos_app or None,
            dry_run=args.dry_run,
            run_id=args.run_id or None,
        )
        result["networkProfile"] = args.network_profile
        if args.execute and not args.dry_run:
            macos_app = Path(args.macos_app) if args.macos_app else (REPO_ROOT / "bin" / "Pebble.app")
            ios_app = Path(args.ios_app) if args.ios_app else None
            web_dir = Path(args.web_dir) if args.web_dir else None
            pebble_bin = Path(args.pebble_bin) if args.pebble_bin else (REPO_ROOT / "bin" / "pebble")
            result = execute_four_platform_passes(
                result,
                targets=[t.lower() for t in targets],
                cases=[c.upper() for c in cases],
                mode=args.mode,
                macos_app=macos_app,
                ios_app=ios_app,
                ios_udid=args.ios_udid,
                pebble_bin=pebble_bin,
                web_dir=web_dir,
                android_host=args.android_host,
                android_serial=args.android_serial,
                android_pkg=args.android_pkg,
                network_profile=args.network_profile,
            )

    if args.json:
        print(json.dumps(result, indent=2, ensure_ascii=False))
    else:
        status = "PASS" if result.get("ok") else "FAIL"
        print(f"[streamlab] {status} mode={result.get('mode', args.mode)} summary={result.get('summaryPath', '')}")
        if "checks" in result:
            for chk in result["checks"]:
                mark = "OK" if chk["ok"] else "FAIL"
                print(f"  - [{mark}] {chk['name']}")
        else:
            for target, info in (result.get("preflight") or {}).items():
                print(f"  - {target}: {info.get('status')} ({info.get('reason') or info.get('host')})")

    return 0 if result.get("ok") else 1


if __name__ == "__main__":
    raise SystemExit(main())
