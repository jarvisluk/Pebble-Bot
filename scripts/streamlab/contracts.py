"""Shared telemetry contracts, frame statistics, and gate evaluation for StreamLab."""

from __future__ import annotations

import json
import math
from dataclasses import asdict, dataclass, field
from pathlib import Path
from typing import Any, Mapping, Sequence

SCHEMA_VERSION = "pebble.streamlab.v1"

DEFAULT_FORBIDDEN_PATTERNS: tuple[str, ...] = (
    "NO_REPLY",
    "[Task completed:",
    "[Coordinator action:",
    "undefined",
    "[object Object]",
)

VALID_PLATFORMS: tuple[str, ...] = ("web", "macos", "ios", "ipad", "android")
VALID_KINDS: tuple[str, ...] = ("frame", "longtask", "handoff", "anchor", "error")

REQUIRED_FIELDS: tuple[str, ...] = (
    "schema",
    "platform",
    "scenario",
    "runId",
    "tsMonoMs",
    "kind",
    "frameDeltaMs",
    "liveChars",
    "liveCharGain",
    "liveBubbleHeightPx",
    "anchorId",
    "anchorTopPx",
    "anchorDriftPx",
    "duplicate",
    "blankAfterLive",
    "longTaskMs",
    "meta",
)


def _is_number(value: Any) -> bool:
    return isinstance(value, (int, float)) and not isinstance(value, bool) and math.isfinite(float(value))


def _percentile(sorted_values: Sequence[float], pct: float) -> float:
    if not sorted_values:
        return 0.0
    if len(sorted_values) == 1:
        return float(sorted_values[0])
    rank = (len(sorted_values) - 1) * (pct / 100.0)
    low = math.floor(rank)
    high = math.ceil(rank)
    if low == high:
        return float(sorted_values[low])
    weight = rank - low
    return float(sorted_values[low] * (1.0 - weight) + sorted_values[high] * weight)


@dataclass(frozen=True)
class TelemetryEvent:
    schema: str
    platform: str
    scenario: str
    runId: str
    tsMonoMs: float
    kind: str
    frameDeltaMs: float = 0.0
    liveChars: int = 0
    liveCharGain: int = 0
    liveBubbleHeightPx: float = 0.0
    anchorId: str = ""
    anchorTopPx: float = 0.0
    anchorDriftPx: float = 0.0
    duplicate: bool = False
    blankAfterLive: bool = False
    longTaskMs: float = 0.0
    meta: dict[str, Any] = field(default_factory=dict)

    def to_dict(self) -> dict[str, Any]:
        return asdict(self)

    @classmethod
    def from_dict(cls, record: Mapping[str, Any]) -> "TelemetryEvent":
        ok, errors = validate_telemetry_record(record)
        if not ok:
            raise ValueError(f"invalid telemetry record: {'; '.join(errors)}")
        return cls(
            schema=str(record["schema"]),
            platform=str(record["platform"]),
            scenario=str(record["scenario"]),
            runId=str(record["runId"]),
            tsMonoMs=float(record["tsMonoMs"]),
            kind=str(record["kind"]),
            frameDeltaMs=float(record["frameDeltaMs"]),
            liveChars=int(record["liveChars"]),
            liveCharGain=int(record["liveCharGain"]),
            liveBubbleHeightPx=float(record["liveBubbleHeightPx"]),
            anchorId=str(record["anchorId"]),
            anchorTopPx=float(record["anchorTopPx"]),
            anchorDriftPx=float(record["anchorDriftPx"]),
            duplicate=bool(record["duplicate"]),
            blankAfterLive=bool(record["blankAfterLive"]),
            longTaskMs=float(record["longTaskMs"]),
            meta=dict(record["meta"]),
        )


@dataclass(frozen=True)
class FrameStatsSummary:
    frameCount: int
    avgFps: float
    p50FrameMs: float
    p95FrameMs: float
    p99FrameMs: float
    jankPct: float
    maxHitchMs: float
    longTaskCount: int
    maxLongTaskMs: float
    duplicateFrames: int
    blankAfterLiveFrames: int
    anchorDriftMaxPx: float

    def to_dict(self) -> dict[str, Any]:
        return asdict(self)


