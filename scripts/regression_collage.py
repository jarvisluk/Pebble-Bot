#!/usr/bin/env python3

from __future__ import annotations

import argparse
import functools
import json
import math
import re
import sys
from dataclasses import dataclass
from pathlib import Path
from typing import Any

try:
    from PIL import Image, ImageChops, ImageDraw, ImageFont, ImageOps
except ImportError as exc:
    Image = None
    ImageChops = None
    ImageDraw = None
    ImageFont = None
    ImageOps = None
    PIL_IMPORT_ERROR = str(exc)
else:
    PIL_IMPORT_ERROR = ""

PLATFORM_LABELS = {
    "macos": "macOS",
    "ipad": "iPadOS",
    "ios": "iOS",
    "android": "Android",
    "web": "Web",
    "wails": "Wails Desktop",
}

CANONICAL_PLATFORM_ORDER = ("macos", "ipad", "ios", "android", "web", "wails")

FONT_CANDIDATES = (
    "/System/Library/Fonts/Hiragino Sans GB.ttc",
    "/System/Library/Fonts/STHeiti Medium.ttc",
    "/System/Library/Fonts/PingFang.ttc",
    "/System/Library/Fonts/Supplemental/Arial Unicode.ttf",
    "/usr/share/fonts/opentype/noto/NotoSansCJK-Regular.ttc",
    "/usr/share/fonts/truetype/noto/NotoSansCJK-Regular.ttc",
    "/usr/share/fonts/truetype/wqy/wqy-zenhei.ttc",
    "/usr/share/fonts/truetype/dejavu/DejaVuSans.ttf",
    "/System/Library/Fonts/Helvetica.ttc",
)

IGNORED_COLLAGE_PREFIXES = ("collage_", "compare_", "sheet_", "cross_")
STRIP_SIDE_RE = re.compile(r"^(?:before|after|baseline|current)[-_]+|[-_]+(?:before|after|baseline|current)$", re.IGNORECASE)

DARK_PALETTE = {
    "bg": (20, 21, 24),
    "surface": (29, 31, 36),
    "surface_alt": (36, 39, 46),
    "border": (60, 64, 75),
    "text": (238, 240, 244),
    "muted": (154, 160, 172),
    "before_bg": (46, 52, 64),
    "before_fg": (212, 220, 232),
    "after_bg": (29, 64, 128),
    "after_fg": (224, 238, 255),
    "diff_bg": (118, 42, 48),
    "diff_fg": (255, 224, 226),
    "changed_bg": (115, 72, 22),
    "changed_fg": (255, 232, 188),
    "same_bg": (44, 48, 56),
    "same_fg": (166, 172, 184),
    "added_bg": (24, 88, 60),
    "added_fg": (204, 248, 226),
    "removed_bg": (110, 42, 46),
    "removed_fg": (252, 218, 220),
    "placeholder_bg": (25, 27, 32),
}

LIGHT_PALETTE = {
    "bg": (242, 244, 247),
    "surface": (255, 255, 255),
    "surface_alt": (248, 249, 251),
    "border": (208, 213, 221),
    "text": (24, 28, 36),
    "muted": (96, 104, 118),
    "before_bg": (229, 233, 240),
    "before_fg": (55, 65, 81),
    "after_bg": (219, 234, 254),
    "after_fg": (29, 78, 216),
    "diff_bg": (254, 226, 226),
    "diff_fg": (185, 28, 28),
    "changed_bg": (254, 243, 199),
    "changed_fg": (146, 64, 14),
    "same_bg": (233, 236, 241),
    "same_fg": (82, 91, 106),
    "added_bg": (209, 250, 229),
    "added_fg": (6, 95, 70),
    "removed_bg": (254, 226, 226),
    "removed_fg": (153, 27, 27),
    "placeholder_bg": (246, 247, 249),
}


def require_pillow() -> None:
    if Image is None:
        raise RuntimeError(
            f"Pillow (PIL) is required for visual regression collages: {PIL_IMPORT_ERROR}"
        )


def theme_label(theme: str) -> str:
    return {"dark": "深色", "light": "浅色", "system": "跟随系统"}.get(theme, theme)


def sanitize_slug(raw: str) -> str:
    cleaned = re.sub(r"[/?&=:\s]+", "_", raw.strip())
    cleaned = re.sub(r"[^a-zA-Z0-9._-]", "", cleaned)
    return cleaned.strip("_") or "item"


@functools.lru_cache(maxsize=64)
def load_font(size: int) -> Any:
    require_pillow()
    for candidate in FONT_CANDIDATES:
        path = Path(candidate)
        if not path.is_file():
            continue
        try:
            return ImageFont.truetype(str(path), size=size)
        except OSError:
            continue
    return ImageFont.load_default()


def text_size(draw: Any, text: str, font: Any) -> tuple[int, int]:
    bbox = draw.textbbox((0, 0), text, font=font)
    return max(0, bbox[2] - bbox[0]), max(0, bbox[3] - bbox[1])


def truncate_text(draw: Any, text: str, font: Any, max_width: int) -> str:
    if max_width <= 0:
        return ""
    w, _ = text_size(draw, text, font)
    if w <= max_width:
        return text
    ellipsis = "…"
    ew, _ = text_size(draw, ellipsis, font)
    if ew >= max_width:
        return ""
    lo, hi = 0, len(text)
    while lo < hi:
        mid = (lo + hi + 1) // 2
        cw, _ = text_size(draw, text[:mid] + ellipsis, font)
        if cw <= max_width:
            lo = mid
        else:
            hi = mid - 1
    return text[:lo] + ellipsis


def draw_badge(
    draw: Any,
    x: int,
    y: int,
    text: str,
    font: Any,
    bg: tuple[int, int, int],
    fg: tuple[int, int, int],
    pad_x: int = 10,
    pad_y: int = 4,
    radius: int = 6,
) -> tuple[int, int]:
    tw, th = text_size(draw, text, font)
    bw = tw + pad_x * 2
    bh = th + pad_y * 2
    draw.rounded_rectangle((x, y, x + bw, y + bh), radius=radius, fill=bg)
    bbox = draw.textbbox((0, 0), text, font=font)
    tx = x + pad_x - bbox[0]
    ty = y + pad_y - bbox[1]
    draw.text((tx, ty), text, font=font, fill=fg)
    return bw, bh


def draw_text_baseline(
    draw: Any,
    x: int,
    y: int,
    text: str,
    font: Any,
    fill: tuple[int, int, int],
) -> tuple[int, int]:
    bbox = draw.textbbox((0, 0), text, font=font)
    draw.text((x - bbox[0], y - bbox[1]), text, font=font, fill=fill)
    return max(0, bbox[2] - bbox[0]), max(0, bbox[3] - bbox[1])


def open_rgb(path: Path) -> Any:
    require_pillow()
    with Image.open(path) as img:
        img.load()
        if img.mode == "RGBA":
            bg = Image.new("RGB", img.size, (255, 255, 255))
            bg.paste(img, mask=img.split()[3])
            return bg
        return img.convert("RGB")


