#!/usr/bin/env python3
"""Generate Windows multi-size .ico and COFF .rsrc .syso files from app_icon.png."""

from __future__ import annotations

import io
import os
import struct
from pathlib import Path

from PIL import Image

ICON_SIZES = (16, 24, 32, 48, 64, 128, 256)
RT_ICON = 3
RT_GROUP_ICON = 14
GROUP_ICON_ID = 3  # Loaded by both Windows Explorer and Wails v3 NewIconFromResource(hInst, 3)
LANG_EN_US = 0x0409

IMAGE_FILE_MACHINE_AMD64 = 0x8664
IMAGE_FILE_MACHINE_ARM64 = 0xAA64
IMAGE_REL_AMD64_ADDR32NB = 0x0003
IMAGE_REL_ARM64_ADDR32NB = 0x0002
IMAGE_SCN_CNT_INITIALIZED_DATA = 0x00000040
IMAGE_SCN_MEM_READ = 0x40000000
IMAGE_SYM_CLASS_STATIC = 3


def encode_png_frames(src_png: Path) -> list[tuple[int, bytes]]:
    img = Image.open(src_png).convert("RGBA")
    frames: list[tuple[int, bytes]] = []
    for size in ICON_SIZES:
        resized = img if img.size == (size, size) else img.resize((size, size), Image.Resampling.LANCZOS)
        buf = io.BytesIO()
        resized.save(buf, format="PNG", optimize=True)
        frames.append((size, buf.getvalue()))
    return frames


def build_ico(frames: list[tuple[int, bytes]]) -> bytes:
    header = struct.pack("<HHH", 0, 1, len(frames))
    offset = 6 + 16 * len(frames)
    entries = bytearray()
    payloads = bytearray()
    for size, png in frames:
        dim = 0 if size >= 256 else size
        entries.extend(struct.pack("<BBBBHHII", dim, dim, 0, 0, 1, 32, len(png), offset))
        payloads.extend(png)
        offset += len(png)
    return header + bytes(entries) + bytes(payloads)


def build_group_icon_data(frames: list[tuple[int, bytes]]) -> bytes:
    out = bytearray(struct.pack("<HHH", 0, 1, len(frames)))
    for idx, (size, png) in enumerate(frames, start=1):
        dim = 0 if size >= 256 else size
        out.extend(struct.pack("<BBBBHHIH", dim, dim, 0, 0, 1, 32, len(png), idx))
    return bytes(out)


def align4(n: int) -> int:
    return (n + 3) & ~3


def build_rsrc_section(frames: list[tuple[int, bytes]]) -> tuple[bytes, list[int]]:
    """Build a 3-level Windows .rsrc section and return (section_bytes, data_entry_offsets)."""
    # Resource tree: type_id -> [(name_id, [(lang_id, payload)])]
    tree: list[tuple[int, list[tuple[int, list[tuple[int, bytes]]]]]] = [
        (RT_ICON, [(idx, [(LANG_EN_US, png)]) for idx, (_, png) in enumerate(frames, start=1)]),
        (RT_GROUP_ICON, [(GROUP_ICON_ID, [(LANG_EN_US, build_group_icon_data(frames))])]),
    ]
    tree.sort(key=lambda item: item[0])

    # Pre-compute sizes of directory tables and data entries.
    dir_header_size = 16
    dir_entry_size = 8
    data_entry_size = 16

    root_dir_size = dir_header_size + dir_entry_size * len(tree)
    type_dir_offsets: dict[int, int] = {}
    name_dir_offsets: dict[tuple[int, int], int] = {}
    data_entry_offsets: dict[tuple[int, int, int], int] = {}

    cursor = root_dir_size
    for type_id, names in tree:
        type_dir_offsets[type_id] = cursor
        cursor += dir_header_size + dir_entry_size * len(names)
    for type_id, names in tree:
        for name_id, langs in names:
            name_dir_offsets[(type_id, name_id)] = cursor
            cursor += dir_header_size + dir_entry_size * len(langs)
    for type_id, names in tree:
        for name_id, langs in names:
            for lang_id, _ in langs:
                data_entry_offsets[(type_id, name_id, lang_id)] = cursor
                cursor += data_entry_size

    cursor = align4(cursor)
    payload_offsets: dict[tuple[int, int, int], int] = {}
    for type_id, names in tree:
        for name_id, langs in names:
            for lang_id, payload in langs:
                payload_offsets[(type_id, name_id, lang_id)] = cursor
                cursor = align4(cursor + len(payload))

    buf = bytearray(cursor)
    reloc_rvas: list[int] = []

    def write_dir(offset: int, entries: list[tuple[int, int]]) -> None:
        struct.pack_into("<IIHHHH", buf, offset, 0, 0, 0, 0, 0, len(entries))
        pos = offset + dir_header_size
        for entry_id, target in entries:
            struct.pack_into("<II", buf, pos, entry_id, target)
            pos += dir_entry_size

    write_dir(0, [(type_id, type_dir_offsets[type_id] | 0x80000000) for type_id, _ in tree])
    for type_id, names in tree:
        write_dir(
            type_dir_offsets[type_id],
            [(name_id, name_dir_offsets[(type_id, name_id)] | 0x80000000) for name_id, _ in names],
        )
    for type_id, names in tree:
        for name_id, langs in names:
            write_dir(
                name_dir_offsets[(type_id, name_id)],
                [(lang_id, data_entry_offsets[(type_id, name_id, lang_id)]) for lang_id, _ in langs],
            )
    for type_id, names in tree:
        for name_id, langs in names:
            for lang_id, payload in langs:
                de_off = data_entry_offsets[(type_id, name_id, lang_id)]
                pl_off = payload_offsets[(type_id, name_id, lang_id)]
                struct.pack_into("<IIII", buf, de_off, pl_off, len(payload), 0, 0)
                reloc_rvas.append(de_off)
                buf[pl_off : pl_off + len(payload)] = payload

    return bytes(buf), reloc_rvas


