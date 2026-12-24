#!/usr/bin/env python3
"""Visual & structural assertions and offline interactive timeline HTML report for StreamLab."""
from __future__ import annotations

import argparse
import html
import json
import os
import re
from pathlib import Path
from typing import Any, Iterable

DEFAULT_FORBIDDEN_PATTERNS: tuple[str, ...] = (
    "NO_REPLY",
    "[Task completed:",
    "[Coordinator action:",
    r"\bundefined\b",
    "[object Object]",
)

_LITERAL_META_RE = re.compile(r"^[a-zA-Z0-9_\s\[\]:\-.,/()+]+$")


def _compile_pattern(pattern: str | re.Pattern[str]) -> tuple[str, re.Pattern[str]]:
    if isinstance(pattern, re.Pattern):
        return pattern.pattern, pattern
    if pattern.startswith(r"\b") or pattern.endswith(r"\b"):
        return pattern, re.compile(pattern)
    if _LITERAL_META_RE.match(pattern):
        return pattern, re.compile(re.escape(pattern))
    return pattern, re.compile(pattern)


def check_forbidden_copy(
    texts: Iterable[str | dict[str, Any]],
    patterns: Iterable[str | re.Pattern[str]] | None = None,
) -> dict[str, Any]:
    """Scan texts for leaked internal tokens or broken JS serialization strings."""
    raw_patterns = list(patterns) if patterns is not None else list(DEFAULT_FORBIDDEN_PATTERNS)
    compiled = [_compile_pattern(p) for p in raw_patterns]

    hits: list[dict[str, Any]] = []
    checked = 0
    for idx, item in enumerate(texts):
        checked += 1
        if isinstance(item, dict):
            text = str(item.get("text", "") or "")
            item_id = str(item.get("id", f"item-{idx}"))
        else:
            text = str(item or "")
            item_id = f"item-{idx}"
        if not text:
            continue
        for pat_label, regex in compiled:
            for m in regex.finditer(text):
                start = max(0, m.start() - 24)
                end = min(len(text), m.end() + 24)
                hits.append({
                    "index": idx,
                    "id": item_id,
                    "pattern": pat_label,
                    "match": m.group(0),
                    "excerpt": text[start:end],
                })
    return {
        "passed": len(hits) == 0,
        "hitCount": len(hits),
        "checkedCount": checked,
        "hits": hits,
    }


def check_empty_bubbles(
    bubbles: Iterable[str | dict[str, Any]],
    blank_after_live_frames: int = 0,
) -> dict[str, Any]:
    """Detect empty/whitespace-only message bubbles and blank frames after live prose."""
    empty_bubbles: list[dict[str, Any]] = []
    checked = 0
    for idx, item in enumerate(bubbles):
        checked += 1
        if isinstance(item, dict):
            text = str(item.get("text", "") if item.get("text") is not None else "")
            bubble_id = str(item.get("id", f"bubble-{idx}"))
            role = str(item.get("role", ""))
        else:
            text = str(item if item is not None else "")
            bubble_id = f"bubble-{idx}"
            role = ""
        if not text.strip():
            empty_bubbles.append({
                "index": idx,
                "id": bubble_id,
                "role": role,
                "reason": "empty_or_whitespace_body",
            })

    blank_frames = max(0, int(blank_after_live_frames))
    passed = len(empty_bubbles) == 0 and blank_frames == 0
    return {
        "passed": passed,
        "emptyCount": len(empty_bubbles),
        "blankAfterLiveFrames": blank_frames,
        "checkedCount": checked,
        "emptyBubbles": empty_bubbles,
    }


def check_card_y_anchor(
    pre_card_y: float,
    post_card_y: float,
    new_user_msg_y: float,
    max_drift_px: float = 2.0,
) -> dict[str, Any]:
    """Verify a card stays above the new user message and does not drift beyond threshold."""
    pre_y = float(pre_card_y)
    post_y = float(post_card_y)
    msg_y = float(new_user_msg_y)
    limit = float(max_drift_px)
    drift = post_y - pre_y
    abs_drift = abs(drift)
    above = post_y < msg_y
    within = abs_drift <= limit
    reasons: list[str] = []
    if not above:
        reasons.append(f"post_card_y ({post_y:.2f}) >= new_user_msg_y ({msg_y:.2f})")
    if not within:
        reasons.append(f"|drift| ({abs_drift:.2f}px) > max_drift_px ({limit:.2f}px)")
    return {
        "passed": above and within,
        "preCardY": round(pre_y, 2),
        "postCardY": round(post_y, 2),
        "newUserMsgY": round(msg_y, 2),
        "driftPx": round(drift, 2),
        "absDriftPx": round(abs_drift, 2),
        "maxDriftPx": round(limit, 2),
        "aboveNewUserMsg": above,
        "withinDriftThreshold": within,
        "reason": "; ".join(reasons),
    }


