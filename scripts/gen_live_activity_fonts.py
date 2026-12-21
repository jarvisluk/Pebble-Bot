#!/usr/bin/env python3
"""Generate deterministic non-numeric 1fps 3-dot trail TrueType fonts for PebbleLiveActivity.

Produces three single-dot layer fonts in apps/apple/PebbleLiveActivity/:
  - PebbleDotsBright.ttf (100% opacity dot per 1s frame)
  - PebbleDotsMid.ttf    (58% opacity trail dot per 1s frame)
  - PebbleDotsDim.ttf    (28% opacity base dot per 1s frame)

Mapping digit d in '0'..'9' (step = int(d) % 3) implements Option C (3-step trail):
  step 0 (0,3,6,9): [1.00, 0.28, 0.58] -> Bright=0, Dim=1, Mid=2
  step 1 (1,4,7):   [0.58, 1.00, 0.28] -> Mid=0, Bright=1, Dim=2
  step 2 (2,5,8):   [0.28, 0.58, 1.00] -> Dim=0, Mid=1, Bright=2

Metrics (UPM = 1000, ascender = 500, descender = -500, digit advanceWidth = 2500):
  - At fontSize = 10.0pt (Compact): cell = 25.0 x 10.0pt, dot = 5.5pt, gap = 3.5pt
  - At fontSize = 11.8pt (Expanded / Lock Screen): cell = 29.5 x 11.8pt, dot = 6.5pt, gap = 4.1pt
"""

from __future__ import annotations

import argparse
import math
import pathlib
import struct
import sys

UPM = 1000
ASCENDER = 500
DESCENDER = -500
DIGIT_ADVANCE = 2500
SEP_ADVANCE = 600
DOT_RADIUS = 275
DOT_CENTERS_X = (350, 1250, 2150)

SEPARATOR_CODEPOINTS = (
    0x0020,  # SPACE
    0x002D,  # HYPHEN-MINUS
    0x002E,  # FULL STOP
    0x003A,  # COLON
    0x00A0,  # NO-BREAK SPACE
    0x2007,  # FIGURE SPACE
    0x2009,  # THIN SPACE
    0x200E,  # LRM
    0x200F,  # RLM
    0x2026,  # HORIZONTAL ELLIPSIS
    0x2066,  # LRI
    0x2067,  # RLI
    0x2068,  # FSI
    0x2069,  # PDI
    0x2236,  # RATIO (used by localized Foundation timers)
    0xFF1A,  # FULLWIDTH COLON
)

FONTS = (
    ("PebbleDotsBright", lambda step: step),
    ("PebbleDotsMid", lambda step: (step + 2) % 3),
    ("PebbleDotsDim", lambda step: (step + 1) % 3),
)


def circle_glyph_bytes(cx: int, cy: int = 0, r: int = DOT_RADIUS) -> tuple[bytes, int, int, int, int]:
    """Build a clockwise 16-point quadratic Bezier TrueType simple glyph for a circle."""
    t = int(round(r * math.tan(math.pi / 8.0)))
    s = int(round(r * math.sqrt(0.5)))
    pts = [
        (cx, cy + r, True),
        (cx + t, cy + r, False),
        (cx + s, cy + s, True),
        (cx + r, cy + t, False),
        (cx + r, cy, True),
        (cx + r, cy - t, False),
        (cx + s, cy - s, True),
        (cx + t, cy - r, False),
        (cx, cy - r, True),
        (cx - t, cy - r, False),
        (cx - s, cy - s, True),
        (cx - r, cy - t, False),
        (cx - r, cy, True),
        (cx - r, cy + t, False),
        (cx - s, cy + s, True),
        (cx - t, cy + r, False),
    ]
    xs = [p[0] for p in pts]
    ys = [p[1] for p in pts]
    x_min, x_max = min(xs), max(xs)
    y_min, y_max = min(ys), max(ys)

    header = struct.pack(">hhhhh", 1, x_min, y_min, x_max, y_max)
    end_pts = struct.pack(">H", len(pts) - 1)
    instr_len = struct.pack(">H", 0)
    flags = bytes(0x01 if on_curve else 0x00 for _, _, on_curve in pts)

    x_deltas = bytearray()
    prev_x = 0
    for x, _, _ in pts:
        x_deltas += struct.pack(">h", x - prev_x)
        prev_x = x

    y_deltas = bytearray()
    prev_y = 0
    for _, y, _ in pts:
        y_deltas += struct.pack(">h", y - prev_y)
        prev_y = y

    raw = header + end_pts + instr_len + flags + bytes(x_deltas) + bytes(y_deltas)
    if len(raw) % 2:
        raw += b"\x00"
    return raw, x_min, y_min, x_max, y_max