def build_coff_syso(machine: int, reloc_type: int, rsrc_data: bytes, reloc_rvas: list[int]) -> bytes:
    header_size = 20
    section_header_size = 40
    raw_data_offset = header_size + section_header_size
    relocs_offset = raw_data_offset + len(rsrc_data)
    relocs_bytes = bytearray()
    for rva in reloc_rvas:
        relocs_bytes.extend(struct.pack("<IIH", rva, 0, reloc_type))
    symtab_offset = relocs_offset + len(relocs_bytes)

    coff_header = struct.pack(
        "<HHIIIHH",
        machine,
        1,  # NumberOfSections
        0,  # TimeDateStamp
        symtab_offset,
        1,  # NumberOfSymbols
        0,  # SizeOfOptionalHeader
        0,  # Characteristics
    )
    section_header = struct.pack(
        "<8sIIIIIIHHI",
        b".rsrc\x00\x00\x00",
        0,  # VirtualSize
        0,  # VirtualAddress
        len(rsrc_data),
        raw_data_offset,
        relocs_offset,
        0,  # PointerToLinenumbers
        len(reloc_rvas),
        0,  # NumberOfLinenumbers
        IMAGE_SCN_CNT_INITIALIZED_DATA | IMAGE_SCN_MEM_READ,
    )
    symbol_entry = struct.pack(
        "<8sIhHBB",
        b".rsrc\x00\x00\x00",
        0,  # Value
        1,  # SectionNumber (1-based)
        0,  # Type
        IMAGE_SYM_CLASS_STATIC,
        0,  # NumberOfAuxSymbols
    )
    string_table = struct.pack("<I", 4)
    return coff_header + section_header + rsrc_data + bytes(relocs_bytes) + symbol_entry + string_table


def main() -> None:
    import sys

    check_only = "--check" in sys.argv[1:]
    root = Path(os.getcwd())
    desktop_dir = root / "cmd" / "bot-hub-desktop"
    assets_dir = desktop_dir / "assets"
    src_png = assets_dir / "app_icon.png"
    if not src_png.is_file():
        raise SystemExit(f"Missing {src_png}; run `swift scripts/generate-icons.swift` first.")

    frames = encode_png_frames(src_png)
    ico_path = assets_dir / "app_icon.ico"
    ico_bytes = build_ico(frames)

    favicon_frames = [(size, png) for size, png in frames if size <= 64]
    favicon_ico_bytes = build_ico(favicon_frames)
    web_favicon_ico = root / "web" / "public" / "favicon.ico"
    site_favicon_ico = root / "site" / "favicon.ico"

    rsrc_data, reloc_rvas = build_rsrc_section(frames)
    amd64_path = desktop_dir / "rsrc_windows_amd64.syso"
    arm64_path = desktop_dir / "rsrc_windows_arm64.syso"
    amd64_bytes = build_coff_syso(IMAGE_FILE_MACHINE_AMD64, IMAGE_REL_AMD64_ADDR32NB, rsrc_data, reloc_rvas)
    arm64_bytes = build_coff_syso(IMAGE_FILE_MACHINE_ARM64, IMAGE_REL_ARM64_ADDR32NB, rsrc_data, reloc_rvas)

    targets = [
        (ico_path, ico_bytes),
        (web_favicon_ico, favicon_ico_bytes),
        (site_favicon_ico, favicon_ico_bytes),
        (amd64_path, amd64_bytes),
        (arm64_path, arm64_bytes),
    ]

    if check_only:
        drifted = [
            str(path.relative_to(root))
            for path, expected in targets
            if not path.is_file() or path.read_bytes() != expected
        ]
        if drifted:
            raise SystemExit(
                "Windows icon/syso drift detected: "
                + ", ".join(drifted)
                + " (run `python3 scripts/generate-win-syso.py` to regenerate)"
            )
        print("OK: Windows .ico and .syso assets match app_icon.png")
        return

    web_favicon_ico.parent.mkdir(parents=True, exist_ok=True)
    site_favicon_ico.parent.mkdir(parents=True, exist_ok=True)
    for path, expected in targets:
        path.write_bytes(expected)
    print(
        f"Generated {ico_path.relative_to(root)} ({ico_path.stat().st_size} bytes), "
        f"{web_favicon_ico.relative_to(root)} ({web_favicon_ico.stat().st_size} bytes), "
        f"{site_favicon_ico.relative_to(root)} ({site_favicon_ico.stat().st_size} bytes), "
        f"{amd64_path.relative_to(root)} ({amd64_path.stat().st_size} bytes), "
        f"{arm64_path.relative_to(root)} ({arm64_path.stat().st_size} bytes)"
    )


if __name__ == "__main__":
    main()