def _esc(val: Any) -> str:
    return html.escape(str(val if val is not None else ""), quote=True)


def _fmt_num(val: Any, suffix: str = "", digits: int = 2) -> str:
    if val is None or val == "":
        return "—"
    try:
        num = float(val)
    except (TypeError, ValueError):
        return _esc(val)
    if digits == 0:
        return f"{int(round(num))}{suffix}"
    return f"{num:.{digits}f}{suffix}"


def _rel_src(raw_path: str, out_dir: Path) -> str:
    if not raw_path:
        return ""
    if raw_path.startswith(("http://", "https://", "data:")):
        return raw_path
    p = Path(raw_path)
    if not p.is_absolute():
        return raw_path
    try:
        return os.path.relpath(p, start=out_dir)
    except ValueError:
        return raw_path


def _build_frame_chart_svg(frame_series: list[dict[str, Any]], handoffs: list[dict[str, Any]]) -> str:
    width, height = 960, 290
    pad_l, pad_r, pad_t, pad_b = 58, 22, 24, 38
    plot_w = width - pad_l - pad_r
    plot_h = height - pad_t - pad_b

    all_deltas: list[float] = []
    max_len = 0
    for s in frame_series:
        pts = s.get("deltas") or []
        if len(pts) > max_len:
            max_len = len(pts)
        for v in pts:
            try:
                all_deltas.append(float(v))
            except (TypeError, ValueError):
                pass

    if not frame_series or max_len == 0 or not all_deltas:
        return (
            '<div class="chart-empty">暂无帧耗时采样数据（可传入 <code>frameSeries</code> 或 JSONL 采样）。</div>'
        )

    y_max = max(40.0, max(all_deltas) * 1.12, 36.0)
    y_max = min(max(y_max, 40.0), 400.0)

    def x_pos(idx: int, total: int) -> float:
        if total <= 1:
            return pad_l
        return pad_l + (idx / float(total - 1)) * plot_w

    def y_pos(ms: float) -> float:
        clamped = max(0.0, min(y_max, ms))
        return pad_t + plot_h - (clamped / y_max) * plot_h

    colors = ["#2563eb", "#16a34a", "#ea580c", "#9333ea", "#0d9488"]
    lines: list[str] = [
        f'<svg class="frame-chart" viewBox="0 0 {width} {height}" role="img" aria-label="Frame delta chart">',
        f'<rect x="{pad_l}" y="{pad_t}" width="{plot_w}" height="{plot_h}" rx="4" fill="#0f172a" stroke="#334155" stroke-width="1"/>',
    ]

    for ms_tick in (0, 16.67, 33.3, 50, round(y_max)):
        if ms_tick > y_max + 0.01:
            continue
        yy = y_pos(ms_tick)
        if abs(ms_tick - 16.67) < 0.1:
            stroke, dash, label_color, label = "#22c55e", "6,4", "#4ade80", "16.67ms (60fps)"
        elif abs(ms_tick - 33.3) < 0.2:
            stroke, dash, label_color, label = "#f59e0b", "6,4", "#fbbf24", "33.3ms (30fps)"
        else:
            stroke, dash, label_color, label = "#1e293b", "3,3", "#94a3b8", f"{ms_tick:g}ms"
        lines.append(
            f'<line x1="{pad_l}" y1="{yy:.1f}" x2="{pad_l + plot_w}" y2="{yy:.1f}" '
            f'stroke="{stroke}" stroke-dasharray="{dash}" stroke-width="1.2"/>'
        )
        lines.append(
            f'<text x="{pad_l - 8}" y="{yy + 4:.1f}" text-anchor="end" fill="{label_color}" font-size="11">{_esc(label)}</text>'
        )

    for ho in handoffs:
        frame_idx = ho.get("frameIndex")
        if frame_idx is None:
            continue
        try:
            fi = int(frame_idx)
        except (TypeError, ValueError):
            continue
        xx = x_pos(fi, max_len)
        h_label = str(ho.get("label") or "handoff")
        lines.append(
            f'<line x1="{xx:.1f}" y1="{pad_t}" x2="{xx:.1f}" y2="{pad_t + plot_h}" '
            f'stroke="#f43f5e" stroke-dasharray="4,3" stroke-width="1.5"/>'
        )
        lines.append(
            f'<text x="{xx + 4:.1f}" y="{pad_t + 13}" fill="#fb7185" font-size="10">{_esc(h_label)}</text>'
        )

    legend_items: list[str] = []
    for s_idx, s in enumerate(frame_series):
        name = str(s.get("platform") or s.get("name") or f"series-{s_idx}")
        color = colors[s_idx % len(colors)]
        pts = s.get("deltas") or []
        coords = " ".join(
            f"{x_pos(i, len(pts)):.1f},{y_pos(float(v)):.1f}" for i, v in enumerate(pts)
        )
        lines.append(
            f'<polyline data-series="{_esc(name)}" fill="none" stroke="{color}" stroke-width="2" '
            f'stroke-linejoin="round" stroke-linecap="round" points="{coords}"/>'
        )
        legend_items.append(
            f'<span class="legend-item"><i style="background:{color}"></i>{_esc(name)} ({len(pts)} frames)</span>'
        )

    lines.append(
        f'<text x="{pad_l + plot_w / 2:.1f}" y="{height - 10}" text-anchor="middle" fill="#94a3b8" font-size="11">'
        f'Frame Index (0 .. {max_len - 1})</text>'
    )
    lines.append("</svg>")
    return (
        f'<div class="chart-legend">{"".join(legend_items)}'
        f'<span class="legend-item"><i style="background:#22c55e"></i>16.67ms 线</span>'
        f'<span class="legend-item"><i style="background:#f59e0b"></i>33.3ms 线</span>'
        f'<span class="legend-item"><i style="background:#f43f5e"></i>handoff 竖线</span></div>'
        + "\n".join(lines)
    )


