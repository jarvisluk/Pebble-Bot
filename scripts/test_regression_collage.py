#!/usr/bin/env python3

from __future__ import annotations

import json
import os
import subprocess
import sys
import tempfile
import unittest
from pathlib import Path

from PIL import Image, ImageDraw

SCRIPTS_DIR = Path(__file__).resolve().parent
REPO_ROOT = SCRIPTS_DIR.parent
if str(SCRIPTS_DIR) not in sys.path:
    sys.path.insert(0, str(SCRIPTS_DIR))

import parallels_regress as pr
import regression_collage as rc
import regression_seed as rs


def _make_ui_png(
    path: Path,
    size: tuple[int, int] = (640, 400),
    bg: tuple[int, int, int] = (24, 26, 32),
    accent: tuple[int, int, int] = (59, 130, 246),
    pill_radius: int = 12,
    extra_box: bool = False,
) -> Path:
    img = Image.new("RGB", size, bg)
    draw = ImageDraw.Draw(img)
    w, h = size
    draw.rectangle((0, 0, w, 44), fill=(bg[0] + 12, bg[1] + 12, bg[2] + 14))
    draw.rounded_rectangle((24, 72, w - 24, 152), radius=pill_radius, fill=accent)
    draw.rounded_rectangle(
        (24, 176, w - 24, h - 32),
        radius=10,
        fill=(bg[0] + 18, bg[1] + 20, bg[2] + 24),
    )
    if extra_box:
        draw.rectangle((48, 210, min(w - 48, 280), min(h - 56, 300)), fill=(234, 179, 8))
    path.parent.mkdir(parents=True, exist_ok=True)
    img.save(path, format="PNG")
    return path