def estimate_palette(images: list[Any], bg_mode: str) -> dict[str, tuple[int, int, int]]:
    if bg_mode == "dark":
        return DARK_PALETTE
    if bg_mode == "light":
        return LIGHT_PALETTE
    if not images:
        return DARK_PALETTE
    luma_values: list[float] = []
    for img in images:
        sample = img.resize((32, 32), Image.Resampling.BILINEAR).convert("L")
        hist = sample.histogram()
        total = sum(hist) or 1
        avg = sum(idx * cnt for idx, cnt in enumerate(hist)) / total
        luma_values.append(avg)
    mean_luma = sum(luma_values) / len(luma_values)
    return DARK_PALETTE if mean_luma < 120.0 else LIGHT_PALETTE


def fit_image(img: Any, max_w: int, max_h: int) -> Any:
    w, h = img.size
    if w <= 0 or h <= 0:
        return img
    scale = min(1.0, max_w / float(w), max_h / float(h))
    if scale >= 0.999:
        return img
    nw = max(1, int(round(w * scale)))
    nh = max(1, int(round(h * scale)))
    return img.resize((nw, nh), Image.Resampling.LANCZOS)


def compute_diff_metrics(
    before_img: Any,
    after_img: Any,
    threshold: int = 8,
    build_heatmap: bool = False,
) -> tuple[dict[str, Any], Any | None]:
    require_pillow()
    bw, bh = before_img.size
    aw, ah = after_img.size
    size_changed = (bw, bh) != (aw, ah)
    cw = max(bw, aw)
    ch = max(bh, ah)

    if size_changed:
        b_pad = Image.new("RGB", (cw, ch), (255, 0, 255))
        a_pad = Image.new("RGB", (cw, ch), (0, 255, 0))
        b_pad.paste(before_img, (0, 0))
        a_pad.paste(after_img, (0, 0))
    else:
        b_pad = before_img
        a_pad = after_img

    diff_rgb = ImageChops.difference(b_pad, a_pad)
    r, g, b = diff_rgb.split()
    max_channel = ImageChops.lighter(ImageChops.lighter(r, g), b)
    mask = max_channel.point(lambda p: 255 if p > threshold else 0, mode="L")
    hist = mask.histogram()
    changed_pixels = hist[255] if len(hist) > 255 else 0
    total_pixels = max(1, cw * ch)
    diff_percent = round((changed_pixels / float(total_pixels)) * 100.0, 2)

    heatmap = None
    if build_heatmap:
        dim_base = ImageOps.grayscale(a_pad).convert("RGB")
        dim_base = Image.blend(dim_base, Image.new("RGB", (cw, ch), (24, 26, 32)), 0.45)
        highlight = Image.new("RGB", (cw, ch), (239, 68, 68))
        heatmap = Image.composite(highlight, dim_base, mask)

    metrics = {
        "beforeSize": f"{bw}x{bh}",
        "afterSize": f"{aw}x{ah}",
        "sizeChanged": size_changed,
        "changedPixels": changed_pixels,
        "totalPixels": total_pixels,
        "diffPercent": diff_percent,
        "changed": changed_pixels > 0 or size_changed,
    }
    return metrics, heatmap


@dataclass
class GridItem:
    label: str
    path: Path
    meta_note: str = ""


@dataclass
class ComparePair:
    label: str
    before_path: Path | None
    after_path: Path | None
    target: str = ""
    route: str = ""
    theme: str = ""
    viewport: str = ""


def choose_grid_columns(count: int, requested: int) -> int:
    if requested > 0:
        return min(requested, max(1, count))
    if count <= 1:
        return 1
    if count == 2:
        return 2
    if count == 3:
        return 3
    if count == 4:
        return 2
    return 3


def estimate_image_tokens(width: int, height: int) -> int:
    w = max(1, int(width))
    h = max(1, int(height))
    long_edge = max(w, h)
    if long_edge > 1568:
        scale = 1568.0 / float(long_edge)
        w = max(1, int(round(w * scale)))
        h = max(1, int(round(h * scale)))
    pixels = w * h
    if pixels > 1_150_000:
        scale = math.sqrt(1_150_000.0 / float(pixels))
        w = max(1, int(round(w * scale)))
        h = max(1, int(round(h * scale)))
    return max(1, int(round((w * h) / 750.0)))


def estimate_file_tokens(path: Path) -> int:
    require_pillow()
    with Image.open(path) as img:
        return estimate_image_tokens(img.width, img.height)


def render_grid_collage(
    items: list[GridItem],
    out_path: Path,
    *,
    title: str = "",
    subtitle: str = "",
    cols: int = 0,
    tile_width: int = 760,
    tile_height: int = 680,
    bg_mode: str = "auto",
) -> dict[str, Any]:
    require_pillow()
    if not items:
        raise ValueError("at least one image item is required for grid collage")

    loaded: list[tuple[GridItem, Any, tuple[int, int]]] = []
    for item in items:
        raw = open_rgb(item.path)
        orig_size = raw.size
        fitted = fit_image(raw, tile_width, tile_height)
        loaded.append((item, fitted, orig_size))

    palette = estimate_palette([img for _, img, _ in loaded], bg_mode)
    col_count = choose_grid_columns(len(loaded), cols)
    row_count = math.ceil(len(loaded) / float(col_count))

    outer_pad = 14
    gap = 10
    card_pad = 6
    card_header_h = 30
    title_font = load_font(19)
    subtitle_font = load_font(13)
    label_font = load_font(14)
    meta_font = load_font(12)

    header_h = 0
    if title:
        header_h = 30 + (20 if subtitle else 0) + 10

    rows: list[list[tuple[GridItem, Any, tuple[int, int]]]] = [
        loaded[i : i + col_count] for i in range(0, len(loaded), col_count)
    ]

    col_widths = [0] * col_count
    row_img_heights = [0] * row_count
    for r_idx, row in enumerate(rows):
        for c_idx, (_, img, _) in enumerate(row):
            col_widths[c_idx] = max(col_widths[c_idx], img.size[0])
            row_img_heights[r_idx] = max(row_img_heights[r_idx], img.size[1])

    col_card_widths = [max(220, w) + card_pad * 2 for w in col_widths]
    row_card_heights = [h + card_header_h + card_pad * 2 for h in row_img_heights]

    canvas_w = outer_pad * 2 + sum(col_card_widths) + gap * max(0, col_count - 1)
    canvas_h = (
        outer_pad * 2
        + header_h
        + sum(row_card_heights)
        + gap * max(0, row_count - 1)
    )

    canvas = Image.new("RGB", (canvas_w, canvas_h), palette["bg"])
    draw = ImageDraw.Draw(canvas)

    cursor_y = outer_pad
    if title:
        tw_limit = canvas_w - outer_pad * 2 - 90
        draw_text_baseline(
            draw,
            outer_pad,
            cursor_y,
            truncate_text(draw, title, title_font, tw_limit),
            title_font,
            palette["text"],
        )
        badge_text = f"{len(loaded)} 张"
        bw, _ = text_size(draw, badge_text, meta_font)
        draw_badge(
            draw,
            canvas_w - outer_pad - (bw + 16),
            cursor_y,
            badge_text,
            meta_font,
            palette["surface_alt"],
            palette["muted"],
            pad_x=8,
            pad_y=3,
        )
        if subtitle:
            draw_text_baseline(
                draw,
                outer_pad,
                cursor_y + 26,
                truncate_text(draw, subtitle, subtitle_font, canvas_w - outer_pad * 2),
                subtitle_font,
                palette["muted"],
            )
        cursor_y += header_h

    for r_idx, row in enumerate(rows):
        cursor_x = outer_pad
        card_h = row_card_heights[r_idx]
        for c_idx, (item, img, orig_size) in enumerate(row):
            card_w = col_card_widths[c_idx]
            x0, y0 = cursor_x, cursor_y
            x1, y1 = x0 + card_w, y0 + card_h

            draw.rounded_rectangle(
                (x0, y0, x1, y1),
                radius=8,
                fill=palette["surface"],
                outline=palette["border"],
                width=1,
            )

            size_note = item.meta_note or f"{orig_size[0]}×{orig_size[1]}"
            sw, _ = text_size(draw, size_note, meta_font)
            label_limit = card_w - card_pad * 2 - sw - 12
            label_text = truncate_text(draw, item.label, label_font, label_limit)
            draw_text_baseline(draw, x0 + card_pad + 2, y0 + 7, label_text, label_font, palette["text"])
            draw_text_baseline(
                draw,
                x1 - card_pad - 2 - sw,
                y0 + 8,
                size_note,
                meta_font,
                palette["muted"],
            )
            draw.line(
                (x0 + 1, y0 + card_header_h, x1 - 1, y0 + card_header_h),
                fill=palette["border"],
                width=1,
            )

            img_x = x0 + (card_w - img.size[0]) // 2
            img_y = y0 + card_header_h + card_pad
            canvas.paste(img, (img_x, img_y))
            draw.rectangle(
                (img_x, img_y, img_x + img.size[0] - 1, img_y + img.size[1] - 1),
                outline=palette["border"],
                width=1,
            )
            cursor_x += card_w + gap
        cursor_y += card_h + gap

    out_path.parent.mkdir(parents=True, exist_ok=True)
    canvas.save(out_path, format="PNG", optimize=True)
    return {
        "path": str(out_path.resolve()),
        "width": canvas_w,
        "height": canvas_h,
        "estTokens": estimate_image_tokens(canvas_w, canvas_h),
        "count": len(loaded),
        "title": title,
        "subtitle": subtitle,
        "items": [
            {"label": item.label, "path": str(item.path.resolve())}
            for item, _, _ in loaded
        ],
    }


