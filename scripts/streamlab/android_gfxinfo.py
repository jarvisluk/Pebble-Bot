#!/usr/bin/env python3
"""Parse Android `dumpsys gfxinfo <pkg> framestats` output into Pebble StreamLab v1 JSONL.

Compatible with Android 11–16 `---PROFILEDATA---` CSV layouts by resolving
`Flags`, `IntendedVsync`, and `FrameCompleted` from the header line.
"""

from __future__ import annotations

import argparse
import json
import math
import shlex
import subprocess
from dataclasses import dataclass
from pathlib import Path
from typing import Any, Callable, Iterable

SCHEMA_VERSION = "pebble.streamlab.v1"
PLATFORM = "android"
DEFAULT_PACKAGE = "ai.pebble.android"
DEFAULT_JANK_THRESHOLD_MS = 16.67
MAX_VALID_FRAME_DELTA_MS = 10_000.0

PROFILEDATA_MARKER = "---PROFILEDATA---"


def _percentile(sorted_values: list[float], pct: float) -> float:
    """Compute linear-interpolated percentile in [0, 100] from a sorted list."""
    if not sorted_values:
        return 0.0
    if len(sorted_values) == 1:
        return sorted_values[0]
    rank = (pct / 100.0) * (len(sorted_values) - 1)
    low = math.floor(rank)
    high = math.ceil(rank)
    if low == high:
        return sorted_values[low]
    weight = rank - low
    return sorted_values[low] * (1.0 - weight) + sorted_values[high] * weight


def parse_framestats(raw_output: str) -> list[dict[str, Any]]:
    """Parse all `---PROFILEDATA---` sections from `dumpsys gfxinfo <pkg> framestats`.

    Filters out invalid/paused/sentinel frames where:
      - `Flags != 0`
      - `IntendedVsync <= 0` or `FrameCompleted <= 0` or `FrameCompleted <= IntendedVsync`
      - computed `frameDeltaMs <= 0` or `frameDeltaMs > MAX_VALID_FRAME_DELTA_MS`
        (e.g. `INT64_MAX` or uninitialized software-clock sentinels)
      - required numeric columns are missing or non-integer

    Returns a list of dicts containing:
      - `flags`: int
      - `intendedVsyncNs`: int
      - `frameCompletedNs`: int
      - `frameDeltaMs`: float
    """
    frames: list[dict[str, Any]] = []
    lines = raw_output.splitlines()
    in_profile_data = False
    col_indices: dict[str, int] | None = None

    for raw_line in lines:
        line = raw_line.strip()
        if line == PROFILEDATA_MARKER:
            in_profile_data = not in_profile_data
            col_indices = None
            continue
        if not in_profile_data or not line:
            continue

        parts = [part.strip() for part in line.rstrip(",").split(",")]
        if col_indices is None:
            # First non-empty line after marker is the CSV header row.
            header_map = {name: idx for idx, name in enumerate(parts)}
            if {"Flags", "IntendedVsync", "FrameCompleted"}.issubset(header_map):
                col_indices = header_map
                continue
            # Fallback if a dump omits header names (Android 11+ standard order).
            if len(parts) >= 14 and parts[0].lstrip("-").isdigit():
                col_indices = {
                    "Flags": 0,
                    "IntendedVsync": 1,
                    "FrameCompleted": 13,
                }
            else:
                continue

        flags_idx = col_indices["Flags"]
        intended_idx = col_indices["IntendedVsync"]
        completed_idx = col_indices["FrameCompleted"]
        max_idx = max(flags_idx, intended_idx, completed_idx)
        if len(parts) <= max_idx:
            continue

        try:
            flags = int(parts[flags_idx])
            intended_ns = int(parts[intended_idx])
            completed_ns = int(parts[completed_idx])
        except ValueError:
            continue

        if flags != 0:
            continue
        if intended_ns <= 0 or completed_ns <= 0 or completed_ns <= intended_ns:
            continue

        delta_ms = (completed_ns - intended_ns) / 1_000_000.0
        if delta_ms <= 0.0 or delta_ms > MAX_VALID_FRAME_DELTA_MS:
            continue
        frames.append(
            {
                "flags": flags,
                "intendedVsyncNs": intended_ns,
                "frameCompletedNs": completed_ns,
                "frameDeltaMs": delta_ms,
            }
        )

    return frames