@dataclass(frozen=True)
class GateThresholds:
    minAvgFps: float = 50.0
    maxP95FrameMs: float = 24.0
    maxP99FrameMs: float = 40.0
    maxJankPct: float = 5.0
    maxHitchMs: float = 120.0
    maxLongTaskCount: int = 2
    maxLongTaskMs: float = 120.0
    maxDuplicateFrames: int = 0
    maxBlankAfterLiveFrames: int = 0
    maxAnchorDriftPx: float = 6.0
    jankFrameThresholdMs: float = 25.0


@dataclass(frozen=True)
class ScenarioSpec:
    id: str
    title: str
    description: str
    acp_scenario: str
    requires_hub_api: bool = False
    requires_fault_proxy: bool = False
    platforms: tuple[str, ...] = VALID_PLATFORMS
    forbidden_patterns: tuple[str, ...] = DEFAULT_FORBIDDEN_PATTERNS
    tags: tuple[str, ...] = ()
    notes: str = ""

    def to_dict(self) -> dict[str, Any]:
        return asdict(self)


def validate_telemetry_record(record: Mapping[str, Any]) -> tuple[bool, list[str]]:
    errors: list[str] = []
    if not isinstance(record, Mapping):
        return False, ["record must be a JSON object"]

    for key in REQUIRED_FIELDS:
        if key not in record:
            errors.append(f"missing required field: {key}")

    if "schema" in record and record["schema"] != SCHEMA_VERSION:
        errors.append(f"schema must be {SCHEMA_VERSION!r}, got {record['schema']!r}")
    if "platform" in record and record["platform"] not in VALID_PLATFORMS:
        errors.append(f"platform must be one of {VALID_PLATFORMS}, got {record['platform']!r}")
    if "kind" in record and record["kind"] not in VALID_KINDS:
        errors.append(f"kind must be one of {VALID_KINDS}, got {record['kind']!r}")
    if "scenario" in record and (not isinstance(record["scenario"], str) or not record["scenario"].strip()):
        errors.append("scenario must be a non-empty string")
    if "runId" in record and (not isinstance(record["runId"], str) or not record["runId"].strip()):
        errors.append("runId must be a non-empty string")
    if "anchorId" in record and not isinstance(record["anchorId"], str):
        errors.append("anchorId must be a string")

    for num_field in (
        "tsMonoMs",
        "frameDeltaMs",
        "liveBubbleHeightPx",
        "anchorTopPx",
        "anchorDriftPx",
        "longTaskMs",
    ):
        if num_field in record and not _is_number(record[num_field]):
            errors.append(f"{num_field} must be a finite number")

    for int_field in ("liveChars", "liveCharGain"):
        val = record.get(int_field)
        if int_field in record and (isinstance(val, bool) or not isinstance(val, int)):
            errors.append(f"{int_field} must be an integer")

    for bool_field in ("duplicate", "blankAfterLive"):
        if bool_field in record and not isinstance(record[bool_field], bool):
            errors.append(f"{bool_field} must be a boolean")

    if "meta" in record and not isinstance(record["meta"], Mapping):
        errors.append("meta must be an object")

    return len(errors) == 0, errors


def load_telemetry_jsonl(path: str | Path, strict: bool = True) -> list[TelemetryEvent]:
    file_path = Path(path)
    events: list[TelemetryEvent] = []
    with file_path.open("r", encoding="utf-8") as handle:
        for line_no, raw_line in enumerate(handle, start=1):
            line = raw_line.strip()
            if not line:
                continue
            try:
                data = json.loads(line)
            except json.JSONDecodeError as exc:
                if strict:
                    raise ValueError(f"{file_path}:{line_no}: invalid JSON: {exc}") from exc
                continue
            if not isinstance(data, Mapping):
                if strict:
                    raise ValueError(f"{file_path}:{line_no}: record must be a JSON object")
                continue
            ok, errors = validate_telemetry_record(data)
            if not ok:
                if strict:
                    raise ValueError(f"{file_path}:{line_no}: {'; '.join(errors)}")
                continue
            events.append(TelemetryEvent.from_dict(data))
    return events


