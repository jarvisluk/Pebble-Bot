#!/usr/bin/env python3
"""Generate Windows multi-size .ico and COFF .rsrc .syso files from app_icon.png."""

from __future__ import annotations

import io
import json
import os
import re
import struct
from pathlib import Path

ICON_SIZES = (16, 24, 32, 48, 64, 128, 256)
RT_ICON = 3
RT_GROUP_ICON = 14
RT_VERSION = 16
GROUP_ICON_ID = 3  # Loaded by both Windows Explorer and Wails v3 NewIconFromResource(hInst, 3)
VERSION_INFO_ID = 1
LANG_EN_US = 0x0409
CP_UNICODE = 0x04B0

IMAGE_FILE_MACHINE_AMD64 = 0x8664
IMAGE_FILE_MACHINE_ARM64 = 0xAA64
IMAGE_REL_AMD64_ADDR32NB = 0x0003
IMAGE_REL_ARM64_ADDR32NB = 0x0002
IMAGE_SCN_CNT_INITIALIZED_DATA = 0x00000040
IMAGE_SCN_MEM_READ = 0x40000000
IMAGE_SYM_CLASS_STATIC = 3


def encode_png_frames(src_png: Path) -> list[tuple[int, bytes]]:
    from PIL import Image

    img = Image.open(src_png).convert("RGBA")
    frames: list[tuple[int, bytes]] = []
    for size in ICON_SIZES:
        resized = img if img.size == (size, size) else img.resize((size, size), Image.Resampling.LANCZOS)
        buf = io.BytesIO()
        resized.save(buf, format="PNG", optimize=True)
        frames.append((size, buf.getvalue()))
    return frames


def verify_ico_frames_match_png(src_png: Path, frames: list[tuple[int, bytes]]) -> bool:
    """Verify ICO frames have all ICON_SIZES and (when PIL is available) match src_png pixels.

    Comparing decoded RGBA pixels instead of re-encoded PNG bytes avoids false drift across
    OSes/Pillow/zlib versions (e.g. macOS libz vs Linux zlib-ng) whose PNG compression differs
    even when every pixel is identical.
    """
    if [size for size, _ in frames] != list(ICON_SIZES):
        return False
    try:
        from PIL import Image, ImageChops
    except ModuleNotFoundError as exc:
        if exc.name == "PIL":
            return True
        raise
    src_img = Image.open(src_png).convert("RGBA")
    for size, png_bytes in frames:
        expected_img = src_img if src_img.size == (size, size) else src_img.resize((size, size), Image.Resampling.LANCZOS)
        try:
            actual_img = Image.open(io.BytesIO(png_bytes)).convert("RGBA")
        except Exception:
            return False
        if actual_img.size != (size, size):
            return False
        extrema = ImageChops.difference(actual_img, expected_img).getextrema()
        if max(hi for _, hi in extrema) > 1:
            return False
    return True


def decode_ico_frames(ico_path: Path) -> list[tuple[int, bytes]]:
    """Parse PNG frames out of an existing multi-size .ico file using pure stdlib."""
    data = ico_path.read_bytes()
    if len(data) < 6:
        raise ValueError(f"Invalid ICO header: {ico_path}")
    reserved, ico_type, count = struct.unpack_from("<HHH", data, 0)
    if reserved != 0 or ico_type != 1 or count == 0:
        raise ValueError(f"Unsupported ICO header ({reserved}, {ico_type}, {count}): {ico_path}")
    frames: list[tuple[int, bytes]] = []
    for idx in range(count):
        entry_off = 6 + idx * 16
        if entry_off + 16 > len(data):
            raise ValueError(f"Truncated ICO directory entry {idx}: {ico_path}")
        width, height, _colors, _reserved2, _planes, _bpp, byte_len, offset = struct.unpack_from(
            "<BBBBHHII", data, entry_off
        )
        size = 256 if width == 0 else width
        if height not in (0, width):
            raise ValueError(f"Non-square ICO frame {idx} ({width}x{height}): {ico_path}")
        if offset + byte_len > len(data):
            raise ValueError(f"Truncated ICO frame {idx} payload: {ico_path}")
        frames.append((size, data[offset : offset + byte_len]))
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


def _pad4(data: bytes) -> bytes:
    rem = len(data) & 3
    return data if rem == 0 else data + b"\x00" * (4 - rem)


def _utf16z(text: str) -> bytes:
    return (text + "\x00").encode("utf-16le")


def _version_block(key: str, value: bytes, w_type: int, value_len: int | None = None, children: list[bytes] | None = None) -> bytes:
    key_bytes = _utf16z(key)
    header = struct.pack("<HHH", 0, len(value) if value_len is None else value_len, w_type) + key_bytes
    body = _pad4(header)
    if value:
        body += value
    if children:
        for child in children:
            body = _pad4(body) + child
    return struct.pack("<H", len(body)) + body[2:]


