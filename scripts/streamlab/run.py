#!/usr/bin/env python3
"""CLI entrypoint for Pebble StreamLab (dual-pass four-platform streaming verification)."""
from __future__ import annotations

import argparse
import json
from pathlib import Path
import sys

STREAMLAB_DIR = Path(__file__).resolve().parent
if str(STREAMLAB_DIR) not in sys.path:
    sys.path.insert(0, str(STREAMLAB_DIR))

from orchestrator import (  # noqa: E402
    DEFAULT_CASES,
    DEFAULT_OUT_ROOT,
    VALID_HUB_HOSTS,
    VALID_MODES,
    VALID_TARGETS,
    run_self_test,
    run_streamlab,
)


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
    parser.add_argument("--dry-run", action="store_true", help="Emit pre-flight and dual-pass plan without launching apps")
    parser.add_argument("--run-id", default="", help="Optional explicit run identifier")
    parser.add_argument("--json", action="store_true", help="Emit machine-readable JSON output")
    return parser.parse_args(argv)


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
            dry_run=args.dry_run,
            run_id=args.run_id or None,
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