def render_placeholder_panel(
    width: int,
    height: int,
    message: str,
    palette: dict[str, tuple[int, int, int]],
) -> Any:
    require_pillow()
    panel = Image.new("RGB", (width, height), palette["placeholder_bg"])
    draw = ImageDraw.Draw(panel)
    font = load_font(16)
    text = truncate_text(draw, message, font, max(80, width - 32))
    tw, th = text_size(draw, text, font)
    draw_text_baseline(
        draw,
        max(12, (width - tw) // 2),
        max(12, (height - th) // 2),
        text,
        font,
        palette["muted"],
    )
    return panel


def render_compare_collage(
    pairs: list[ComparePair],
    out_path: Path,
    *,
    title: str = "改前 vs 改后 视觉对比",
    subtitle: str = "",
    tile_width: int = 740,
    tile_height: int = 640,
    bg_mode: str = "auto",
    diff_panel: bool = False,
    diff_threshold: int = 8,
) -> dict[str, Any]:
    require_pillow()
    if not pairs:
        raise ValueError("at least one before/after pair is required")

    if diff_panel and tile_width > 560:
        tile_width = 560

    sample_images: list[Any] = []
    prepared_rows: list[dict[str, Any]] = []

    for pair in pairs:
        b_raw = open_rgb(pair.before_path) if pair.before_path and pair.before_path.is_file() else None
        a_raw = open_rgb(pair.after_path) if pair.after_path and pair.after_path.is_file() else None
        if b_raw is not None:
            sample_images.append(b_raw)
        if a_raw is not None:
            sample_images.append(a_raw)

        if b_raw is not None and a_raw is not None:
            metrics, heatmap_raw = compute_diff_metrics(
                b_raw, a_raw, threshold=diff_threshold, build_heatmap=diff_panel
            )
            status = "matched"
            b_fit = fit_image(b_raw, tile_width, tile_height)
            a_fit = fit_image(a_raw, tile_width, tile_height)
            d_fit = fit_image(heatmap_raw, tile_width, tile_height) if heatmap_raw is not None else None
        elif a_raw is not None:
            status = "added"
            metrics = {
                "beforeSize": "",
                "afterSize": f"{a_raw.size[0]}x{a_raw.size[1]}",
                "sizeChanged": False,
                "changedPixels": 0,
                "totalPixels": a_raw.size[0] * a_raw.size[1],
                "diffPercent": None,
                "changed": True,
            }
            a_fit = fit_image(a_raw, tile_width, tile_height)
            b_fit = None
            d_fit = None
        elif b_raw is not None:
            status = "removed"
            metrics = {
                "beforeSize": f"{b_raw.size[0]}x{b_raw.size[1]}",
                "afterSize": "",
                "sizeChanged": False,
                "changedPixels": 0,
                "totalPixels": b_raw.size[0] * b_raw.size[1],
                "diffPercent": None,
                "changed": True,
            }
            b_fit = fit_image(b_raw, tile_width, tile_height)
            a_fit = None
            d_fit = None
        else:
            continue

        prepared_rows.append(
            {
                "pair": pair,
                "status": status,
                "metrics": metrics,
                "before": b_fit,
                "after": a_fit,
                "diff": d_fit,
            }
        )

    if not prepared_rows:
        raise ValueError("no valid screenshots found in compare pairs")

    palette = estimate_palette(sample_images, bg_mode)
    outer_pad = 14
    row_gap = 12
    panel_gap = 10
    row_pad = 8
    row_header_h = 34
    col_header_h = 28

    title_font = load_font(19)
    subtitle_font = load_font(13)
    row_font = load_font(14)
    badge_font = load_font(12)

    num_panels = 3 if diff_panel else 2
    col_widths = [260] * num_panels
    row_img_heights: list[int] = []

    for row in prepared_rows:
        b_img = row["before"]
        a_img = row["after"]
        d_img = row["diff"]
        ref_img = a_img or b_img
        if b_img is None:
            b_img = render_placeholder_panel(
                ref_img.size[0], ref_img.size[1], "新增项（改前无基线）", palette
            )
            row["before"] = b_img
        if a_img is None:
            a_img = render_placeholder_panel(
                ref_img.size[0], ref_img.size[1], "缺失项（改后未截取）", palette
            )
            row["after"] = a_img
        if diff_panel and d_img is None:
            d_img = render_placeholder_panel(
                ref_img.size[0], ref_img.size[1], "无双侧基线对比", palette
            )
            row["diff"] = d_img

        panels = [b_img, a_img] + ([d_img] if diff_panel else [])
        for idx, pimg in enumerate(panels):
            col_widths[idx] = max(col_widths[idx], pimg.size[0])
        row_img_heights.append(max(pimg.size[1] for pimg in panels))

    header_h = 30 + (20 if subtitle else 0) + 10 if title else 0
    row_inner_w = sum(col_widths) + panel_gap * (num_panels - 1)
    row_box_w = row_inner_w + row_pad * 2
    canvas_w = outer_pad * 2 + row_box_w
    row_box_heights = [row_header_h + col_header_h + h + row_pad * 2 for h in row_img_heights]
    canvas_h = (
        outer_pad * 2
        + header_h
        + sum(row_box_heights)
        + row_gap * max(0, len(row_box_heights) - 1)
    )

    canvas = Image.new("RGB", (canvas_w, canvas_h), palette["bg"])
    draw = ImageDraw.Draw(canvas)

    cursor_y = outer_pad
    if title:
        changed_cnt = sum(1 for r in prepared_rows if r["metrics"].get("changed"))
        summary_badge = f"共 {len(prepared_rows)} 组 · 变动 {changed_cnt} 组"
        sbw, _ = text_size(draw, summary_badge, badge_font)
        draw_text_baseline(
            draw,
            outer_pad,
            cursor_y,
            truncate_text(draw, title, title_font, canvas_w - outer_pad * 2 - sbw - 28),
            title_font,
            palette["text"],
        )
        draw_badge(
            draw,
            canvas_w - outer_pad - (sbw + 16),
            cursor_y,
            summary_badge,
            badge_font,
            palette["changed_bg"] if changed_cnt > 0 else palette["same_bg"],
            palette["changed_fg"] if changed_cnt > 0 else palette["same_fg"],
            pad_x=8,
            pad_y=3,
        )
        if subtitle:
            draw_text_baseline(
                draw,
                outer_pad,
                cursor_y + 26,
                truncate_text(draw, subtitle, subtitle_font, canvas_w - outer_pad * 2),
                subtitle_font,
                palette["muted"],
            )
        cursor_y += header_h

    row_summaries: list[dict[str, Any]] = []
    for r_idx, row in enumerate(prepared_rows):
        pair: ComparePair = row["pair"]
        metrics: dict[str, Any] = row["metrics"]
        status: str = row["status"]
        box_h = row_box_heights[r_idx]
        x0, y0 = outer_pad, cursor_y
        x1, y1 = x0 + row_box_w, y0 + box_h

        draw.rounded_rectangle(
            (x0, y0, x1, y1),
            radius=8,
            fill=palette["surface"],
            outline=palette["border"],
            width=1,
        )

        if status == "added":
            status_text = "新增"
            s_bg, s_fg = palette["added_bg"], palette["added_fg"]
        elif status == "removed":
            status_text = "改后缺失"
            s_bg, s_fg = palette["removed_bg"], palette["removed_fg"]
        else:
            dp = metrics["diffPercent"]
            size_note = (
                f" · {metrics['beforeSize']} → {metrics['afterSize']}"
                if metrics["sizeChanged"]
                else ""
            )
            if metrics["changed"]:
                status_text = f"差异 {dp:.2f}%{size_note}"
                s_bg, s_fg = palette["changed_bg"], palette["changed_fg"]
            else:
                status_text = f"无变化 (0.00%){size_note}"
                s_bg, s_fg = palette["same_bg"], palette["same_fg"]

        stw, _ = text_size(draw, status_text, badge_font)
        badge_w = stw + 16
        draw_badge(
            draw,
            x1 - row_pad - badge_w,
            y0 + 7,
            status_text,
            badge_font,
            s_bg,
            s_fg,
            pad_x=8,
            pad_y=3,
        )
        label_limit = row_box_w - row_pad * 2 - badge_w - 12
        draw_text_baseline(
            draw,
            x0 + row_pad + 2,
            y0 + 9,
            truncate_text(draw, pair.label, row_font, label_limit),
            row_font,
            palette["text"],
        )
        draw.line(
            (x0 + 1, y0 + row_header_h, x1 - 1, y0 + row_header_h),
            fill=palette["border"],
            width=1,
        )

        panel_defs = [
            ("改前 Before", palette["before_bg"], palette["before_fg"], row["before"], metrics.get("beforeSize", "")),
            ("改后 After", palette["after_bg"], palette["after_fg"], row["after"], metrics.get("afterSize", "")),
        ]
        if diff_panel:
            panel_defs.append(
                ("像素差异 Diff", palette["diff_bg"], palette["diff_fg"], row["diff"], "")
            )

        px = x0 + row_pad
        panel_top = y0 + row_header_h + 5
        img_top = y0 + row_header_h + col_header_h + row_pad // 2

        for p_idx, (p_label, p_bg, p_fg, p_img, p_size) in enumerate(panel_defs):
            cw = col_widths[p_idx]
            bw, _ = draw_badge(
                draw, px, panel_top, p_label, badge_font, p_bg, p_fg, pad_x=8, pad_y=2, radius=5
            )
            if p_size:
                sw, _ = text_size(draw, p_size, badge_font)
                if bw + sw + 10 <= cw:
                    draw_text_baseline(
                        draw,
                        px + cw - sw,
                        panel_top + 3,
                        p_size,
                        badge_font,
                        palette["muted"],
                    )

            ix = px + (cw - p_img.size[0]) // 2
            canvas.paste(p_img, (ix, img_top))
            draw.rectangle(
                (ix, img_top, ix + p_img.size[0] - 1, img_top + p_img.size[1] - 1),
                outline=palette["border"],
                width=1,
            )

            if p_idx < len(panel_defs) - 1:
                sep_x = px + cw + panel_gap // 2
                draw.line(
                    (sep_x, panel_top, sep_x, y1 - row_pad),
                    fill=palette["border"],
                    width=1,
                )
            px += cw + panel_gap

        cursor_y += box_h + row_gap
        row_summaries.append(
            {
                "label": pair.label,
                "target": pair.target,
                "route": pair.route,
                "theme": pair.theme,
                "viewport": pair.viewport,
                "status": status,
                "beforePath": str(pair.before_path.resolve()) if pair.before_path else "",
                "afterPath": str(pair.after_path.resolve()) if pair.after_path else "",
                **metrics,
            }
        )

    out_path.parent.mkdir(parents=True, exist_ok=True)
    canvas.save(out_path, format="PNG", optimize=True)
    return {
        "path": str(out_path.resolve()),
        "width": canvas_w,
        "height": canvas_h,
        "estTokens": estimate_image_tokens(canvas_w, canvas_h),
        "count": len(row_summaries),
        "title": title,
        "subtitle": subtitle,
        "rows": row_summaries,
    }


def _normalize_match_key(name: str) -> str:
    stem = Path(name).stem
    stripped = STRIP_SIDE_RE.sub("", stem)
    return (stripped or stem).lower()


def load_source_captures(source: Path) -> tuple[list[dict[str, Any]], dict[str, Any]]:
    resolved = source.resolve()
    meta_path: Path | None = None
    if resolved.is_file() and resolved.suffix.lower() == ".json":
        meta_path = resolved
    elif resolved.is_dir() and (resolved / "run_meta.json").is_file():
        meta_path = resolved / "run_meta.json"

    if meta_path is not None:
        meta = json.loads(meta_path.read_text(encoding="utf-8"))
        captures: list[dict[str, Any]] = []
        for t_entry in meta.get("targets") or []:
            target = str(t_entry.get("target", "")).lower()
            for cap in t_entry.get("captures") or []:
                if not cap.get("valid"):
                    continue
                p = Path(str(cap.get("path", "")))
                if not p.is_file():
                    alt = meta_path.parent / p.name
                    if alt.is_file():
                        p = alt
                    else:
                        continue
                captures.append(
                    {
                        "target": target,
                        "route": str(cap.get("route", "")),
                        "theme": str(cap.get("theme", "")),
                        "viewport": str(cap.get("viewport", "")),
                        "lang": str(cap.get("lang", "")),
                        "path": p.resolve(),
                        "key": (
                            target,
                            str(cap.get("route", "")),
                            str(cap.get("theme", "")),
                            str(cap.get("viewport", "")),
                        ),
                    }
                )
        return captures, {
            "sourcePath": str(meta_path),
            "gitCommit": str(meta.get("gitCommit", "")),
            "generatedAt": str(meta.get("generatedAt", "")),
            "mode": "meta",
        }

    if not resolved.is_dir():
        raise FileNotFoundError(f"capture source not found: {source}")

    captures = []
    for p in sorted(resolved.iterdir()):
        if not p.is_file() or p.suffix.lower() != ".png":
            continue
        if p.name.startswith(IGNORED_COLLAGE_PREFIXES):
            continue
        norm = _normalize_match_key(p.name)
        captures.append(
            {
                "target": "custom",
                "route": norm,
                "theme": "",
                "viewport": "",
                "lang": "",
                "path": p.resolve(),
                "key": ("custom", norm, "", ""),
            }
        )
    return captures, {
        "sourcePath": str(resolved),
        "gitCommit": "",
        "generatedAt": "",
        "mode": "directory",
    }


def format_capture_label(cap: dict[str, Any], include_target: bool = True) -> str:
    parts: list[str] = []
    target = cap.get("target", "")
    if include_target and target and target != "custom":
        parts.append(PLATFORM_LABELS.get(target, target))
    route = cap.get("route", "")
    if route:
        parts.append(route)
    details: list[str] = []
    theme = cap.get("theme", "")
    if theme:
        details.append(theme_label(theme))
    viewport = cap.get("viewport", "")
    if viewport:
        details.append(viewport)
    head = " · ".join(parts) if parts else Path(cap["path"]).stem
    if details:
        return f"{head}（{' · '.join(details)}）"
    return head


def match_before_after(
    before_caps: list[dict[str, Any]],
    after_caps: list[dict[str, Any]],
) -> list[ComparePair]:
    before_by_key: dict[tuple[str, str, str, str], dict[str, Any]] = {}
    before_by_stem: dict[str, dict[str, Any]] = {}
    for cap in before_caps:
        before_by_key[cap["key"]] = cap
        before_by_stem[_normalize_match_key(cap["path"].name)] = cap

    used_before: set[Path] = set()
    pairs: list[ComparePair] = []

    for acap in after_caps:
        bcap = before_by_key.get(acap["key"])
        if bcap is None:
            bcap = before_by_stem.get(_normalize_match_key(acap["path"].name))
        if bcap is not None and bcap["path"] not in used_before:
            used_before.add(bcap["path"])
            pairs.append(
                ComparePair(
                    label=format_capture_label(acap, include_target=True),
                    before_path=bcap["path"],
                    after_path=acap["path"],
                    target=acap["target"],
                    route=acap["route"],
                    theme=acap["theme"],
                    viewport=acap["viewport"],
                )
            )
        else:
            pairs.append(
                ComparePair(
                    label=format_capture_label(acap, include_target=True),
                    before_path=None,
                    after_path=acap["path"],
                    target=acap["target"],
                    route=acap["route"],
                    theme=acap["theme"],
                    viewport=acap["viewport"],
                )
            )

    for bcap in before_caps:
        if bcap["path"] in used_before:
            continue
        pairs.append(
            ComparePair(
                label=format_capture_label(bcap, include_target=True),
                before_path=bcap["path"],
                after_path=None,
                target=bcap["target"],
                route=bcap["route"],
                theme=bcap["theme"],
                viewport=bcap["viewport"],
            )
        )

    order_map = {t: idx for idx, t in enumerate(CANONICAL_PLATFORM_ORDER)}
    pairs.sort(key=lambda p: (order_map.get(p.target, 99), p.target, p.route, p.theme, p.viewport))
    return pairs


def _chunk_list(items: list[Any], max_size: int) -> list[list[Any]]:
    size = max(1, max_size)
    return [items[i : i + size] for i in range(0, len(items), size)]


def _pick_primary_cross_capture(caps: list[dict[str, Any]]) -> dict[str, Any]:
    for c in caps:
        if "wide" in str(c.get("viewport", "")).lower():
            return c
    return caps[0]


def _evaluate_pair_metrics(pair: ComparePair, threshold: int = 8) -> dict[str, Any]:
    b_ok = bool(pair.before_path and pair.before_path.is_file())
    a_ok = bool(pair.after_path and pair.after_path.is_file())
    if b_ok and a_ok:
        b_img = open_rgb(pair.before_path)
        a_img = open_rgb(pair.after_path)
        metrics, _ = compute_diff_metrics(b_img, a_img, threshold=threshold, build_heatmap=False)
        status = "matched"
    elif a_ok:
        a_img = open_rgb(pair.after_path)
        metrics = {
            "beforeSize": "",
            "afterSize": f"{a_img.size[0]}x{a_img.size[1]}",
            "sizeChanged": False,
            "changedPixels": 0,
            "totalPixels": a_img.size[0] * a_img.size[1],
            "diffPercent": None,
            "changed": True,
        }
        status = "added"
    elif b_ok:
        b_img = open_rgb(pair.before_path)
        metrics = {
            "beforeSize": f"{b_img.size[0]}x{b_img.size[1]}",
            "afterSize": "",
            "sizeChanged": False,
            "changedPixels": 0,
            "totalPixels": b_img.size[0] * b_img.size[1],
            "diffPercent": None,
            "changed": True,
        }
        status = "removed"
    else:
        metrics = {
            "beforeSize": "",
            "afterSize": "",
            "sizeChanged": False,
            "changedPixels": 0,
            "totalPixels": 0,
            "diffPercent": None,
            "changed": False,
        }
        status = "missing"
    return {
        "label": pair.label,
        "target": pair.target,
        "route": pair.route,
        "theme": pair.theme,
        "viewport": pair.viewport,
        "status": status,
        "beforePath": str(pair.before_path.resolve()) if b_ok and pair.before_path else "",
        "afterPath": str(pair.after_path.resolve()) if a_ok and pair.after_path else "",
        **metrics,
    }


def compose_from_meta(
    meta: dict[str, Any],
    out_dir: Path,
    *,
    baseline: Path | None = None,
    diff_panel: bool = False,
    only_changed: bool = False,
    with_cross: bool = False,
    max_rows: int = 4,
    max_grid_tiles: int = 6,
    tile_width: int = 760,
    bg_mode: str = "auto",
) -> dict[str, Any]:
    require_pillow()
    out_dir.mkdir(parents=True, exist_ok=True)

    current_caps: list[dict[str, Any]] = []
    caps_by_target: dict[str, list[dict[str, Any]]] = {}
    for t_entry in meta.get("targets") or []:
        target = str(t_entry.get("target", "")).lower()
        for cap in t_entry.get("captures") or []:
            if not cap.get("valid"):
                continue
            p = Path(str(cap.get("path", "")))
            if not p.is_file():
                continue
            rec = {
                "target": target,
                "route": str(cap.get("route", "")),
                "theme": str(cap.get("theme", "")),
                "viewport": str(cap.get("viewport", "")),
                "lang": str(cap.get("lang", "")),
                "path": p.resolve(),
                "key": (
                    target,
                    str(cap.get("route", "")),
                    str(cap.get("theme", "")),
                    str(cap.get("viewport", "")),
                ),
            }
            current_caps.append(rec)
            caps_by_target.setdefault(target, []).append(rec)

    ordered_targets = [t for t in CANONICAL_PLATFORM_ORDER if t in caps_by_target] + [
        t for t in caps_by_target if t not in CANONICAL_PLATFORM_ORDER
    ]
    git_commit = str(meta.get("gitCommit", "")).strip()
    subtitle_base = f"commit {git_commit}" if git_commit else ""

    compare_sheets: list[dict[str, Any]] = []
    baseline_info: dict[str, Any] | None = None
    compare_rows_all: list[dict[str, Any]] = []
    raw_token_paths: list[Path] = [c["path"] for c in current_caps]

    if baseline is not None:
        base_caps, base_meta = load_source_captures(baseline)
        pairs = match_before_after(base_caps, current_caps)
        raw_token_paths = []
        for pr in pairs:
            if pr.before_path and pr.before_path.is_file():
                raw_token_paths.append(pr.before_path)
            if pr.after_path and pr.after_path.is_file():
                raw_token_paths.append(pr.after_path)

        base_commit = base_meta.get("gitCommit", "")
        cmp_subtitle = (
            f"改前 {base_commit} → 改后 {git_commit}"
            if base_commit and git_commit
            else (f"改后 {git_commit}" if git_commit else "")
        )

        evaluated = [(pr, _evaluate_pair_metrics(pr)) for pr in pairs]
        compare_rows_all = [row for _, row in evaluated if row["status"] != "missing"]
        render_pairs = [
            pr
            for pr, row in evaluated
            if row["status"] != "missing" and (not only_changed or row.get("changed"))
        ]
        skipped_unchanged = sum(
            1
            for _, row in evaluated
            if row["status"] == "matched" and not row.get("changed") and only_changed
        )

        if render_pairs:
            if len(render_pairs) <= max_rows:
                sheet = render_compare_collage(
                    render_pairs,
                    out_dir / "compare_overview.png",
                    title="改前 vs 改后 视觉对比",
                    subtitle=cmp_subtitle,
                    tile_width=min(tile_width, 740),
                    bg_mode=bg_mode,
                    diff_panel=diff_panel,
                )
                sheet["scope"] = "overview"
                compare_sheets.append(sheet)
            else:
                pairs_by_target: dict[str, list[ComparePair]] = {}
                for pr in render_pairs:
                    pairs_by_target.setdefault(pr.target or "custom", []).append(pr)
                pair_targets = [
                    t for t in CANONICAL_PLATFORM_ORDER if t in pairs_by_target
                ] + [t for t in pairs_by_target if t not in CANONICAL_PLATFORM_ORDER]
                for tgt in pair_targets:
                    t_pairs = pairs_by_target[tgt]
                    t_label = PLATFORM_LABELS.get(tgt, tgt)
                    chunks = _chunk_list(t_pairs, max_rows)
                    for idx, chunk in enumerate(chunks, start=1):
                        suffix = f"_p{idx}" if len(chunks) > 1 else ""
                        page_note = f"（{idx}/{len(chunks)}）" if len(chunks) > 1 else ""
                        sheet = render_compare_collage(
                            chunk,
                            out_dir / f"compare_{sanitize_slug(tgt)}{suffix}.png",
                            title=f"{t_label} · 改前 vs 改后{page_note}",
                            subtitle=cmp_subtitle,
                            tile_width=min(tile_width, 740),
                            bg_mode=bg_mode,
                            diff_panel=diff_panel,
                        )
                        sheet["scope"] = tgt
                        compare_sheets.append(sheet)

        baseline_info = {
            **base_meta,
            "totalPairs": len(compare_rows_all),
            "changedCount": sum(1 for r in compare_rows_all if r.get("status") == "matched" and r.get("changed")),
            "unchangedCount": sum(1 for r in compare_rows_all if r.get("status") == "matched" and not r.get("changed")),
            "addedCount": sum(1 for r in compare_rows_all if r.get("status") == "added"),
            "removedCount": sum(1 for r in compare_rows_all if r.get("status") == "removed"),
            "onlyChanged": bool(only_changed),
            "omittedUnchanged": skipped_unchanged,
        }

    cross_sheets: list[dict[str, Any]] = []
    platform_sheets: dict[str, list[dict[str, Any]]] = {}
    covered_paths: set[Path] = set()

    if baseline is None or with_cross:
        route_theme_targets: dict[tuple[str, str], dict[str, list[dict[str, Any]]]] = {}
        for target in ordered_targets:
            for cap in caps_by_target[target]:
                key = (cap["route"], cap["theme"])
                route_theme_targets.setdefault(key, {}).setdefault(target, []).append(cap)

        routes_order = list(meta.get("routes") or [])
        themes_order = list(meta.get("themes") or [])
        cross_keys: list[tuple[str, str]] = [
            (r, th)
            for r in routes_order
            for th in themes_order
            if (r, th) in route_theme_targets and len(route_theme_targets[(r, th)]) >= 2
        ]
        for key, tmap in route_theme_targets.items():
            if len(tmap) >= 2 and key not in cross_keys:
                cross_keys.append(key)

        compact_all_into_one = (
            baseline is None
            and not with_cross
            and len(ordered_targets) >= 2
            and 2 <= len(current_caps) <= max_grid_tiles
        )

        if compact_all_into_one:
            items: list[GridItem] = []
            seen_in_compact: set[Path] = set()
            for route, theme in cross_keys:
                tmap = route_theme_targets[(route, theme)]
                t_list = [t for t in CANONICAL_PLATFORM_ORDER if t in tmap] + [
                    t for t in tmap if t not in CANONICAL_PLATFORM_ORDER
                ]
                for t in t_list:
                    for c in tmap[t]:
                        if c["path"] in seen_in_compact:
                            continue
                        seen_in_compact.add(c["path"])
                        items.append(
                            GridItem(
                                label=format_capture_label(c, include_target=True),
                                path=c["path"],
                            )
                        )
            for target in ordered_targets:
                for c in caps_by_target[target]:
                    if c["path"] in seen_in_compact:
                        continue
                    seen_in_compact.add(c["path"])
                    items.append(
                        GridItem(
                            label=format_capture_label(c, include_target=True),
                            path=c["path"],
                        )
                    )
            covered_paths.update(seen_in_compact)
            t_names = " vs ".join(PLATFORM_LABELS.get(t, t) for t in ordered_targets)
            cols_compact = len(ordered_targets) if len(items) % len(ordered_targets) == 0 and len(ordered_targets) <= 3 else 0
            sheet = render_grid_collage(
                items,
                out_dir / "cross_overview.png",
                title=f"跨端视觉回归总览（{t_names}）",
                subtitle=subtitle_base,
                cols=cols_compact,
                tile_width=tile_width,
                bg_mode=bg_mode,
            )
            sheet["targets"] = ordered_targets
            cross_sheets.append(sheet)
        else:
            for route, theme in cross_keys:
                tmap = route_theme_targets[(route, theme)]
                t_list = [t for t in CANONICAL_PLATFORM_ORDER if t in tmap] + [
                    t for t in tmap if t not in CANONICAL_PLATFORM_ORDER
                ]
                items = []
                for t in t_list:
                    chosen = _pick_primary_cross_capture(tmap[t])
                    covered_paths.add(chosen["path"])
                    vp = chosen.get("viewport", "")
                    lbl = PLATFORM_LABELS.get(t, t)
                    if vp:
                        lbl = f"{lbl} · {vp}"
                    items.append(GridItem(label=lbl, path=chosen["path"]))
                th_zh = theme_label(theme)
                t_names = " vs ".join(PLATFORM_LABELS.get(t, t) for t in t_list)
                fname = f"cross_{sanitize_slug(route)}_{sanitize_slug(theme or 'default')}.png"
                sheet = render_grid_collage(
                    items,
                    out_dir / fname,
                    title=f"跨端并排对比：{route}（{th_zh}）",
                    subtitle=f"{t_names}" + (f" · {subtitle_base}" if subtitle_base else ""),
                    cols=min(len(items), 3),
                    tile_width=tile_width,
                    bg_mode=bg_mode,
                )
                sheet["route"] = route
                sheet["theme"] = theme
                sheet["targets"] = t_list
                cross_sheets.append(sheet)

    if baseline is None:
        for target in ordered_targets:
            t_caps = [c for c in caps_by_target[target] if c["path"] not in covered_paths]
            if not t_caps:
                continue
            t_label = PLATFORM_LABELS.get(target, target)
            if len(t_caps) == 1:
                c = t_caps[0]
                platform_sheets[target] = [
                    {
                        "kind": "single",
                        "path": str(c["path"]),
                        "estTokens": estimate_file_tokens(c["path"]),
                        "title": format_capture_label(c, include_target=True),
                        "count": 1,
                        "items": [{"label": format_capture_label(c, include_target=False), "path": str(c["path"])}],
                    }
                ]
                continue
            chunks = _chunk_list(t_caps, max_grid_tiles)
            sheets_for_t: list[dict[str, Any]] = []
            for idx, chunk in enumerate(chunks, start=1):
                suffix = f"_p{idx}" if len(chunks) > 1 else ""
                page_note = f"（{idx}/{len(chunks)}）" if len(chunks) > 1 else ""
                items = [
                    GridItem(
                        label=format_capture_label(c, include_target=False),
                        path=c["path"],
                    )
                    for c in chunk
                ]
                sheet = render_grid_collage(
                    items,
                    out_dir / f"sheet_{sanitize_slug(target)}{suffix}.png",
                    title=f"{t_label} 回归拼图{page_note}",
                    subtitle=subtitle_base,
                    cols=0,
                    tile_width=tile_width,
                    bg_mode=bg_mode,
                )
                sheet["kind"] = "grid"
                sheets_for_t.append(sheet)
            platform_sheets[target] = sheets_for_t

    all_output_sheets = (
        compare_sheets
        + cross_sheets
        + [s for v in platform_sheets.values() for s in v]
    )
    raw_est_tokens = sum(estimate_file_tokens(p) for p in raw_token_paths)
    collage_est_tokens = sum(int(s.get("estTokens") or 0) for s in all_output_sheets)
    saved_pct = (
        round(max(0.0, (raw_est_tokens - collage_est_tokens) / float(raw_est_tokens) * 100.0), 1)
        if raw_est_tokens > 0
        else 0.0
    )

    return {
        "version": 1,
        "rawCount": len(raw_token_paths),
        "currentCount": len(current_caps),
        "collageCount": len(all_output_sheets),
        "tokenEstimate": {
            "rawImages": len(raw_token_paths),
            "rawEstTokens": raw_est_tokens,
            "collageImages": len(all_output_sheets),
            "collageEstTokens": collage_est_tokens,
            "savedPercent": saved_pct,
        },
        "baseline": baseline_info,
        "compareRows": compare_rows_all,
        "compareSheets": compare_sheets,
        "crossSheets": cross_sheets,
        "platformSheets": platform_sheets,
        "rawCaptures": [
            {
                "target": c["target"],
                "route": c["route"],
                "theme": c["theme"],
                "viewport": c["viewport"],
                "label": format_capture_label(c, include_target=True),
                "path": str(c["path"]),
            }
            for c in current_caps
        ],
    }


def parse_grid_arg(raw: str) -> GridItem:
    if "=" in raw:
        label, path_str = raw.split("=", 1)
        p = Path(path_str).expanduser()
        return GridItem(label=label.strip() or p.stem, path=p)
    p = Path(raw).expanduser()
    return GridItem(label=p.stem, path=p)


def parse_pair_arg(raw: str) -> ComparePair:
    label = ""
    body = raw
    if "=" in raw:
        maybe_label, rest = raw.split("=", 1)
        if "|" in rest or "::" in rest:
            label = maybe_label.strip()
            body = rest
    sep = "::" if "::" in body else "|"
    if sep not in body:
        raise ValueError(f"invalid --pair format (expected [label=]before|after): {raw}")
    left, right = body.split(sep, 1)
    before_p = Path(left.strip()).expanduser() if left.strip() else None
    after_p = Path(right.strip()).expanduser() if right.strip() else None
    if not label:
        ref = after_p or before_p
        label = _normalize_match_key(ref.name) if ref else "对比项"
    return ComparePair(label=label, before_path=before_p, after_path=after_p)


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(
        description="Compose visual regression screenshots into grids and Before/After comparison sheets"
    )
    sub = parser.add_subparsers(dest="cmd", required=True)

    p_grid = sub.add_parser("grid", help="Combine multiple screenshots into a labeled contact-sheet grid")
    p_grid.add_argument("--out", required=True, help="Output PNG path")
    p_grid.add_argument("--title", default="", help="Collage title")
    p_grid.add_argument("--subtitle", default="", help="Optional subtitle")
    p_grid.add_argument("--cols", type=int, default=0, help="Column count (0 = auto)")
    p_grid.add_argument("--tile-width", type=int, default=760, help="Max width per tile")
    p_grid.add_argument("--tile-height", type=int, default=680, help="Max height per tile")
    p_grid.add_argument("--bg", default="auto", choices=("auto", "dark", "light"))
    p_grid.add_argument("items", nargs="+", help="Image paths or 'Label=path.png'")

    p_cmp = sub.add_parser("compare", help="Create side-by-side Before vs After comparison sheet(s)")
    p_cmp.add_argument("--before", default="", help="Single Before PNG path")
    p_cmp.add_argument("--after", default="", help="Single After PNG path")
    p_cmp.add_argument("--label", default="", help="Row label for --before/--after")
    p_cmp.add_argument(
        "--pair",
        action="append",
        default=[],
        help="Repeatable '[label=]before.png|after.png' (or '::' separator)",
    )
    p_cmp.add_argument("--before-dir", default="", help="Baseline directory or run_meta.json")
    p_cmp.add_argument("--after-dir", default="", help="Current directory or run_meta.json")
    p_cmp.add_argument("--out", default="", help="Output PNG path (single-sheet mode)")
    p_cmp.add_argument("--out-dir", default="", help="Output directory (paginated/directory mode)")
    p_cmp.add_argument("--title", default="改前 vs 改后 视觉对比")
    p_cmp.add_argument("--subtitle", default="")
    p_cmp.add_argument("--max-rows", type=int, default=4, help="Max Before/After rows per sheet in --out-dir mode")
    p_cmp.add_argument("--tile-width", type=int, default=740)
    p_cmp.add_argument("--tile-height", type=int, default=640)
    p_cmp.add_argument("--bg", default="auto", choices=("auto", "dark", "light"))
    p_cmp.add_argument("--diff-panel", action="store_true", help="Include a 3rd pixel-diff highlight panel")
    p_cmp.add_argument("--only-changed", action="store_true", help="Skip rows with 0.00%% pixel diff")
    p_cmp.add_argument("--json", action="store_true", help="Print JSON summary")

    p_comp = sub.add_parser("compose", help="Generate full collage suite from ui-regress run_meta.json")
    p_comp.add_argument("--meta", required=True, help="Current run_meta.json path")
    p_comp.add_argument("--out-dir", required=True, help="Output directory for collage PNGs")
    p_comp.add_argument("--baseline", default="", help="Optional baseline directory or run_meta.json")
    p_comp.add_argument("--manifest", default="", help="Optional output path for collage_manifest.json")
    p_comp.add_argument("--diff-panel", action="store_true", help="Include pixel-diff panel in Before/After comparisons")
    p_comp.add_argument("--only-changed", action="store_true", help="Omit 0.00%% unchanged pairs from comparison images")
    p_comp.add_argument("--with-cross", action="store_true", help="Also emit cross-platform sheets in baseline mode")
    p_comp.add_argument("--max-rows", type=int, default=4)
    p_comp.add_argument("--max-grid-tiles", type=int, default=6)
    p_comp.add_argument("--tile-width", type=int, default=760)
    p_comp.add_argument("--bg", default="auto", choices=("auto", "dark", "light"))

    args = parser.parse_args(argv)
    require_pillow()

    if args.cmd == "grid":
        items = [parse_grid_arg(raw) for raw in args.items]
        summary = render_grid_collage(
            items,
            Path(args.out),
            title=args.title,
            subtitle=args.subtitle,
            cols=args.cols,
            tile_width=args.tile_width,
            tile_height=args.tile_height,
            bg_mode=args.bg,
        )
        print(json.dumps(summary, ensure_ascii=False))
        return 0

    if args.cmd == "compare":
        pairs: list[ComparePair] = []
        if args.before or args.after:
            bp = Path(args.before).expanduser() if args.before else None
            ap = Path(args.after).expanduser() if args.after else None
            lbl = args.label or (_normalize_match_key((ap or bp).name) if (ap or bp) else "对比")
            pairs.append(ComparePair(label=lbl, before_path=bp, after_path=ap))
        for raw_pair in args.pair:
            pairs.append(parse_pair_arg(raw_pair))
        if args.before_dir or args.after_dir:
            if not (args.before_dir and args.after_dir):
                raise SystemExit("ERROR: both --before-dir and --after-dir are required together")
            bcaps, _ = load_source_captures(Path(args.before_dir))
            acaps, _ = load_source_captures(Path(args.after_dir))
            pairs.extend(match_before_after(bcaps, acaps))

        if not pairs:
            raise SystemExit("ERROR: provide --before/--after, --pair, or --before-dir/--after-dir")

        if args.only_changed:
            pairs = [pr for pr in pairs if _evaluate_pair_metrics(pr).get("changed")]
            if not pairs:
                payload = {"sheets": [], "totalPairs": 0, "omittedAllUnchanged": True}
                if args.json:
                    print(json.dumps(payload, ensure_ascii=False))
                return 0

        if args.out:
            summary = render_compare_collage(
                pairs,
                Path(args.out),
                title=args.title,
                subtitle=args.subtitle,
                tile_width=args.tile_width,
                tile_height=args.tile_height,
                bg_mode=args.bg,
                diff_panel=bool(args.diff_panel),
            )
            if args.json:
                print(json.dumps(summary, ensure_ascii=False))
            else:
                print(summary["path"])
            return 0

        if not args.out_dir:
            raise SystemExit("ERROR: either --out or --out-dir is required")

        out_dir = Path(args.out_dir)
        out_dir.mkdir(parents=True, exist_ok=True)
        chunks = _chunk_list(pairs, args.max_rows)
        sheets: list[dict[str, Any]] = []
        for idx, chunk in enumerate(chunks, start=1):
            suffix = f"_{idx}" if len(chunks) > 1 else ""
            page_note = f"（{idx}/{len(chunks)}）" if len(chunks) > 1 else ""
            sheet = render_compare_collage(
                chunk,
                out_dir / f"compare{suffix}.png",
                title=f"{args.title}{page_note}",
                subtitle=args.subtitle,
                tile_width=args.tile_width,
                tile_height=args.tile_height,
                bg_mode=args.bg,
                diff_panel=bool(args.diff_panel),
            )
            sheets.append(sheet)
        payload = {"sheets": sheets, "totalPairs": len(pairs)}
        if args.json:
            print(json.dumps(payload, ensure_ascii=False))
        else:
            for s in sheets:
                print(s["path"])
        return 0

    if args.cmd == "compose":
        meta_data = json.loads(Path(args.meta).read_text(encoding="utf-8"))
        baseline_path = Path(args.baseline) if args.baseline else None
        manifest = compose_from_meta(
            meta_data,
            Path(args.out_dir),
            baseline=baseline_path,
            diff_panel=bool(args.diff_panel),
            only_changed=bool(args.only_changed),
            with_cross=bool(args.with_cross),
            max_rows=args.max_rows,
            max_grid_tiles=args.max_grid_tiles,
            tile_width=args.tile_width,
            bg_mode=args.bg,
        )
        if args.manifest:
            mpath = Path(args.manifest)
            mpath.parent.mkdir(parents=True, exist_ok=True)
            mpath.write_text(json.dumps(manifest, indent=2, ensure_ascii=False) + "\n", encoding="utf-8")
        print(json.dumps(manifest, ensure_ascii=False))
        return 0

    return 2


if __name__ == "__main__":
    raise SystemExit(main())
