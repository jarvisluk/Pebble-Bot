#!/usr/bin/env python3
"""Unit tests for pure-stdlib generate-win-syso.py and sync_icons.py --refresh-syso."""

from __future__ import annotations

import importlib.util
import subprocess
import sys
import unittest
from pathlib import Path

REPO_ROOT = Path(__file__).resolve().parent.parent


def _load_generate_win_syso():
    script_path = REPO_ROOT / "scripts" / "generate-win-syso.py"
    spec = importlib.util.spec_from_file_location("generate_win_syso", script_path)
    assert spec and spec.loader
    mod = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(mod)
    return mod


class GenerateWinSysoStdlibTest(unittest.TestCase):
    def test_decode_ico_frames_matches_committed_syso_bytes(self) -> None:
        mod = _load_generate_win_syso()
        ico_path = REPO_ROOT / "cmd" / "bot-hub-desktop" / "assets" / "app_icon.ico"
        frames = mod.decode_ico_frames(ico_path)
        self.assertGreater(len(frames), 0)
        self.assertEqual([s for s, _ in frames], list(mod.ICON_SIZES))

        major, minor, patch, build, version_str = mod._parse_version_tuple(REPO_ROOT)
        desktop_ver = mod.build_version_info(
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
        cli_ver = mod.build_version_info(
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

        rsrc_data, reloc_rvas = mod.build_rsrc_section(frames, version_info=desktop_ver)
        cli_rsrc_data, cli_reloc_rvas = mod.build_rsrc_section(None, version_info=cli_ver)
        expected = {
            "cmd/bot-hub-desktop/rsrc_windows_amd64.syso": mod.build_coff_syso(
                mod.IMAGE_FILE_MACHINE_AMD64, mod.IMAGE_REL_AMD64_ADDR32NB, rsrc_data, reloc_rvas
            ),
            "cmd/bot-hub-desktop/rsrc_windows_arm64.syso": mod.build_coff_syso(
                mod.IMAGE_FILE_MACHINE_ARM64, mod.IMAGE_REL_ARM64_ADDR32NB, rsrc_data, reloc_rvas
            ),
            "cmd/pebble/rsrc_windows_amd64.syso": mod.build_coff_syso(
                mod.IMAGE_FILE_MACHINE_AMD64, mod.IMAGE_REL_AMD64_ADDR32NB, cli_rsrc_data, cli_reloc_rvas
            ),
            "cmd/pebble/rsrc_windows_arm64.syso": mod.build_coff_syso(
                mod.IMAGE_FILE_MACHINE_ARM64, mod.IMAGE_REL_ARM64_ADDR32NB, cli_rsrc_data, cli_reloc_rvas
            ),
        }
        for rel, data in expected.items():
            actual = (REPO_ROOT / rel).read_bytes()
            self.assertEqual(actual, data, f"byte mismatch for {rel}")

    def test_verify_ico_frames_match_png(self) -> None:
        mod = _load_generate_win_syso()
        src_png = REPO_ROOT / "cmd" / "bot-hub-desktop" / "assets" / "app_icon.png"
        ico_path = REPO_ROOT / "cmd" / "bot-hub-desktop" / "assets" / "app_icon.ico"
        frames = mod.decode_ico_frames(ico_path)
        self.assertTrue(mod.verify_ico_frames_match_png(src_png, frames))
        # Missing size should fail even without PIL.
        self.assertFalse(mod.verify_ico_frames_match_png(src_png, frames[:-1]))
        try:
            import io
            from PIL import Image
        except ModuleNotFoundError:
            return
        # Mutated pixels in a frame should be detected as drift when PIL is installed.
        size0, png0 = frames[0]
        tampered = Image.new("RGBA", (size0, size0), (255, 0, 255, 255))
        buf = io.BytesIO()
        tampered.save(buf, format="PNG")
        bad_frames = [(size0, buf.getvalue()), *frames[1:]]
        self.assertFalse(mod.verify_ico_frames_match_png(src_png, bad_frames))

    def test_pure_stdlib_cli_checks(self) -> None:
        py = "/usr/bin/python3" if Path("/usr/bin/python3").is_file() else sys.executable
        for cmd in (
            [py, "scripts/generate-win-syso.py", "--check"],
            [py, "scripts/generate-win-syso.py", "--syso-only", "--check"],
            [py, "scripts/sync_icons.py", "--check"],
        ):
            res = subprocess.run(cmd, cwd=REPO_ROOT, capture_output=True, text=True)
            self.assertEqual(res.returncode, 0, f"{cmd} failed:\nstdout={res.stdout}\nstderr={res.stderr}")


if __name__ == "__main__":
    unittest.main()