def _parse_version_tuple(root: Path) -> tuple[int, int, int, int, str]:
    version_path = root / "version.json"
    version_str = "0.0.0"
    build = 0
    if version_path.is_file():
        data = json.loads(version_path.read_text(encoding="utf-8"))
        version_str = str(data.get("version") or "0.0.0").strip()
        try:
            build = int(data.get("build") or 0)
        except (TypeError, ValueError):
            build = 0
    nums = [int(x) for x in re.findall(r"\d+", version_str)[:3]]
    while len(nums) < 3:
        nums.append(0)
    major, minor, patch = (max(0, min(65535, n)) for n in nums)
    build = max(0, min(65535, build))
    return major, minor, patch, build, version_str


def build_version_info(
    *,
    major: int,
    minor: int,
    patch: int,
    build: int,
    product_name: str,
    company_name: str,
    file_description: str,
    internal_name: str,
    original_filename: str,
    product_version: str,
) -> bytes:
    """Build a Windows VS_VERSIONINFO (RT_VERSION) resource payload using pure stdlib."""
    file_version_str = f"{major}.{minor}.{patch}.{build}"
    fixed = struct.pack(
        "<13I",
        0xFEEF04BD,  # dwSignature
        0x00010000,  # dwStrucVersion
        (major << 16) | minor,  # dwFileVersionMS
        (patch << 16) | build,  # dwFileVersionLS
        (major << 16) | minor,  # dwProductVersionMS
        (patch << 16) | build,  # dwProductVersionLS
        0x3F,  # dwFileFlagsMask
        0,  # dwFileFlags
        0x00040004,  # dwFileOS = VOS_NT_WINDOWS32
        0x00000001,  # dwFileType = VFT_APP
        0,  # dwFileSubtype
        0,  # dwFileDateMS
        0,  # dwFileDateLS
    )
    entries = [
        ("CompanyName", company_name),
        ("FileDescription", file_description),
        ("FileVersion", file_version_str),
        ("InternalName", internal_name),
        ("OriginalFilename", original_filename),
        ("ProductName", product_name),
        ("ProductVersion", product_version),
    ]
    string_children = []
    for k, v in entries:
        v_bytes = _utf16z(v)
        string_children.append(_version_block(k, v_bytes, w_type=1, value_len=len(v_bytes) // 2))
    lang_cp_key = f"{LANG_EN_US:04X}{CP_UNICODE:04X}"
    string_table = _version_block(lang_cp_key, b"", w_type=1, children=string_children)
    string_file_info = _version_block("StringFileInfo", b"", w_type=1, children=[string_table])
    var_entry = _version_block("Translation", struct.pack("<HH", LANG_EN_US, CP_UNICODE), w_type=0)
    var_file_info = _version_block("VarFileInfo", b"", w_type=1, children=[var_entry])
    return _version_block("VS_VERSION_INFO", fixed, w_type=0, children=[string_file_info, var_file_info])


def build_rsrc_section(
    frames: list[tuple[int, bytes]] | None,
    version_info: bytes | None = None,
) -> tuple[bytes, list[int]]:
    """Build a 3-level Windows .rsrc section and return (section_bytes, data_entry_offsets)."""
    # Resource tree: type_id -> [(name_id, [(lang_id, payload)])]
    tree: list[tuple[int, list[tuple[int, list[tuple[int, bytes]]]]]] = []
    if frames:
        tree.append((RT_ICON, [(idx, [(LANG_EN_US, png)]) for idx, (_, png) in enumerate(frames, start=1)]))
        tree.append((RT_GROUP_ICON, [(GROUP_ICON_ID, [(LANG_EN_US, build_group_icon_data(frames))])]))
    if version_info is not None:
        tree.append((RT_VERSION, [(VERSION_INFO_ID, [(LANG_EN_US, version_info)])]))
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

    args = sys.argv[1:]
    check_only = "--check" in args
    syso_only = "--syso-only" in args
    root = Path(os.getcwd())
    desktop_dir = root / "cmd" / "bot-hub-desktop"
    assets_dir = desktop_dir / "assets"
    src_png = assets_dir / "app_icon.png"
    ico_path = assets_dir / "app_icon.ico"

    ico_pixel_drift = False
    if syso_only:
        if ico_path.is_file():
            frames = decode_ico_frames(ico_path)
        else:
            if not src_png.is_file():
                raise SystemExit(f"Missing {src_png}; run `swift scripts/generate-icons.swift` first.")
            frames = encode_png_frames(src_png)
    elif check_only:
        if not src_png.is_file():
            raise SystemExit(f"Missing {src_png}; run `swift scripts/generate-icons.swift` first.")
        if not ico_path.is_file():
            raise SystemExit(
                f"Windows icon/syso drift detected: {ico_path.relative_to(root)} "
                "(run `python3 scripts/generate-win-syso.py` to regenerate)"
            )
        frames = decode_ico_frames(ico_path)
        ico_pixel_drift = not verify_ico_frames_match_png(src_png, frames)
    else:
        if not src_png.is_file():
            raise SystemExit(f"Missing {src_png}; run `swift scripts/generate-icons.swift` first.")
        frames = encode_png_frames(src_png)

    ico_bytes = build_ico(frames)
    favicon_frames = [(size, png) for size, png in frames if size <= 64]
    favicon_ico_bytes = build_ico(favicon_frames)
    web_favicon_ico = root / "web" / "public" / "favicon.ico"
    site_favicon_ico = root / "site" / "favicon.ico"

    major, minor, patch, build, version_str = _parse_version_tuple(root)
    desktop_ver = build_version_info(
        major=major,
        minor=minor,
        patch=patch,
        build=build,
        product_name="Pebble",
        company_name="Pebble",
        file_description="Pebble Desktop",
        internal_name="Pebble",
        original_filename="Pebble.exe",
        product_version=version_str,
    )
    cli_ver = build_version_info(
        major=major,
        minor=minor,
        patch=patch,
        build=build,
        product_name="Pebble",
        company_name="Pebble",
        file_description="Pebble CLI",
        internal_name="pebble",
        original_filename="pebble.exe",
        product_version=version_str,
    )

    rsrc_data, reloc_rvas = build_rsrc_section(frames, version_info=desktop_ver)
    amd64_path = desktop_dir / "rsrc_windows_amd64.syso"
    arm64_path = desktop_dir / "rsrc_windows_arm64.syso"
    amd64_bytes = build_coff_syso(IMAGE_FILE_MACHINE_AMD64, IMAGE_REL_AMD64_ADDR32NB, rsrc_data, reloc_rvas)
    arm64_bytes = build_coff_syso(IMAGE_FILE_MACHINE_ARM64, IMAGE_REL_ARM64_ADDR32NB, rsrc_data, reloc_rvas)

    cli_dir = root / "cmd" / "pebble"
    cli_rsrc_data, cli_reloc_rvas = build_rsrc_section(None, version_info=cli_ver)
    cli_amd64_path = cli_dir / "rsrc_windows_amd64.syso"
    cli_arm64_path = cli_dir / "rsrc_windows_arm64.syso"
    cli_amd64_bytes = build_coff_syso(IMAGE_FILE_MACHINE_AMD64, IMAGE_REL_AMD64_ADDR32NB, cli_rsrc_data, cli_reloc_rvas)
    cli_arm64_bytes = build_coff_syso(IMAGE_FILE_MACHINE_ARM64, IMAGE_REL_ARM64_ADDR32NB, cli_rsrc_data, cli_reloc_rvas)

    syso_targets = [
        (amd64_path, amd64_bytes),
        (arm64_path, arm64_bytes),
        (cli_amd64_path, cli_amd64_bytes),
        (cli_arm64_path, cli_arm64_bytes),
    ]
    targets = (
        syso_targets
        if syso_only
        else [
            (ico_path, ico_bytes),
            (web_favicon_ico, favicon_ico_bytes),
            (site_favicon_ico, favicon_ico_bytes),
            *syso_targets,
        ]
    )

    if check_only:
        drifted = [
            str(path.relative_to(root))
            for path, expected in targets
            if not path.is_file() or path.read_bytes() != expected
        ]
        if ico_pixel_drift and str(ico_path.relative_to(root)) not in drifted:
            drifted.insert(0, str(ico_path.relative_to(root)))
        if drifted:
            hint = (
                "python3 scripts/generate-win-syso.py --syso-only"
                if syso_only
                else "python3 scripts/generate-win-syso.py"
            )
            raise SystemExit(
                "Windows icon/syso drift detected: "
                + ", ".join(drifted)
                + f" (run `{hint}` to regenerate)"
            )
        label = "Windows .syso assets match" if syso_only else "Windows .ico and .syso assets match"
        print(f"OK: {label} app_icon.png and version {version_str}.{build}")
        return

    if not syso_only:
        web_favicon_ico.parent.mkdir(parents=True, exist_ok=True)
        site_favicon_ico.parent.mkdir(parents=True, exist_ok=True)
    cli_dir.mkdir(parents=True, exist_ok=True)
    for path, expected in targets:
        path.write_bytes(expected)
    summary = ", ".join(f"{path.relative_to(root)} ({path.stat().st_size} bytes)" for path, _ in targets)
    print(f"Generated {summary}")


if __name__ == "__main__":
    main()