def _status_class(status: str) -> str:
    st = status.strip().upper()
    if st in ("PASS", "PASSED", "OK"):
        return "pass"
    if st in ("FAIL", "FAILED", "ERROR"):
        return "fail"
    return "skipped"


def generate_timeline_html(report_data: dict[str, Any], out_path: str | Path) -> str:
    """Render a self-contained offline interactive timeline.html report."""
    out_p = Path(out_path)
    out_dir = out_p.parent
    commit = str(report_data.get("commit") or report_data.get("gitCommit") or "unknown")
    run_at = str(report_data.get("generatedAt") or report_data.get("timestamp") or "")
    run_id = str(report_data.get("runId") or "")
    title = str(report_data.get("title") or "Pebble StreamLab 跨端视觉与帧率时间线报告")

    platforms: list[dict[str, Any]] = list(report_data.get("platforms") or [])
    frame_series: list[dict[str, Any]] = list(report_data.get("frameSeries") or [])
    handoffs: list[dict[str, Any]] = list(report_data.get("handoffs") or [])
    burst_strips: list[dict[str, Any]] = list(report_data.get("burstStrips") or [])
    collages: list[dict[str, Any]] = list(report_data.get("collages") or [])
    scenarios: list[dict[str, Any]] = list(report_data.get("scenarios") or [])

    status_pills: list[str] = []
    table_rows: list[str] = []
    for p in platforms:
        pname = str(p.get("platform") or p.get("name") or "unknown")
        status = str(p.get("status") or "SKIPPED").upper()
        cls = _status_class(status)
        soft_note = " (soft-trend 基线)" if pname.lower() == "web" else ""
        status_pills.append(
            f'<span class="pill pill-{cls}">{_esc(pname.upper())}: {_esc(status)}</span>'
        )
        table_rows.append(
            "<tr>"
            f"<td><strong>{_esc(pname)}</strong>{_esc(soft_note)}</td>"
            f'<td><span class="pill pill-{cls}">{_esc(status)}</span></td>'
            f"<td>{_fmt_num(p.get('effectiveFps'), '', 1)}</td>"
            f"<td>{_fmt_num(p.get('p95FrameMs'), 'ms', 2)}</td>"
            f"<td>{_fmt_num(p.get('p99FrameMs'), 'ms', 2)}</td>"
            f"<td>{_fmt_num(p.get('jankPercent'), '%', 2)}</td>"
            f"<td>{_fmt_num(p.get('maxHitchMs') if p.get('maxHitchMs') is not None else p.get('maxFrameMs'), 'ms', 2)}</td>"
            f"<td>{_fmt_num(p.get('longTaskCount'), '', 0)} / {_fmt_num(p.get('maxLongTaskMs'), 'ms', 1)}</td>"
            f"<td>{_esc(p.get('note') or '')}</td>"
            "</tr>"
        )

    chart_html = _build_frame_chart_svg(frame_series, handoffs)

    media_cards: list[str] = []
    for bs in burst_strips:
        src = _rel_src(str(bs.get("path") or ""), out_dir)
        lbl = str(bs.get("title") or bs.get("label") or "Burst Strip")
        cap = str(bs.get("subtitle") or "")
        media_cards.append(
            '<figure class="media-card">'
            f'<figcaption><strong>{_esc(lbl)}</strong> {f"<span class=muted>{_esc(cap)}</span>" if cap else ""}</figcaption>'
            f'<img src="{_esc(src)}" alt="{_esc(lbl)}" loading="lazy"/>'
            "</figure>"
        )
    for col in collages:
        src = _rel_src(str(col.get("path") or ""), out_dir)
        lbl = str(col.get("title") or col.get("label") or "Cross-Platform Collage")
        cap = str(col.get("subtitle") or "")
        media_cards.append(
            '<figure class="media-card">'
            f'<figcaption><strong>{_esc(lbl)}</strong> {f"<span class=muted>{_esc(cap)}</span>" if cap else ""}</figcaption>'
            f'<img src="{_esc(src)}" alt="{_esc(lbl)}" loading="lazy"/>'
            "</figure>"
        )

    scenario_blocks: list[str] = []
    for sc in scenarios:
        sid = str(sc.get("id") or sc.get("scenario") or "ST-?")
        sname = str(sc.get("name") or "")
        status = str(sc.get("status") or ("PASS" if sc.get("passed", True) else "FAIL")).upper()
        cls = _status_class(status)
        open_attr = " open" if cls == "fail" else ""
        assertions = sc.get("assertions") or {}
        failures = list(sc.get("failures") or [])
        detail_lines: list[str] = []
        for k, v in assertions.items():
            if isinstance(v, dict):
                a_ok = bool(v.get("passed", True))
                a_cls = "pass" if a_ok else "fail"
                detail_lines.append(
                    f'<li class="assert-{a_cls}"><strong>{_esc(k)}:</strong> '
                    f'<span>{"PASS" if a_ok else "FAIL"}</span> — '
                    f'<code>{_esc(json.dumps(v, ensure_ascii=False))}</code></li>'
                )
            else:
                detail_lines.append(f"<li><strong>{_esc(k)}:</strong> {_esc(v)}</li>")
        for f in failures:
            detail_lines.append(f'<li class="assert-fail">FAIL: {_esc(f)}</li>')
        if not detail_lines:
            detail_lines.append('<li class="muted">无额外断言明细</li>')
        scenario_blocks.append(
            f'<details class="scenario scenario-{cls}"{open_attr}>'
            f'<summary><span class="pill pill-{cls}">{_esc(status)}</span> '
            f'<strong>{_esc(sid)}</strong> {_esc(sname)}</summary>'
            f'<ul class="assert-list">{"".join(detail_lines)}</ul>'
            "</details>"
        )

    doc = f"""<!doctype html>
<html lang="zh-CN">
<head>
<meta charset="utf-8"/>
<meta name="viewport" content="width=device-width, initial-scale=1"/>
<title>{_esc(title)}</title>
<style>
  :root {{ color-scheme: dark; }}
  body {{ margin: 0; font-family: -apple-system, BlinkMacSystemFont, "Segoe UI", "PingFang SC", sans-serif; background: #0b1120; color: #e2e8f0; line-height: 1.5; }}
  .wrap {{ max-width: 1180px; margin: 0 auto; padding: 24px 20px 64px; }}
  h1 {{ margin: 0 0 8px; font-size: 22px; }}
  h2 {{ margin: 28px 0 12px; font-size: 16px; border-bottom: 1px solid #1e293b; padding-bottom: 6px; }}
  .meta {{ color: #94a3b8; font-size: 13px; margin-bottom: 14px; display: flex; flex-wrap: wrap; gap: 14px; }}
  .pills {{ display: flex; flex-wrap: wrap; gap: 8px; margin-bottom: 14px; }}
  .pill {{ display: inline-block; padding: 2px 9px; border-radius: 999px; font-size: 11px; font-weight: 600; letter-spacing: .02em; }}
  .pill-pass {{ background: #14532d; color: #86efac; }}
  .pill-fail {{ background: #7f1d1d; color: #fecaca; }}
  .pill-skipped {{ background: #334155; color: #cbd5e1; }}
  .note {{ background: #172554; border: 1px solid #1d4ed8; color: #bfdbfe; padding: 8px 12px; border-radius: 8px; font-size: 12px; margin-bottom: 14px; }}
  table {{ width: 100%; border-collapse: collapse; font-size: 13px; background: #0f172a; border-radius: 8px; overflow: hidden; }}
  th, td {{ padding: 9px 10px; border-bottom: 1px solid #1e293b; text-align: left; }}
  th {{ background: #1e293b; color: #cbd5e1; font-weight: 600; }}
  .chart-legend {{ display: flex; flex-wrap: wrap; gap: 14px; font-size: 12px; color: #cbd5e1; margin-bottom: 8px; }}
  .legend-item i {{ display: inline-block; width: 10px; height: 10px; border-radius: 2px; margin-right: 5px; vertical-align: middle; }}
  .frame-chart {{ width: 100%; height: auto; display: block; }}
  .chart-empty {{ padding: 24px; background: #0f172a; border: 1px dashed #334155; border-radius: 8px; color: #94a3b8; font-size: 13px; }}
  .media-grid {{ display: grid; grid-template-columns: 1fr; gap: 14px; }}
  .media-card {{ margin: 0; background: #0f172a; border: 1px solid #1e293b; border-radius: 8px; padding: 10px; }}
  .media-card figcaption {{ font-size: 13px; margin-bottom: 8px; }}
  .media-card img {{ max-width: 100%; height: auto; border-radius: 4px; display: block; }}
  .muted {{ color: #94a3b8; font-weight: 400; }}
  .scenario {{ background: #0f172a; border: 1px solid #1e293b; border-radius: 8px; margin-bottom: 8px; padding: 8px 12px; }}
  .scenario-fail {{ border-color: #dc2626; background: #1f1115; }}
  .scenario summary {{ cursor: pointer; font-size: 13px; }}
  .assert-list {{ margin: 8px 0 2px; padding-left: 18px; font-size: 12px; }}
  .assert-list li {{ margin: 4px 0; word-break: break-word; }}
  .assert-fail {{ color: #fca5a5; }}
  .assert-pass {{ color: #86efac; }}
  code {{ font-family: ui-monospace, SFMono-Regular, Menlo, monospace; font-size: 11px; color: #e2e8f0; }}
</style>
</head>
<body>
<div class="wrap">
  <header>
    <h1>{_esc(title)}</h1>
    <div class="meta">
      <span><strong>Commit:</strong> <code>{_esc(commit)}</code></span>
      <span><strong>运行时间:</strong> {_esc(run_at or '—')}</span>
      {f'<span><strong>Run ID:</strong> <code>{_esc(run_id)}</code></span>' if run_id else ''}
    </div>
    <div class="pills">{"".join(status_pills) if status_pills else '<span class="pill pill-skipped">暂无端侧状态</span>'}</div>
    <div class="note">基线说明：Web headless（Chrome/Chromium）受无头软件合成器影响，帧率数据标注为 <strong>soft-trend 基线</strong>，用于相对趋势回归对比，不作为绝对真机 60fps 硬门槛。</div>
  </header>

  <section>
    <h2>各端性能对比表</h2>
    <table>
      <thead>
        <tr>
          <th>平台</th><th>状态</th><th>有效 FPS</th><th>p95</th><th>p99</th><th>jank%</th><th>maxHitch</th><th>longTask (次 / 最大)</th><th>备注</th>
        </tr>
      </thead>
      <tbody>
        {"".join(table_rows) if table_rows else '<tr><td colspan="9" class="muted">暂无性能指标数据</td></tr>'}
      </tbody>
    </table>
  </section>

  <section>
    <h2>帧耗时时间线（SVG）</h2>
    {chart_html}
  </section>

  <section>
    <h2>Burst Strip 胶片带与跨端同刻拼图</h2>
    <div class="media-grid">
      {"".join(media_cards) if media_cards else '<div class="chart-empty">暂无拼图或胶片带图片。</div>'}
    </div>
  </section>

  <section>
    <h2>ST-01 ~ ST-10 剧本断言明细（FAIL 项默认高亮展开）</h2>
    {"".join(scenario_blocks) if scenario_blocks else '<div class="chart-empty">暂无剧本断言数据。</div>'}
  </section>
</div>
</body>
</html>
"""
    out_p.parent.mkdir(parents=True, exist_ok=True)
    out_p.write_text(doc, encoding="utf-8")
    return str(out_p.resolve())


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description="Generate StreamLab offline timeline.html report")
    parser.add_argument("--input", required=True, help="Input report JSON path")
    parser.add_argument("--out", required=True, help="Output timeline.html path (e.g. /tmp/.../timeline.html)")
    args = parser.parse_args(argv)
    data = json.loads(Path(args.input).read_text(encoding="utf-8"))
    out_file = generate_timeline_html(data, args.out)
    print(out_file)
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