parse_gfxinfo_framestats = parse_framestats


def summarize_frames(
    frames: Iterable[dict[str, Any]],
    jank_threshold_ms: float = DEFAULT_JANK_THRESHOLD_MS,
) -> dict[str, Any]:
    """Compute aggregate frame timing statistics."""
    deltas = sorted(float(f["frameDeltaMs"]) for f in frames)
    count = len(deltas)
    if count == 0:
        return {
            "frameCount": 0,
            "avgFps": 0.0,
            "p50FrameMs": 0.0,
            "p95FrameMs": 0.0,
            "p99FrameMs": 0.0,
            "jankPct": 0.0,
            "maxHitchMs": 0.0,
        }

    avg_ms = sum(deltas) / count
    avg_fps = (1000.0 / avg_ms) if avg_ms > 0 else 0.0
    jank_count = sum(1 for d in deltas if d > jank_threshold_ms)

    return {
        "frameCount": count,
        "avgFps": round(avg_fps, 2),
        "p50FrameMs": round(_percentile(deltas, 50.0), 3),
        "p95FrameMs": round(_percentile(deltas, 95.0), 3),
        "p99FrameMs": round(_percentile(deltas, 99.0), 3),
        "jankPct": round((jank_count / count) * 100.0, 2),
        "maxHitchMs": round(deltas[-1], 3),
    }


def frames_to_jsonl_records(
    frames: list[dict[str, Any]],
    *,
    scenario: str,
    run_id: str,
    jank_threshold_ms: float = DEFAULT_JANK_THRESHOLD_MS,
    meta: dict[str, Any] | None = None,
) -> list[dict[str, Any]]:
    """Convert parsed frames into `pebble.streamlab.v1` JSONL event records."""
    if not frames:
        return []
    origin_ns = int(frames[0]["intendedVsyncNs"])
    base_meta = dict(meta) if meta else {}
    records: list[dict[str, Any]] = []
    for frame in frames:
        ts_mono_ms = max(0.0, (int(frame["intendedVsyncNs"]) - origin_ns) / 1_000_000.0)
        delta_ms = float(frame["frameDeltaMs"])
        records.append(
            {
                "schema": SCHEMA_VERSION,
                "platform": PLATFORM,
                "scenario": scenario,
                "runId": run_id,
                "tsMonoMs": round(ts_mono_ms, 3),
                "kind": "frame",
                "frameDeltaMs": round(delta_ms, 3),
                "liveChars": 0,
                "liveCharGain": 0,
                "liveBubbleHeightPx": 0,
                "anchorId": "",
                "anchorTopPx": 0,
                "anchorDriftPx": 0,
                "duplicate": False,
                "blankAfterLive": False,
                "longTaskMs": round(delta_ms, 3) if delta_ms > jank_threshold_ms else 0,
                "meta": dict(base_meta),
            }
        )
    return records


def write_jsonl(records: Iterable[dict[str, Any]], path: str | Path) -> Path:
    """Write event records to a UTF-8 JSONL file."""
    out_path = Path(path)
    out_path.parent.mkdir(parents=True, exist_ok=True)
    with out_path.open("w", encoding="utf-8") as fh:
        for record in records:
            fh.write(json.dumps(record, ensure_ascii=False, separators=(",", ":")) + "\n")
    return out_path


CommandRunner = Callable[[list[str], bool], subprocess.CompletedProcess[Any]]


def _default_runner(cmd: list[str], binary: bool = False) -> subprocess.CompletedProcess[Any]:
    return subprocess.run(
        cmd,
        check=True,
        capture_output=True,
        text=not binary,
    )