def build_cmap_format4(mapping: dict[int, int]) -> bytes:
    items = sorted(mapping.items())
    segments: list[tuple[int, int, int]] = []
    for cp, gid in items:
        if segments and cp == segments[-1][1] + 1 and gid - cp == segments[-1][2]:
            start, _, delta = segments[-1]
            segments[-1] = (start, cp, delta)
        else:
            segments.append((cp, cp, gid - cp))
    segments.append((0xFFFF, 0xFFFF, 1))

    seg_count = len(segments)
    seg_count_x2 = seg_count * 2
    max_pow2 = 1 << int(math.floor(math.log2(seg_count)))
    search_range = 2 * max_pow2
    entry_selector = int(math.floor(math.log2(max_pow2)))
    range_shift = seg_count_x2 - search_range

    end_code = b"".join(struct.pack(">H", e) for _, e, _ in segments)
    reserved_pad = struct.pack(">H", 0)
    start_code = b"".join(struct.pack(">H", s) for s, _, _ in segments)
    id_delta = b"".join(struct.pack(">H", d & 0xFFFF) for _, _, d in segments)
    id_range_offset = b"\x00\x00" * seg_count

    sub_body = (
        struct.pack(">HHHH", seg_count_x2, search_range, entry_selector, range_shift)
        + end_code
        + reserved_pad
        + start_code
        + id_delta
        + id_range_offset
    )
    subtable = struct.pack(">HHH", 4, 6 + len(sub_body), 0) + sub_body

    # Emit Unicode (0, 3) and Windows BMP (3, 1) records pointing to the same format 4 subtable.
    cmap_header = struct.pack(">HH", 0, 2)
    offset = 4 + 2 * 8
    records = struct.pack(">HHI", 0, 3, offset) + struct.pack(">HHI", 3, 1, offset)
    return cmap_header + records + subtable


def build_name_table(family_name: str) -> bytes:
    entries = [
        (1, family_name),        # Font Family
        (2, "Regular"),          # Font Subfamily
        (3, f"1.0;{family_name}"),
        (4, family_name),        # Full Font Name
        (5, "Version 1.0"),
        (6, family_name),        # PostScript Name (must match UIFont / SwiftUI .custom name)
    ]
    records: list[tuple[int, int, int, int, bytes]] = []
    for name_id, text in entries:
        u16 = text.encode("utf-16-be")
        records.append((1, 0, 0, name_id, text.encode("ascii")))       # Macintosh Roman English
        records.append((3, 1, 0x0409, name_id, u16))                   # Windows Unicode BMP en-US
    records.sort(key=lambda r: (r[0], r[1], r[2], r[3]))

    string_storage = bytearray()
    record_headers = bytearray()
    for plat_id, enc_id, lang_id, name_id, payload in records:
        off = len(string_storage)
        string_storage += payload
        record_headers += struct.pack(">HHHHHH", plat_id, enc_id, lang_id, name_id, len(payload), off)

    storage_offset = 6 + len(record_headers)
    return struct.pack(">HHH", 0, len(records), storage_offset) + bytes(record_headers) + bytes(string_storage)


def calc_checksum(data: bytes) -> int:
    if len(data) % 4:
        data = data + b"\x00" * (4 - (len(data) % 4))
    total = 0
    for (word,) in struct.iter_unpack(">I", data):
        total = (total + word) & 0xFFFFFFFF
    return total