def summarize_frame_stats(
    events: Sequence[TelemetryEvent],
    jank_frame_threshold_ms: float = 25.0,
) -> FrameStatsSummary:
    frame_deltas = sorted(
        float(ev.frameDeltaMs)
        for ev in events
        if ev.kind == "frame" and ev.frameDeltaMs > 0.0
    )
    frame_count = len(frame_deltas)
    if frame_count > 0:
        total_ms = sum(frame_deltas)
        avg_fps = (frame_count * 1000.0) / total_ms if total_ms > 0.0 else 0.0
        p50 = _percentile(frame_deltas, 50.0)
        p95 = _percentile(frame_deltas, 95.0)
        p99 = _percentile(frame_deltas, 99.0)
        jank_count = sum(1 for d in frame_deltas if d > jank_frame_threshold_ms)
        jank_pct = (jank_count * 100.0) / frame_count
        max_hitch = frame_deltas[-1]
    else:
        avg_fps = 0.0
        p50 = 0.0
        p95 = 0.0
        p99 = 0.0
        jank_pct = 0.0
        max_hitch = 0.0

    long_tasks = [float(ev.longTaskMs) for ev in events if ev.kind == "longtask" or ev.longTaskMs > 0.0]
    long_task_count = len(long_tasks)
    max_long_task_ms = max(long_tasks) if long_tasks else 0.0

    duplicate_frames = sum(1 for ev in events if ev.duplicate)
    blank_after_live_frames = sum(1 for ev in events if ev.blankAfterLive)
    anchor_drift_max_px = max((abs(float(ev.anchorDriftPx)) for ev in events), default=0.0)

    return FrameStatsSummary(
        frameCount=frame_count,
        avgFps=round(avg_fps, 2),
        p50FrameMs=round(p50, 2),
        p95FrameMs=round(p95, 2),
        p99FrameMs=round(p99, 2),
        jankPct=round(jank_pct, 2),
        maxHitchMs=round(max_hitch, 2),
        longTaskCount=long_task_count,
        maxLongTaskMs=round(max_long_task_ms, 2),
        duplicateFrames=duplicate_frames,
        blankAfterLiveFrames=blank_after_live_frames,
        anchorDriftMaxPx=round(anchor_drift_max_px, 2),
    )


def evaluate_perf_gate(
    summary: FrameStatsSummary,
    thresholds: GateThresholds,
    soft_trend: bool = False,
) -> dict[str, Any]:
    hard_violations: list[str] = []
    perf_issues: list[str] = []

    if summary.duplicateFrames > thresholds.maxDuplicateFrames:
        hard_violations.append(
            f"duplicateFrames={summary.duplicateFrames} > {thresholds.maxDuplicateFrames}"
        )
    if summary.blankAfterLiveFrames > thresholds.maxBlankAfterLiveFrames:
        hard_violations.append(
            f"blankAfterLiveFrames={summary.blankAfterLiveFrames} > {thresholds.maxBlankAfterLiveFrames}"
        )
    if summary.anchorDriftMaxPx > thresholds.maxAnchorDriftPx:
        hard_violations.append(
            f"anchorDriftMaxPx={summary.anchorDriftMaxPx} > {thresholds.maxAnchorDriftPx}"
        )

    if summary.frameCount <= 0:
        perf_issues.append("frames=0 (no telemetry frames captured)")
    if summary.frameCount > 0 and summary.avgFps < thresholds.minAvgFps:
        perf_issues.append(f"avgFps={summary.avgFps} < {thresholds.minAvgFps}")
    if summary.p95FrameMs > thresholds.maxP95FrameMs:
        perf_issues.append(f"p95FrameMs={summary.p95FrameMs} > {thresholds.maxP95FrameMs}")
    if summary.p99FrameMs > thresholds.maxP99FrameMs:
        perf_issues.append(f"p99FrameMs={summary.p99FrameMs} > {thresholds.maxP99FrameMs}")
    if summary.jankPct > thresholds.maxJankPct:
        perf_issues.append(f"jankPct={summary.jankPct} > {thresholds.maxJankPct}")
    if summary.maxHitchMs > thresholds.maxHitchMs:
        perf_issues.append(f"maxHitchMs={summary.maxHitchMs} > {thresholds.maxHitchMs}")
    if summary.longTaskCount > thresholds.maxLongTaskCount:
        perf_issues.append(f"longTaskCount={summary.longTaskCount} > {thresholds.maxLongTaskCount}")
    if summary.maxLongTaskMs > thresholds.maxLongTaskMs:
        perf_issues.append(f"maxLongTaskMs={summary.maxLongTaskMs} > {thresholds.maxLongTaskMs}")

    if soft_trend:
        violations = hard_violations
        warnings = perf_issues
        mode = "soft_trend"
    else:
        violations = hard_violations + perf_issues
        warnings = []
        mode = "strict"

    return {
        "passed": len(violations) == 0,
        "mode": mode,
        "violations": violations,
        "warnings": warnings,
    }
