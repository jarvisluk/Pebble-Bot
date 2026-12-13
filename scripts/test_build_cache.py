from __future__ import annotations

import os
import shutil
import subprocess
import sys
import tempfile
import time
import unittest
from pathlib import Path

SCRIPTS_DIR = Path(__file__).resolve().parent
BUILD_CACHE = SCRIPTS_DIR / "build-cache.py"


def run_git(repo: Path, *args: str) -> str:
    env = os.environ.copy()
    env["GIT_CONFIG_GLOBAL"] = os.devnull
    env["GIT_CONFIG_NOSYSTEM"] = "1"
    env.setdefault("GIT_AUTHOR_NAME", "Test")
    env.setdefault("GIT_AUTHOR_EMAIL", "test@example.com")
    env.setdefault("GIT_COMMITTER_NAME", "Test")
    env.setdefault("GIT_COMMITTER_EMAIL", "test@example.com")
    res = subprocess.run(
        ["git", "-C", str(repo), "-c", "commit.gpgsign=false", *args],
        env=env,
        capture_output=True,
        text=True,
        check=True,
    )
    return res.stdout.strip()


class BuildCacheTests(unittest.TestCase):
    def _init_repo(self, path: Path) -> None:
        path.mkdir(parents=True, exist_ok=True)
        run_git(path, "init", "-q")
        run_git(path, "config", "user.name", "Test")
        run_git(path, "config", "user.email", "test@example.com")
        (path / "pkg").mkdir()
        (path / "pkg" / "main.go").write_text("package main\nfunc main() {}\n", encoding="utf-8")
        (path / "other").mkdir()
        (path / "other" / "doc.md").write_text("hello\n", encoding="utf-8")
        (path / ".gitignore").write_text("dist/\n", encoding="utf-8")
        run_git(path, "add", ".")
        run_git(path, "commit", "-q", "-m", "chore: init")

    def _run_cache(self, *args: str, env_extra: dict[str, str] | None = None) -> subprocess.CompletedProcess:
        env = os.environ.copy()
        if env_extra:
            env.update(env_extra)
        return subprocess.run(
            [sys.executable, str(BUILD_CACHE), *args],
            env=env,
            capture_output=True,
            text=True,
        )

    def test_cross_worktree_key_stability_and_dirty_invalidation(self) -> None:
        with tempfile.TemporaryDirectory(prefix="pebble-bcache-") as td:
            root_a = Path(td) / "worktree-alpha"
            root_b = Path(td) / "worktree-beta-longer-name"
            self._init_repo(root_a)
            run_git(root_a, "worktree", "add", "-q", "--detach", str(root_b), "HEAD")

            ka = self._run_cache("key", "--root", str(root_a), "--namespace", "go", "--git-path", "pkg").stdout.strip()
            kb = self._run_cache("key", "--root", str(root_b), "--namespace", "go", "--git-path", "pkg").stdout.strip()
            self.assertEqual(len(ka), 64)
            self.assertEqual(ka, kb, "identical git subtrees across different worktree paths must share one cache key")

            (root_b / "other" / "doc.md").write_text("changed unrelated dir\n", encoding="utf-8")
            run_git(root_b, "add", "other/doc.md")
            run_git(root_b, "commit", "-q", "-m", "chore: unrelated")
            kb_unrelated = self._run_cache("key", "--root", str(root_b), "--namespace", "go", "--git-path", "pkg").stdout.strip()
            self.assertEqual(ka, kb_unrelated, "committing unrelated directory must not invalidate pkg key")

            (root_b / "pkg" / "main.go").write_text("package main\nfunc main() { println(1) }\n", encoding="utf-8")
            kb_dirty = self._run_cache("key", "--root", str(root_b), "--namespace", "go", "--git-path", "pkg").stdout.strip()
            self.assertNotEqual(ka, kb_dirty, "dirty tracked file must invalidate key")

            (root_b / "pkg" / "main.go").write_text("package main\nfunc main() {}\n", encoding="utf-8")
            (root_b / "pkg" / "extra.go").write_text("package main\n", encoding="utf-8")
            kb_untracked = self._run_cache("key", "--root", str(root_b), "--namespace", "go", "--git-path", "pkg").stdout.strip()
            self.assertNotEqual(ka, kb_untracked, "untracked file must invalidate key")

            (root_b / "pkg" / "extra.go").unlink()
            (root_b / "dist").mkdir()
            (root_b / "dist" / "index.html").write_text("v1", encoding="utf-8")
            k_extra1 = self._run_cache("key", "--root", str(root_b), "--namespace", "go", "--git-path", "pkg", "--extra-path", "dist").stdout.strip()
            (root_b / "dist" / "index.html").write_text("v2", encoding="utf-8")
            k_extra2 = self._run_cache("key", "--root", str(root_b), "--namespace", "go", "--git-path", "pkg", "--extra-path", "dist").stdout.strip()
            self.assertNotEqual(k_extra1, k_extra2, "gitignored --extra-path content change must invalidate key")

    def test_store_fetch_stamp_tamper_force_and_lru_prune(self) -> None:
        with tempfile.TemporaryDirectory(prefix="pebble-bcache-io-") as td:
            cache_dir = Path(td) / "shared-cache"
            env = {"PEBBLE_BUILD_CACHE_DIR": str(cache_dir)}
            wt1 = Path(td) / "wt1"
            wt2 = Path(td) / "wt2"
            self._init_repo(wt1)
            run_git(wt1, "worktree", "add", "-q", "--detach", str(wt2), "HEAD")

            bin1 = wt1 / "bin" / "app"
            bin1.parent.mkdir(parents=True)
            bin1.write_bytes(b"binary-payload-v1")
            os.chmod(bin1, 0o755)
            stamp1 = wt1 / "build" / "app.stamp"

            miss = self._run_cache(
                "fetch", "--root", str(wt1), "--namespace", "bin-test", "--git-path", "pkg",
                "--output", "bin/app", "--stamp", "build/app.stamp", "--executable",
                env_extra=env,
            )
            self.assertNotEqual(miss.returncode, 0)

            store = self._run_cache(
                "store", "--root", str(wt1), "--namespace", "bin-test", "--git-path", "pkg",
                "--output", "bin/app", "--stamp", "build/app.stamp", "--max-entries", "2",
                env_extra=env,
            )
            self.assertEqual(store.returncode, 0, msg=store.stderr)

            hit_local = self._run_cache(
                "fetch", "--root", str(wt1), "--namespace", "bin-test", "--git-path", "pkg",
                "--output", "bin/app", "--stamp", "build/app.stamp", "--executable",
                env_extra=env,
            )
            self.assertEqual(hit_local.returncode, 0)
            self.assertIn("up-to-date", hit_local.stdout)

            bin1.write_bytes(b"corrupted")
            restored = self._run_cache(
                "fetch", "--root", str(wt1), "--namespace", "bin-test", "--git-path", "pkg",
                "--output", "bin/app", "--stamp", "build/app.stamp", "--executable",
                env_extra=env,
            )
            self.assertEqual(restored.returncode, 0)
            self.assertIn("restored from shared cache", restored.stdout)
            self.assertEqual(bin1.read_bytes(), b"binary-payload-v1")

            hit_wt2 = self._run_cache(
                "fetch", "--root", str(wt2), "--namespace", "bin-test", "--git-path", "pkg",
                "--output", "bin/app", "--stamp", "build/app.stamp", "--executable",
                env_extra=env,
            )
            self.assertEqual(hit_wt2.returncode, 0, msg=hit_wt2.stderr)
            self.assertEqual((wt2 / "bin" / "app").read_bytes(), b"binary-payload-v1")
            self.assertTrue(os.access(wt2 / "bin" / "app", os.X_OK))

            forced = self._run_cache(
                "fetch", "--root", str(wt2), "--namespace", "bin-test", "--git-path", "pkg",
                "--output", "bin/app", "--stamp", "build/app.stamp",
                env_extra={**env, "FORCE_REBUILD": "1"},
            )
            self.assertNotEqual(forced.returncode, 0)

            for i in range(4):
                out_dir = wt1 / "bundle"
                if out_dir.exists():
                    shutil.rmtree(out_dir)
                out_dir.mkdir()
                (out_dir / "index.html").write_text(f"v{i}", encoding="utf-8")
                time.sleep(0.02)
                self._run_cache(
                    "store", "--root", str(wt1), "--namespace", "dir-test", "--key", f"k{i}",
                    "--output", "bundle", "--stamp", "build/dir.stamp", "--sentinel", "index.html",
                    "--max-entries", "2",
                    env_extra=env,
                )
            remaining = [p.name for p in (cache_dir / "dir-test").iterdir() if not p.name.startswith(".")]
            self.assertEqual(len(remaining), 2)
            self.assertEqual(set(remaining), {"k2", "k3"})

    def test_tunnel_hash_independent_of_worktree_root_path(self) -> None:
        android_script = (SCRIPTS_DIR / "build-tunnel-android.sh").read_text(encoding="utf-8")
        ios_script = (SCRIPTS_DIR / "build-tunnel-ios.sh").read_text(encoding="utf-8")
        with tempfile.TemporaryDirectory(prefix="pebble-tunnel-wt-") as td:
            roots = [Path(td) / "wt-short", Path(td) / "wt-very-different-path-12345"]
            for root in roots:
                (root / "cmd" / "libbothub").mkdir(parents=True)
                (root / "internal" / "tunnel").mkdir(parents=True)
                (root / "internal" / "mesh").mkdir(parents=True)
                (root / "scripts").mkdir(parents=True)
                (root / "cmd" / "libbothub" / "main.go").write_text("package main\n", encoding="utf-8")
                (root / "internal" / "tunnel" / "t.go").write_text("package tunnel\n", encoding="utf-8")
                (root / "internal" / "mesh" / "m.go").write_text("package mesh\n", encoding="utf-8")
                (root / "go.mod").write_text("module test\n", encoding="utf-8")
                (root / "go.sum").write_text("", encoding="utf-8")
                (root / "scripts" / "build-tunnel-android.sh").write_text(android_script, encoding="utf-8")
                (root / "scripts" / "build-tunnel-ios.sh").write_text(ios_script, encoding="utf-8")
                (root / "scripts" / "go-build-tags.txt").write_text("ts_omit_aws\n", encoding="utf-8")

            android_harness = """
set -euo pipefail
ROOT="$1"
TAGS_FILE="$ROOT/scripts/go-build-tags.txt"
PREBUILT="/fake/ndk"
GO_TAGS="ts_omit_aws"
ABIS_NORM="arm64-v8a"
eval "$(awk '/^if command -v shasum/,/^}/' "$ROOT/scripts/build-tunnel-android.sh")"
compute_hash
"""
            ha1 = subprocess.run(["bash", "-c", android_harness, "--", str(roots[0])], capture_output=True, text=True, check=True).stdout.strip()
            ha2 = subprocess.run(["bash", "-c", android_harness, "--", str(roots[1])], capture_output=True, text=True, check=True).stdout.strip()
            self.assertEqual(len(ha1), 64)
            self.assertEqual(ha1, ha2, "Android tunnel hash must not depend on worktree absolute path")

            ios_harness = """
set -euo pipefail
ROOT="$1"
TAGS_FILE="$ROOT/scripts/go-build-tags.txt"
IOS_SDK="/fake/ios"
SIM_SDK="/fake/sim"
GO_TAGS="ts_omit_aws"
IOS_UNIVERSAL_SIM="1"
eval "$(awk '/^if command -v shasum/,/^}/' "$ROOT/scripts/build-tunnel-ios.sh")"
compute_hash
"""
            hi1 = subprocess.run(["bash", "-c", ios_harness, "--", str(roots[0])], capture_output=True, text=True, check=True).stdout.strip()
            hi2 = subprocess.run(["bash", "-c", ios_harness, "--", str(roots[1])], capture_output=True, text=True, check=True).stdout.strip()
            self.assertEqual(len(hi1), 64)
            self.assertEqual(hi1, hi2, "iOS tunnel hash must not depend on worktree absolute path")

    def test_build_gc_prunes_stale_caches_and_protects_active_worktrees(self) -> None:
        build_gc = SCRIPTS_DIR / "build-gc.py"
        with tempfile.TemporaryDirectory(prefix="pebble-gc-") as td:
            base = Path(td)
            tunnel_root = base / "tunnel"
            (tunnel_root / "ios" / "old1").mkdir(parents=True)
            (tunnel_root / "ios" / "old1" / "f").write_bytes(b"x" * 1024)
            time.sleep(0.02)
            (tunnel_root / "ios" / "old2").mkdir(parents=True)
            (tunnel_root / "ios" / "old2" / "f").write_bytes(b"x" * 1024)
            time.sleep(0.02)
            (tunnel_root / "ios" / "new1").mkdir(parents=True)
            (tunnel_root / "ios" / "new1" / "f").write_bytes(b"x" * 1024)

            (tunnel_root / "android" / "legacy-hash").mkdir(parents=True)
            (tunnel_root / "android" / "legacy-hash" / "f").write_bytes(b"x" * 1024)
            (tunnel_root / "android" / "abi-arm64-v8a-a").mkdir(parents=True)
            (tunnel_root / "android" / "abi-arm64-v8a-a" / "f").write_bytes(b"x" * 1024)
            time.sleep(0.02)
            (tunnel_root / "android" / "abi-arm64-v8a-b").mkdir(parents=True)
            (tunnel_root / "android" / "abi-arm64-v8a-b" / "f").write_bytes(b"x" * 1024)

            bcache = base / "bcache"
            for i in range(4):
                p = bcache / "macos-bundle-signed" / f"k{i}"
                p.mkdir(parents=True)
                (p / "payload").write_bytes(b"y" * 1024)
                time.sleep(0.02)

            main_repo = base / "main"
            wt_idle = base / "wt-idle"
            self._init_repo(main_repo)
            run_git(main_repo, "worktree", "add", "-q", "--detach", str(wt_idle), "HEAD")
            (wt_idle / "build" / "apple-mac").mkdir(parents=True)
            (wt_idle / "build" / "apple-mac" / "big.o").write_bytes(b"z" * 4096)
            (wt_idle / "build" / "darwin").mkdir(parents=True)
            (wt_idle / "build" / "darwin" / "Info.plist").write_text("keep", encoding="utf-8")

            dry = subprocess.run(
                [
                    sys.executable, str(build_gc),
                    "--root", str(main_repo),
                    "--tunnel-cache-dir", str(tunnel_root),
                    "--build-cache-dir", str(bcache),
                    "--skip-cas",
                    "--gradle-cache-dir", str(base / "no-gradle"),
                    "--tunnel-keep", "1",
                    "--min-idle-minutes", "0",
                    "--dry-run",
                ],
                capture_output=True,
                text=True,
                check=True,
            )
            self.assertIn("[dry-run]", dry.stdout)
            self.assertTrue((wt_idle / "build" / "apple-mac" / "big.o").exists())

            real = subprocess.run(
                [
                    sys.executable, str(build_gc),
                    "--root", str(main_repo),
                    "--tunnel-cache-dir", str(tunnel_root),
                    "--build-cache-dir", str(bcache),
                    "--skip-cas",
                    "--gradle-cache-dir", str(base / "no-gradle"),
                    "--tunnel-keep", "1",
                    "--min-idle-minutes", "0",
                ],
                capture_output=True,
                text=True,
                check=True,
            )
            self.assertEqual(real.returncode, 0)
            self.assertEqual([p.name for p in (tunnel_root / "ios").iterdir()], ["new1"])
            self.assertEqual([p.name for p in (tunnel_root / "android").iterdir()], ["abi-arm64-v8a-b"])
            self.assertEqual(len(list((bcache / "macos-bundle-signed").iterdir())), 2)
            self.assertFalse((wt_idle / "build" / "apple-mac").exists())
            self.assertTrue((wt_idle / "build" / "darwin" / "Info.plist").exists())


if __name__ == "__main__":
    unittest.main()