def build_ttf(family_name: str, dot_selector) -> bytes:
    # GID 0: .notdef (empty)
    # GID 1: space/separators (empty)
    # GID 2..11: digits '0'..'9'
    glyph_blobs: list[bytes] = [b"", b""]
    hmtx_entries: list[tuple[int, int]] = [(DIGIT_ADVANCE, 0), (SEP_ADVANCE, 0)]
    all_bboxes: list[tuple[int, int, int, int]] = []

    for digit in range(10):
        dot_idx = dot_selector(digit % 3)
        cx = DOT_CENTERS_X[dot_idx]
        g_bytes, x0, y0, x1, y1 = circle_glyph_bytes(cx)
        glyph_blobs.append(g_bytes)
        hmtx_entries.append((DIGIT_ADVANCE, x0))
        all_bboxes.append((x0, y0, x1, y1))

    num_glyphs = len(glyph_blobs)
    font_xmin = min(b[0] for b in all_bboxes)
    font_ymin = min(b[1] for b in all_bboxes)
    font_xmax = max(b[2] for b in all_bboxes)
    font_ymax = max(b[3] for b in all_bboxes)

    glyf_data = bytearray()
    loca_offsets: list[int] = []
    for blob in glyph_blobs:
        loca_offsets.append(len(glyf_data))
        glyf_data += blob
        if len(glyf_data) % 4:
            glyf_data += b"\x00" * (4 - (len(glyf_data) % 4))
    loca_offsets.append(len(glyf_data))
    loca_data = b"".join(struct.pack(">I", off) for off in loca_offsets)

    cmap_map: dict[int, int] = {cp: 1 for cp in SEPARATOR_CODEPOINTS}
    for base_cp in (0x0030, 0x0660, 0x06F0, 0x0966, 0xFF10):
        for digit in range(10):
            cmap_map[base_cp + digit] = 2 + digit
    cmap_data = build_cmap_format4(cmap_map)

    # Fixed deterministic timestamp (2026-01-01T00:00:00Z in Mac epoch 1904-01-01 = 3849984000)
    mac_epoch_ts = 3849984000
    head_data = struct.pack(
        ">IIIIHHIIIIhhhhHHhhh",
        0x00010000,    # major/minor version 1.0
        0x00010000,    # fontRevision 1.0
        0,             # checkSumAdjustment placeholder
        0x5F0F3CF5,    # magicNumber
        0x000B,        # flags
        UPM,           # unitsPerEm
        0, mac_epoch_ts,
        0, mac_epoch_ts,
        font_xmin,
        font_ymin,
        font_xmax,
        font_ymax,
        0,             # macStyle
        8,             # lowestRecPPEM
        2,             # fontDirectionHint
        1,             # indexToLocFormat = 1 (uint32 loca)
        0,             # glyphDataFormat
    )

    max_advance = max(adv for adv, _ in hmtx_entries)
    min_lsb = min(lsb for _, lsb in hmtx_entries)
    min_rsb = min(DIGIT_ADVANCE - b[2] for b in all_bboxes)
    max_extent = font_xmax

    hhea_data = struct.pack(
        ">IhhhHhhhHHHHHHHHH",
        0x00010000,    # version 1.0
        ASCENDER,
        DESCENDER,
        0,             # lineGap
        max_advance,
        min_lsb,
        min_rsb,
        max_extent,
        1, 0, 0,       # vertical caret
        0, 0, 0, 0,    # reserved
        0,             # metricDataFormat
        num_glyphs,    # numberOfHMetrics
    )

    hmtx_data = b"".join(struct.pack(">Hh", adv, lsb) for adv, lsb in hmtx_entries)

    maxp_data = struct.pack(
        ">IH" + "H" * 13,
        0x00010000,    # version 1.0
        num_glyphs,
        16,            # maxPoints (16 pts per circle)
        1,             # maxContours
        0, 0,          # composite pts/contours
        1,             # maxZones
        0,             # maxTwilightPoints
        0,             # maxStorage
        0,             # maxFunctionDefs
        0,             # maxInstructionDefs
        0,             # maxStackElements
        0,             # maxSizeOfInstructions
        0,             # maxComponentElements
        0,             # maxComponentDepth
    )

    panose = bytes([2, 0, 5, 9, 0, 0, 0, 0, 0, 0])
    os2_data = struct.pack(
        ">HhHHHhhhhhhhhhhh10sIIII4sHHHhhhHHIIhhHHH",
        4,                  # version 4
        DIGIT_ADVANCE,      # xAvgCharWidth
        400,                # usWeightClass (Regular)
        5,                  # usWidthClass (Medium)
        0,                  # fsType (Installable)
        650, 600, 0, 75,    # subscript
        650, 600, 0, 350,   # superscript
        50, 250,            # strikeout
        0,                  # sFamilyClass
        panose,
        0x00000001, 0, 0, 0,  # ulUnicodeRange1..4
        b"PEBL",            # achVendID
        0x0040,             # fsSelection (REGULAR)
        0x0020,             # usFirstCharIndex
        0xFF1A,             # usLastCharIndex
        ASCENDER,           # sTypoAscender
        DESCENDER,          # sTypoDescender
        0,                  # sTypoLineGap
        ASCENDER,           # usWinAscent
        abs(DESCENDER),     # usWinDescent
        0x00000001, 0,      # ulCodePageRange1..2
        550,                # sxHeight
        550,                # sCapHeight
        0,                  # usDefaultChar
        0x0020,             # usBreakChar
        1,                  # usMaxContext
    )

    post_data = struct.pack(
        ">IIhhIIIII",
        0x00030000,    # format 3.0 (32 bytes total)
        0,             # italicAngle (Fixed)
        -100,          # underlinePosition
        50,            # underlineThickness
        1,             # isFixedPitch
        0, 0, 0, 0,
    )

    name_data = build_name_table(family_name)

    tables: dict[bytes, bytes] = {
        b"OS/2": os2_data,
        b"cmap": cmap_data,
        b"glyf": bytes(glyf_data),
        b"head": head_data,
        b"hhea": hhea_data,
        b"hmtx": hmtx_data,
        b"loca": loca_data,
        b"maxp": maxp_data,
        b"name": name_data,
        b"post": post_data,
    }

    ordered_tags = sorted(tables.keys())
    num_tables = len(ordered_tags)
    max_pow2 = 1 << int(math.floor(math.log2(num_tables)))
    search_range = max_pow2 * 16
    entry_selector = int(math.floor(math.log2(max_pow2)))
    range_shift = num_tables * 16 - search_range

    sfnt_header = struct.pack(">IHHHH", 0x00010000, num_tables, search_range, entry_selector, range_shift)
    directory_size = 12 + num_tables * 16

    body = bytearray()
    dir_entries = bytearray()
    head_offset_in_file = 0

    for tag in ordered_tags:
        raw = tables[tag]
        tbl_offset = directory_size + len(body)
        if tag == b"head":
            head_offset_in_file = tbl_offset
        csum = calc_checksum(raw)
        dir_entries += struct.pack(">4sIII", tag, csum, tbl_offset, len(raw))
        body += raw
        if len(body) % 4:
            body += b"\x00" * (4 - (len(body) % 4))

    full = bytearray(sfnt_header + dir_entries + body)
    adj = (0xB1B0AFBA - calc_checksum(bytes(full))) & 0xFFFFFFFF
    struct.pack_into(">I", full, head_offset_in_file + 8, adj)
    return bytes(full)


def main() -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument(
        "--out-dir",
        default="apps/apple/PebbleLiveActivity",
        help="Output directory for PebbleDots*.ttf",
    )
    parser.add_argument(
        "--check",
        action="store_true",
        help="Verify existing TTF files match deterministic output byte-for-byte",
    )
    args = parser.parse_args()

    repo_root = pathlib.Path(__file__).resolve().parent.parent
    out_dir = pathlib.Path(args.out_dir)
    if not out_dir.is_absolute():
        out_dir = repo_root / out_dir

    if not args.check:
        out_dir.mkdir(parents=True, exist_ok=True)

    for family_name, selector in FONTS:
        expected = build_ttf(family_name, selector)
        target = out_dir / f"{family_name}.ttf"
        if args.check:
            if not target.exists():
                print(f"MISSING: {target}", file=sys.stderr)
                return 1
            actual = target.read_bytes()
            if actual != expected:
                print(f"DRIFT: {target} ({len(actual)}B != expected {len(expected)}B)", file=sys.stderr)
                return 1
        else:
            target.write_bytes(expected)
            print(f"Wrote {target} ({len(expected)} bytes)")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