class RegressionCollageTests(unittest.TestCase):
    def test_grid_collage_handles_mixed_aspect_ratios(self) -> None:
        with tempfile.TemporaryDirectory() as td:
            root = Path(td)
            wide = _make_ui_png(root / "wide.png", (1440, 900), bg=(22, 24, 30))
            phone = _make_ui_png(root / "phone.png", (390, 844), bg=(22, 24, 30))
            out_png = root / "grid.png"

            res = rc.render_grid_collage(
                [
                    rc.GridItem(label="宽屏 · 深色", path=wide),
                    rc.GridItem(label="手机窄屏 · 深色", path=phone),
                ],
                out_png,
                title="Web 宽窄屏拼图",
                subtitle="commit abc1234",
            )
            self.assertTrue(out_png.is_file())
            self.assertEqual(res["count"], 2)
            with Image.open(out_png) as img:
                self.assertEqual(img.size, (res["width"], res["height"]))
                self.assertLessEqual(img.width, 1600)
                self.assertLessEqual(img.height, 900)
            self.assertGreater(res["estTokens"], 0)

    def test_compare_metrics_diff_panel_and_missing_sides(self) -> None:
        with tempfile.TemporaryDirectory() as td:
            root = Path(td)
            b_same = _make_ui_png(root / "b_same.png", (480, 320))
            a_same = _make_ui_png(root / "a_same.png", (480, 320))
            b_chg = _make_ui_png(root / "b_chg.png", (480, 320), extra_box=False)
            a_chg = _make_ui_png(root / "a_chg.png", (480, 340), extra_box=True)
            a_added = _make_ui_png(root / "a_added.png", (480, 320), bg=(245, 246, 248))

            out_two = root / "cmp_2col.png"
            res_two = rc.render_compare_collage(
                [
                    rc.ComparePair(label="无变化页面", before_path=b_same, after_path=a_same),
                    rc.ComparePair(label="有改动页面", before_path=b_chg, after_path=a_chg),
                    rc.ComparePair(label="新增页面", before_path=None, after_path=a_added),
                    rc.ComparePair(label="缺失页面", before_path=b_same, after_path=None),
                ],
                out_two,
            )
            self.assertTrue(out_two.is_file())
            rows = {r["label"]: r for r in res_two["rows"]}
            self.assertFalse(rows["无变化页面"]["changed"])
            self.assertEqual(rows["无变化页面"]["diffPercent"], 0.0)
            self.assertTrue(rows["有改动页面"]["changed"])
            self.assertTrue(rows["有改动页面"]["sizeChanged"])
            self.assertGreater(rows["有改动页面"]["diffPercent"], 0.0)
            self.assertEqual(rows["新增页面"]["status"], "added")
            self.assertEqual(rows["缺失页面"]["status"], "removed")

            out_three = root / "cmp_3col.png"
            res_three = rc.render_compare_collage(
                [rc.ComparePair(label="三栏差异", before_path=b_chg, after_path=a_chg)],
                out_three,
                diff_panel=True,
            )
            self.assertTrue(out_three.is_file())
            self.assertGreater(res_three["width"], res_two["width"])

    def test_compare_cli_directory_prefix_matching(self) -> None:
        with tempfile.TemporaryDirectory() as td:
            root = Path(td)
            bdir = root / "before"
            adir = root / "after"
            _make_ui_png(bdir / "before_chat_dark.png", extra_box=False)
            _make_ui_png(adir / "after_chat_dark.png", extra_box=True)
            _make_ui_png(adir / "after_new_modal.png", bg=(240, 242, 245))

            out_dir = root / "out"
            proc = subprocess.run(
                [
                    sys.executable,
                    str(SCRIPTS_DIR / "regression_collage.py"),
                    "compare",
                    "--before-dir",
                    str(bdir),
                    "--after-dir",
                    str(adir),
                    "--out-dir",
                    str(out_dir),
                    "--json",
                ],
                capture_output=True,
                text=True,
                check=True,
            )
            payload = json.loads(proc.stdout)
            self.assertEqual(payload["totalPairs"], 2)
            self.assertEqual(len(payload["sheets"]), 1)
            rows = payload["sheets"][0]["rows"]
            statuses = sorted(r["status"] for r in rows)
            self.assertEqual(statuses, ["added", "matched"])

    def test_compose_and_gallery_with_and_without_baseline(self) -> None:
        with tempfile.TemporaryDirectory() as td:
            root = Path(td)
            bdir = root / "before"
            adir = root / "after"

            b_mac = _make_ui_png(bdir / "macos_bot_dark.png", (800, 500), extra_box=False)
            b_ipad = _make_ui_png(bdir / "ipad_bot_dark.png", (760, 540), extra_box=False)
            a_mac_d = _make_ui_png(adir / "macos_bot_dark.png", (800, 500), extra_box=True)
            a_mac_l = _make_ui_png(adir / "macos_bot_light.png", (800, 500), bg=(244, 245, 248))
            a_ipad_d = _make_ui_png(adir / "ipad_bot_dark.png", (760, 540), extra_box=False)

            before_meta = {
                "url": "http://127.0.0.1:45100",
                "routes": ["bot/assistant"],
                "themes": ["dark"],
                "lang": "zh-CN",
                "gitCommit": "1111aaa",
                "generatedAt": "2026-12-14T10:00:00Z",
                "cleanupStatus": "ok",
                "targets": [
                    {
                        "target": "macos",
                        "status": "ok",
                        "reason": "",
                        "captures": [
                            {
                                "route": "bot/assistant",
                                "theme": "dark",
                                "lang": "zh-CN",
                                "viewport": "macOS window",
                                "path": str(b_mac),
                                "bytes": b_mac.stat().st_size,
                                "valid": True,
                                "error": "",
                            }
                        ],
                    },
                    {
                        "target": "ipad",
                        "status": "ok",
                        "reason": "",
                        "captures": [
                            {
                                "route": "bot/assistant",
                                "theme": "dark",
                                "lang": "zh-CN",
                                "viewport": "ipad simulator",
                                "path": str(b_ipad),
                                "bytes": b_ipad.stat().st_size,
                                "valid": True,
                                "error": "",
                            }
                        ],
                    },
                ],
            }
            (bdir / "run_meta.json").write_text(json.dumps(before_meta), encoding="utf-8")

            after_meta = {
                "url": "http://127.0.0.1:45101",
                "routes": ["bot/assistant"],
                "themes": ["dark", "light"],
                "lang": "zh-CN",
                "gitCommit": "2222bbb",
                "generatedAt": "2026-12-14T11:00:00Z",
                "cleanupStatus": "已清理",
                "targets": [
                    {
                        "target": "macos",
                        "status": "ok",
                        "reason": "",
                        "captures": [
                            {
                                "route": "bot/assistant",
                                "theme": "dark",
                                "lang": "zh-CN",
                                "viewport": "macOS window",
                                "path": str(a_mac_d),
                                "bytes": a_mac_d.stat().st_size,
                                "valid": True,
                                "error": "",
                            },
                            {
                                "route": "bot/assistant",
                                "theme": "light",
                                "lang": "zh-CN",
                                "viewport": "macOS window",
                                "path": str(a_mac_l),
                                "bytes": a_mac_l.stat().st_size,
                                "valid": True,
                                "error": "",
                            },
                        ],
                    },
                    {
                        "target": "ipad",
                        "status": "ok",
                        "reason": "",
                        "captures": [
                            {
                                "route": "bot/assistant",
                                "theme": "dark",
                                "lang": "zh-CN",
                                "viewport": "ipad simulator",
                                "path": str(a_ipad_d),
                                "bytes": a_ipad_d.stat().st_size,
                                "valid": True,
                                "error": "",
                            }
                        ],
                    },
                    {
                        "target": "android",
                        "status": "skipped",
                        "reason": "no online device",
                        "captures": [],
                    },
                ],
            }

            no_base_manifest = rc.compose_from_meta(after_meta, adir / "collages_nobase")
            self.assertEqual(no_base_manifest["rawCount"], 3)
            self.assertEqual(no_base_manifest["collageCount"], 1)
            self.assertEqual(len(no_base_manifest["crossSheets"]), 1)
            self.assertEqual(no_base_manifest["platformSheets"], {})
            self.assertGreater(no_base_manifest["tokenEstimate"]["savedPercent"], 40.0)

            md_nobase = rs.generate_gallery_markdown(after_meta, collage_manifest=no_base_manifest)
            self.assertIn("拼图画廊（`3` 张原图 → `1` 张拼图", md_nobase)
            self.assertIn("图片 Token 估算", md_nobase)
            self.assertIn("## 跨端并排对比（macOS vs iPadOS）", md_nobase)
            self.assertIn("cross_overview.png", md_nobase)
            self.assertIn("<details>", md_nobase)
            self.assertIn("no online device", md_nobase)
            self.assertNotIn("```carousel", md_nobase)

            with_base_manifest = rc.compose_from_meta(
                after_meta,
                adir / "collages_base",
                baseline=bdir,
            )
            self.assertEqual(len(with_base_manifest["compareSheets"]), 1)
            self.assertEqual(with_base_manifest["crossSheets"], [])
            self.assertEqual(with_base_manifest["collageCount"], 1)
            self.assertEqual(with_base_manifest["baseline"]["totalPairs"], 3)
            self.assertEqual(with_base_manifest["baseline"]["changedCount"], 1)
            self.assertEqual(with_base_manifest["baseline"]["unchangedCount"], 1)
            self.assertEqual(with_base_manifest["baseline"]["addedCount"], 1)
            self.assertGreater(with_base_manifest["tokenEstimate"]["savedPercent"], 40.0)

            md_base = rs.generate_gallery_markdown(after_meta, collage_manifest=with_base_manifest)
            self.assertIn("## 前后效果对比（Before vs After）", md_base)
            self.assertIn("compare_overview.png", md_base)
            self.assertIn("`1111aaa`", md_base)
            self.assertIn("有变动", md_base)
            self.assertIn("无变化", md_base)
            self.assertIn("新增", md_base)
            self.assertIn("no online device", md_base)

            only_chg_manifest = rc.compose_from_meta(
                after_meta,
                adir / "collages_changed",
                baseline=bdir,
                only_changed=True,
            )
            self.assertEqual(only_chg_manifest["baseline"]["omittedUnchanged"], 1)
            self.assertEqual(len(only_chg_manifest["compareSheets"][0]["rows"]), 2)
            self.assertEqual(len(only_chg_manifest["compareRows"]), 3)

    def test_ui_regress_persists_meta_builds_collages_and_supports_baseline(self) -> None:
        ui_sh = str(SCRIPTS_DIR / "ui-regress.sh")
        with tempfile.TemporaryDirectory(prefix="pebble-collage-e2e-") as td:
            root = Path(td)
            fake_bin = root / "bin"
            fake_bin.mkdir()
            before_png = _make_ui_png(root / "src_before.png", (420, 760), extra_box=False)
            after_png = _make_ui_png(root / "src_after.png", (420, 760), extra_box=True)

            fake_adb = fake_bin / "adb"
            fake_adb.write_text(
                f"""#!/usr/bin/env bash
set -euo pipefail
if [ "$1" = "devices" ]; then
  printf 'List of devices attached\\nemulator-5554\\tdevice\\n'
  exit 0
fi
if [ "$1" = "-s" ]; then
  shift 2
fi
case "$1" in
  shell)
    shift
    if [ "$*" = "pm list packages ai.pebble.android" ]; then
      echo "package:ai.pebble.android"
    fi
    ;;
  reverse)
    exit 0
    ;;
  exec-out)
    cat "$FAKE_ADB_PNG"
    ;;
esac
""",
                encoding="utf-8",
            )
            os.chmod(fake_adb, 0o755)

            env = dict(os.environ)
            env["PATH"] = f"{fake_bin}:{env.get('PATH', '')}"

            before_dir = root / "run_before"
            env_b = dict(env, FAKE_ADB_PNG=str(before_png))
            p1 = subprocess.run(
                [
                    ui_sh,
                    "--url",
                    "http://127.0.0.1:45988",
                    "--out",
                    str(before_dir),
                    "--targets",
                    "android",
                    "--routes",
                    "bot/assistant",
                    "--themes",
                    "dark,light",
                    "--settle-ms",
                    "50",
                ],
                cwd=REPO_ROOT,
                env=env_b,
                capture_output=True,
                text=True,
                check=False,
            )
            self.assertEqual(p1.returncode, 0, msg=p1.stderr)
            self.assertTrue((before_dir / "run_meta.json").is_file())
            self.assertTrue((before_dir / "collage_manifest.json").is_file())
            self.assertTrue((before_dir / "collages" / "sheet_android.png").is_file())
            md1 = (before_dir / "ui_regression_gallery.md").read_text(encoding="utf-8")
            self.assertIn("sheet_android.png", md1)
            self.assertIn("Collages generated", p1.stdout)

            after_dir = root / "run_after"
            env_a = dict(env, FAKE_ADB_PNG=str(after_png))
            p2 = subprocess.run(
                [
                    ui_sh,
                    "--url",
                    "http://127.0.0.1:45988",
                    "--out",
                    str(after_dir),
                    "--baseline",
                    str(before_dir),
                    "--targets",
                    "android",
                    "--routes",
                    "bot/assistant",
                    "--themes",
                    "dark,light",
                    "--settle-ms",
                    "50",
                ],
                cwd=REPO_ROOT,
                env=env_a,
                capture_output=True,
                text=True,
                check=False,
            )
            self.assertEqual(p2.returncode, 0, msg=p2.stderr)
            self.assertTrue((after_dir / "collages" / "compare_overview.png").is_file())
            md2 = (after_dir / "ui_regression_gallery.md").read_text(encoding="utf-8")
            self.assertIn("## 前后效果对比（Before vs After）", md2)
            self.assertIn("compare_overview.png", md2)

            raw_dir = root / "run_raw"
            p3 = subprocess.run(
                [
                    ui_sh,
                    "--url",
                    "http://127.0.0.1:45988",
                    "--out",
                    str(raw_dir),
                    "--no-collage",
                    "--targets",
                    "android",
                    "--routes",
                    "bot/assistant",
                    "--themes",
                    "dark,light",
                    "--settle-ms",
                    "50",
                ],
                cwd=REPO_ROOT,
                env=env_a,
                capture_output=True,
                text=True,
                check=False,
            )
            self.assertEqual(p3.returncode, 0, msg=p3.stderr)
            self.assertFalse((raw_dir / "collage_manifest.json").exists())
            md3 = (raw_dir / "ui_regression_gallery.md").read_text(encoding="utf-8")
            self.assertIn("android_bot_assistant_dark.png", md3)
            self.assertNotIn("sheet_android.png", md3)

    def test_parallels_gallery_builds_collage_when_collage_dir_given(self) -> None:
        with tempfile.TemporaryDirectory() as td:
            root = Path(td)
            p1 = _make_ui_png(root / "win_setup.png", (640, 400))
            p2 = _make_ui_png(root / "win_local.png", (640, 400), extra_box=True)
            rep = pr.TargetReport(
                target="windows",
                vm_name="Windows 11",
                vm_uuid="00000000-0000-0000-0000-000000000001",
                arch="arm64",
                initial_state="suspended",
                final_state="suspended",
                status="passed",
                checks=[
                    pr.CheckResult(
                        name="wails",
                        status="passed",
                        artifacts=[("Setup", str(p1)), ("Local", str(p2))],
                    )
                ],
            )
            md = pr.render_gallery_markdown(
                [rep],
                commit="abc1234",
                generated_at="2026-12-14T12:00:00Z",
                collage_dir=root / "collages",
            )
            self.assertTrue((root / "collages" / "sheet_parallels_windows.png").is_file())
            self.assertIn("sheet_parallels_windows.png", md)
            self.assertIn("<details>", md)


if __name__ == "__main__":
    unittest.main()