@dataclass
class AndroidGfxInfoCollector:
    """Thin wrapper around local or SSH-forwarded `adb` for gfxinfo profiling."""

    package: str = DEFAULT_PACKAGE
    serial: str | None = None
    ssh_host: str | None = None
    adb_bin: str = "adb"
    runner: CommandRunner = _default_runner

    def _build_cmd(self, *adb_args: str) -> list[str]:
        inner = [self.adb_bin]
        if self.serial:
            inner.extend(["-s", self.serial])
        inner.extend(adb_args)
        if self.ssh_host:
            return ["ssh", self.ssh_host, shlex.join(inner)]
        return inner

    def _run_text(self, *adb_args: str) -> str:
        res = self.runner(self._build_cmd(*adb_args), False)
        return res.stdout if isinstance(res.stdout, str) else res.stdout.decode("utf-8", errors="replace")

    def _run_bytes(self, *adb_args: str) -> bytes:
        res = self.runner(self._build_cmd(*adb_args), True)
        if isinstance(res.stdout, (bytes, bytearray)):
            return bytes(res.stdout)
        return str(res.stdout).encode("utf-8")

    def list_devices(self) -> list[dict[str, str]]:
        """Return connected adb devices from `adb devices -l`."""
        output = self._run_text("devices", "-l")
        devices: list[dict[str, str]] = []
        for raw_line in output.splitlines():
            line = raw_line.strip()
            if not line or line.startswith("List of devices"):
                continue
            parts = line.split()
            if len(parts) < 2:
                continue
            entry: dict[str, str] = {"serial": parts[0], "state": parts[1]}
            for token in parts[2:]:
                if ":" in token:
                    k, v = token.split(":", 1)
                    entry[k] = v
            devices.append(entry)
        return devices

    def reset(self) -> None:
        """Reset accumulated gfxinfo frame stats for the target package."""
        self._run_text("shell", "dumpsys", "gfxinfo", self.package, "reset")

    def collect(
        self,
        *,
        scenario: str,
        run_id: str,
        jank_threshold_ms: float = DEFAULT_JANK_THRESHOLD_MS,
        meta: dict[str, Any] | None = None,
    ) -> tuple[list[dict[str, Any]], dict[str, Any]]:
        """Collect framestats, convert to `pebble.streamlab.v1` records, and summarize."""
        raw = self._run_text("shell", "dumpsys", "gfxinfo", self.package, "framestats")
        frames = parse_framestats(raw)
        records = frames_to_jsonl_records(
            frames,
            scenario=scenario,
            run_id=run_id,
            jank_threshold_ms=jank_threshold_ms,
            meta=meta,
        )
        summary = summarize_frames(frames, jank_threshold_ms=jank_threshold_ms)
        return records, summary

    def reverse_port(self, device_port: int, host_port: int | None = None) -> None:
        """Forward `tcp:<device_port>` on the device back to `tcp:<host_port>` on host."""
        target_port = device_port if host_port is None else host_port
        self._run_text("reverse", f"tcp:{device_port}", f"tcp:{target_port}")

    def screencap(self, output_path: str | Path) -> Path:
        """Capture device screenshot PNG via `adb exec-out screencap -p`."""
        data = self._run_bytes("exec-out", "screencap", "-p")
        out_path = Path(output_path)
        out_path.parent.mkdir(parents=True, exist_ok=True)
        out_path.write_bytes(data)
        return out_path


def _main() -> int:
    parser = argparse.ArgumentParser(description="Parse Android dumpsys gfxinfo framestats.")
    parser.add_argument("--input", help="Path to saved dumpsys gfxinfo framestats output.")
    parser.add_argument("--output-jsonl", help="Path to write pebble.streamlab.v1 JSONL records.")
    parser.add_argument("--package", default=DEFAULT_PACKAGE)
    parser.add_argument("--serial", default=None)
    parser.add_argument("--ssh-host", default=None)
    parser.add_argument("--scenario", default="manual")
    parser.add_argument("--run-id", default="run-0")
    args = parser.parse_args()

    if args.input:
        raw = Path(args.input).read_text(encoding="utf-8", errors="replace")
        frames = parse_framestats(raw)
        records = frames_to_jsonl_records(frames, scenario=args.scenario, run_id=args.run_id)
        summary = summarize_frames(frames)
    else:
        collector = AndroidGfxInfoCollector(
            package=args.package,
            serial=args.serial,
            ssh_host=args.ssh_host,
        )
        records, summary = collector.collect(scenario=args.scenario, run_id=args.run_id)

    if args.output_jsonl:
        write_jsonl(records, args.output_jsonl)

    print(json.dumps(summary, ensure_ascii=False))
    return 0


if __name__ == "__main__":
    raise SystemExit(_main())
