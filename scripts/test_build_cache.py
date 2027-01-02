from __future__ import annotations
import os; import shutil; import subprocess; import sys; import tempfile; import time; import unittest; from pathlib import Path; SCRIPTS_DIR = Path(__file__).resolve().parent; BUILD_CACHE = SCRIPTS_DIR / "build-cache.py"
def run_git(repo: Path, *args: str) -> str:
    env = os.environ.copy(); env["GIT_CONFIG_GLOBAL"] = os.devnull; env["GIT_CONFIG_NOSYSTEM"] = "1"; env.setdefault("GIT_AUTHOR_NAME", "Test"); env.setdefault("GIT_AUTHOR_EMAIL", "test@example.com"); env.setdefault("GIT_COMMITTER_NAME", "Test")
    env.setdefault("GIT_COMMITTER_EMAIL", "test@example.com"); res = subprocess.run(["git", "-C", str(repo), "-c", "commit.gpgsign=false", *args], env=env, capture_output=True, text=True, check=True); return res.stdout.strip()
class BuildCacheTests(unittest.TestCase):
    def _init_repo(self, path: Path) -> None:
        path.mkdir(parents=True, exist_ok=True); run_git(path, "init", "-q"); run_git(path, "config", "user.name", "Test"); run_git(path, "config", "user.email", "test@example.com"); (path / "pkg").mkdir()
        (path / "pkg" / "main.go").write_text("package main\nfunc main() {}\n", encoding="utf-8"); (path / "other").mkdir(); (path / "other" / "doc.md").write_text("hello\n", encoding="utf-8"); (path / ".gitignore").write_text("dist/\n", encoding="utf-8")
        run_git(path, "add", "."); run_git(path, "commit", "-q", "-m", "chore: init")
    def _run_cache(self, *args: str, env_extra: dict[str, str] | None = None) -> subprocess.CompletedProcess:
        env = os.environ.copy()
        if env_extra: env.update(env_extra)
        return subprocess.run([sys.executable, str(BUILD_CACHE), *args], env=env, capture_output=True, text=True)
    def test_cross_worktree_key_stability_and_dirty_invalidation(self) -> None:
        with tempfile.TemporaryDirectory(prefix="pebble-bcache-") as td:
            root_a = Path(td) / "worktree-alpha"; root_b = Path(td) / "worktree-beta-longer-name"; self._init_repo(root_a); run_git(root_a, "worktree", "add", "-q", "--detach", str(root_b), "HEAD")
            ka = self._run_cache("key", "--root", str(root_a), "--namespace", "go", "--git-path", "pkg").stdout.strip(); kb = self._run_cache("key", "--root", str(root_b), "--namespace", "go", "--git-path", "pkg").stdout.strip(); self.assertEqual(len(ka), 64)
            self.assertEqual(ka, kb, "identical git subtrees across different worktree paths must share one cache key"); (root_b / "other" / "doc.md").write_text("changed unrelated dir\n", encoding="utf-8"); run_git(root_b, "add", "other/doc.md")
            run_git(root_b, "commit", "-q", "-m", "chore: unrelated"); kb_unrelated = self._run_cache("key", "--root", str(root_b), "--namespace", "go", "--git-path", "pkg").stdout.strip()
            self.assertEqual(ka, kb_unrelated, "committing unrelated directory must not invalidate pkg key"); (root_b / "pkg" / "main.go").write_text("package main\nfunc main() { println(1) }\n", encoding="utf-8")
            kb_dirty = self._run_cache("key", "--root", str(root_b), "--namespace", "go", "--git-path", "pkg").stdout.strip(); self.assertNotEqual(ka, kb_dirty, "dirty tracked file must invalidate key")
            (root_b / "pkg" / "main.go").write_text("package main\nfunc main() {}\n", encoding="utf-8"); (root_b / "pkg" / "extra.go").write_text("package main\n", encoding="utf-8")
            kb_untracked = self._run_cache("key", "--root", str(root_b), "--namespace", "go", "--git-path", "pkg").stdout.strip(); self.assertNotEqual(ka, kb_untracked, "untracked file must invalidate key"); (root_b / "pkg" / "extra.go").unlink()
            (root_b / "dist").mkdir(); (root_b / "dist" / "index.html").write_text("v1", encoding="utf-8"); k_extra1 = self._run_cache("key", "--root", str(root_b), "--namespace", "go", "--git-path", "pkg", "--extra-path", "dist").stdout.strip()
            (root_b / "dist" / "index.html").write_text("v2", encoding="utf-8"); k_extra2 = self._run_cache("key", "--root", str(root_b), "--namespace", "go", "--git-path", "pkg", "--extra-path", "dist").stdout.strip()
            self.assertNotEqual(k_extra1, k_extra2, "gitignored --extra-path content change must invalidate key")
    def test_store_fetch_stamp_tamper_force_and_lru_prune(self) -> None:
        with tempfile.TemporaryDirectory(prefix="pebble-bcache-io-") as td:
            cache_dir = Path(td) / "shared-cache"; env = {"PEBBLE_BUILD_CACHE_DIR": str(cache_dir)}; wt1 = Path(td) / "wt1"; wt2 = Path(td) / "wt2"; self._init_repo(wt1); run_git(wt1, "worktree", "add", "-q", "--detach", str(wt2), "HEAD")
            bin1 = wt1 / "bin" / "app"; bin1.parent.mkdir(parents=True); bin1.write_bytes(b"binary-payload-v1"); os.chmod(bin1, 0o755); stamp1 = wt1 / "build" / "app.stamp"
            miss = self._run_cache("fetch", "--root", str(wt1), "--namespace", "bin-test", "--git-path", "pkg", "--output", "bin/app", "--stamp", "build/app.stamp", "--executable", env_extra=env); self.assertNotEqual(miss.returncode, 0)
            store = self._run_cache("store", "--root", str(wt1), "--namespace", "bin-test", "--git-path", "pkg", "--output", "bin/app", "--stamp", "build/app.stamp", "--max-entries", "2", env_extra=env); self.assertEqual(store.returncode, 0, msg=store.stderr)
            hit_local = self._run_cache("fetch", "--root", str(wt1), "--namespace", "bin-test", "--git-path", "pkg", "--output", "bin/app", "--stamp", "build/app.stamp", "--executable", env_extra=env); self.assertEqual(hit_local.returncode, 0)
            self.assertIn("up-to-date", hit_local.stdout); bin1.write_bytes(b"corrupted")
            restored = self._run_cache("fetch", "--root", str(wt1), "--namespace", "bin-test", "--git-path", "pkg", "--output", "bin/app", "--stamp", "build/app.stamp", "--executable", env_extra=env); self.assertEqual(restored.returncode, 0)
            self.assertIn("restored from shared cache", restored.stdout); self.assertEqual(bin1.read_bytes(), b"binary-payload-v1")
            hit_wt2 = self._run_cache("fetch", "--root", str(wt2), "--namespace", "bin-test", "--git-path", "pkg", "--output", "bin/app", "--stamp", "build/app.stamp", "--executable", env_extra=env); self.assertEqual(hit_wt2.returncode, 0, msg=hit_wt2.stderr)
            self.assertEqual((wt2 / "bin" / "app").read_bytes(), b"binary-payload-v1"); self.assertTrue(os.access(wt2 / "bin" / "app", os.X_OK))
            forced = self._run_cache("fetch", "--root", str(wt2), "--namespace", "bin-test", "--git-path", "pkg", "--output", "bin/app", "--stamp", "build/app.stamp", env_extra={**env, "FORCE_REBUILD": "1"}); self.assertNotEqual(forced.returncode, 0)
            for i in range(4):
                out_dir = wt1 / "bundle"
                if out_dir.exists(): shutil.rmtree(out_dir)
                out_dir.mkdir(); (out_dir / "index.html").write_text(f"v{i}", encoding="utf-8"); time.sleep(0.02)
                self._run_cache("store", "--root", str(wt1), "--namespace", "dir-test", "--key", f"k{i}", "--output", "bundle", "--stamp", "build/dir.stamp", "--sentinel", "index.html", "--max-entries", "2", env_extra=env)
            remaining = [p.name for p in (cache_dir / "dir-test").iterdir() if not p.name.startswith(".")]; self.assertEqual(len(remaining), 2); self.assertEqual(set(remaining), {"k2", "k3"})
    def test_tunnel_hash_independent_of_worktree_root_path(self) -> None:
        android_script = (SCRIPTS_DIR / "build-tunnel-android.sh").read_text(encoding="utf-8"); ios_script = (SCRIPTS_DIR / "build-tunnel-ios.sh").read_text(encoding="utf-8")
        with tempfile.TemporaryDirectory(prefix="pebble-tunnel-wt-") as td:
            roots = [Path(td) / "wt-short", Path(td) / "wt-very-different-path-12345"]
            for root in roots:
                (root / "cmd" / "libbothub").mkdir(parents=True); (root / "internal" / "tunnel").mkdir(parents=True); (root / "internal" / "mesh").mkdir(parents=True); (root / "scripts").mkdir(parents=True)
                (root / "cmd" / "libbothub" / "main.go").write_text("package main\n", encoding="utf-8"); (root / "internal" / "tunnel" / "t.go").write_text("package tunnel\n", encoding="utf-8")
                (root / "internal" / "mesh" / "m.go").write_text("package mesh\n", encoding="utf-8"); (root / "go.mod").write_text("module test\n", encoding="utf-8"); (root / "go.sum").write_text("", encoding="utf-8")
                (root / "scripts" / "build-tunnel-android.sh").write_text(android_script, encoding="utf-8"); (root / "scripts" / "build-tunnel-ios.sh").write_text(ios_script, encoding="utf-8")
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
            ha1 = subprocess.run(["bash", "-c", android_harness, "--", str(roots[0])], capture_output=True, text=True, check=True).stdout.strip(); ha2 = subprocess.run(["bash", "-c", android_harness, "--", str(roots[1])], capture_output=True, text=True, check=True).stdout.strip(); self.assertEqual(len(ha1), 64)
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
            hi1 = subprocess.run(["bash", "-c", ios_harness, "--", str(roots[0])], capture_output=True, text=True, check=True).stdout.strip(); hi2 = subprocess.run(["bash", "-c", ios_harness, "--", str(roots[1])], capture_output=True, text=True, check=True).stdout.strip(); self.assertEqual(len(hi1), 64)
            self.assertEqual(hi1, hi2, "iOS tunnel hash must not depend on worktree absolute path")
    def test_build_gc_prunes_stale_caches_and_protects_active_worktrees(self) -> None:
        build_gc = SCRIPTS_DIR / "build-gc.py"
        with tempfile.TemporaryDirectory(prefix="pebble-gc-") as td:
            base = Path(td); tunnel_root = base / "tunnel"; (tunnel_root / "ios" / "old1").mkdir(parents=True); (tunnel_root / "ios" / "old1" / "f").write_bytes(b"x" * 1024); time.sleep(0.02); (tunnel_root / "ios" / "old2").mkdir(parents=True)
            (tunnel_root / "ios" / "old2" / "f").write_bytes(b"x" * 1024); time.sleep(0.02); (tunnel_root / "ios" / "new1").mkdir(parents=True); (tunnel_root / "ios" / "new1" / "f").write_bytes(b"x" * 1024)
            (tunnel_root / "android" / "legacy-hash").mkdir(parents=True); (tunnel_root / "android" / "legacy-hash" / "f").write_bytes(b"x" * 1024); (tunnel_root / "android" / "abi-arm64-v8a-a").mkdir(parents=True)
            (tunnel_root / "android" / "abi-arm64-v8a-a" / "f").write_bytes(b"x" * 1024); time.sleep(0.02); (tunnel_root / "android" / "abi-arm64-v8a-b").mkdir(parents=True); (tunnel_root / "android" / "abi-arm64-v8a-b" / "f").write_bytes(b"x" * 1024)
            bcache = base / "bcache"
            for i in range(4): p = bcache / "macos-bundle-signed" / f"k{i}"; p.mkdir(parents=True); (p / "payload").write_bytes(b"y" * 1024); time.sleep(0.02)
            main_repo = base / "main"; wt_idle = base / "wt-idle"; self._init_repo(main_repo); run_git(main_repo, "worktree", "add", "-q", "--detach", str(wt_idle), "HEAD"); (wt_idle / "build" / "apple-mac").mkdir(parents=True)
            (wt_idle / "build" / "apple-mac" / "big.o").write_bytes(b"z" * 4096); (wt_idle / "build" / "darwin").mkdir(parents=True); (wt_idle / "build" / "darwin" / "Info.plist").write_text("keep", encoding="utf-8")
            dry = subprocess.run([sys.executable, str(build_gc), "--root", str(main_repo), "--tunnel-cache-dir", str(tunnel_root), "--build-cache-dir", str(bcache), "--skip-cas", "--gradle-cache-dir", str(base / "no-gradle"), "--tunnel-keep", "1", "--min-idle-minutes", "0", "--dry-run"], capture_output=True, text=True, check=True); self.assertIn("[dry-run]", dry.stdout); self.assertTrue((wt_idle / "build" / "apple-mac" / "big.o").exists())
            real = subprocess.run([sys.executable, str(build_gc), "--root", str(main_repo), "--tunnel-cache-dir", str(tunnel_root), "--build-cache-dir", str(bcache), "--skip-cas", "--gradle-cache-dir", str(base / "no-gradle"), "--tunnel-keep", "1", "--min-idle-minutes", "0"], capture_output=True, text=True, check=True); self.assertEqual(real.returncode, 0); self.assertEqual([p.name for p in (tunnel_root / "ios").iterdir()], ["new1"]); self.assertEqual([p.name for p in (tunnel_root / "android").iterdir()], ["abi-arm64-v8a-b"])
            self.assertEqual(len(list((bcache / "macos-bundle-signed").iterdir())), 2); self.assertFalse((wt_idle / "build" / "apple-mac").exists()); self.assertTrue((wt_idle / "build" / "darwin" / "Info.plist").exists())
    def test_build_gc_auto_throttle_skips_within_window(self) -> None:
        build_gc = SCRIPTS_DIR / "build-gc.py"
        with tempfile.TemporaryDirectory(prefix="pebble-gc-throttle-") as td:
            base = Path(td); bcache = base / "bcache"; tunnel = base / "tunnel"
            for name in ("old1", "new1"): p = tunnel / "ios" / name; p.mkdir(parents=True); (p / "f").write_bytes(b"a" * 512); time.sleep(0.02)
            common = [sys.executable, str(build_gc), "--root", str(base), "--tunnel-cache-dir", str(tunnel), "--build-cache-dir", str(bcache), "--skip-cas", "--skip-worktrees", "--gradle-cache-dir", str(base / "no-gradle"), "--tunnel-keep", "1", "--auto-throttle-hours", "24"]; r1 = subprocess.run(common, capture_output=True, text=True, check=True); self.assertIn("TOTAL RECLAIMED:", r1.stdout); self.assertTrue((bcache / ".last-gc-ts").is_file()); p2 = tunnel / "ios" / "extra"; p2.mkdir(parents=True)
            (p2 / "f").write_bytes(b"b" * 512); r2 = subprocess.run(common, capture_output=True, text=True, check=True); self.assertEqual(r2.stdout.strip(), "", "second call within throttle window must exit quietly")
            self.assertTrue(p2.exists(), "throttled call must not run pruning"); (bcache / ".last-gc-ts").write_text(f"{time.time() - 90000:.3f}\n", encoding="utf-8"); r3 = subprocess.run(common, capture_output=True, text=True, check=True)
            self.assertIn("TOTAL RECLAIMED:", r3.stdout); self.assertEqual(len(list((tunnel / "ios").iterdir())), 1)
    def test_build_perf_and_footprint_invariants(self) -> None:
        repo_root = SCRIPTS_DIR.parent; makefile = (repo_root / "Makefile").read_text(encoding="utf-8"); self.assertNotIn("BUILD_DATE ?= $(shell date -u", makefile, "BUILD_DATE must remain deterministic for Go cache"); self.assertIn("clean-caches:", makefile)
        self.assertIn("install-gc-agent:", makefile); pbxproj = (repo_root / "apps/apple/Pebble.xcodeproj/project.pbxproj").read_text(encoding="utf-8")
        for setting in ("SWIFT_ENABLE_PREFIX_MAPPING = YES;", "SWIFT_ENABLE_PROJECT_PREFIX_MAPPING = YES;", "CLANG_ENABLE_PREFIX_MAPPING = YES;", "CLANG_ENABLE_PROJECT_PREFIX_MAPPING = YES;", "SWIFT_ENABLE_BATCH_MODE = NO;", "COMPILATION_CACHE_LIMIT_SIZE = 2147483648;"): self.assertIn(setting, pbxproj, f"missing Xcode build perf/footprint invariant: {setting}")
        gradle_props = (repo_root / "apps/android/gradle.properties").read_text(encoding="utf-8"); self.assertNotIn("UseParallelGC", gradle_props, "Gradle/Kotlin must not regress to ParallelGC")
        for prop in ("-XX:+UseZGC", "-XX:+ZGenerational", "-XX:+ZUncommit", "org.gradle.daemon=false", "kotlin.compiler.execution.strategy=in-process", "org.gradle.daemon.idletimeout=", "org.gradle.workers.max=2", "kotlin.parallel.tasks.in.project=false", "org.gradle.configuration-cache=true", "org.gradle.caching=true", "kotlin.daemon.options.autoshutdownIdleSeconds="): self.assertIn(prop, gradle_props, f"missing Gradle/Kotlin footprint/safety invariant: {prop}")
        android_wrapper = SCRIPTS_DIR / "android-gradle.sh"
        self.assertTrue(android_wrapper.is_file() and os.access(android_wrapper, os.X_OK), "scripts/android-gradle.sh must exist and be executable")
        for rel in ("scripts/build-android-apk.sh", "scripts/release/package-android.sh", "scripts/pre-push-check.sh", "Makefile"):
            self.assertIn("scripts/android-gradle.sh", (repo_root / rel).read_text(encoding="utf-8"), f"{rel} must route Android Gradle calls through scripts/android-gradle.sh")
        app_gradle = (repo_root / "apps/android/app/build.gradle.kts").read_text(encoding="utf-8"); self.assertNotIn('buildConfigField("String", "GIT_COMMIT"', app_gradle, "GIT_COMMIT must not live in BuildConfig")
        self.assertIn("GenerateGitCommitAssetTask", app_gradle); self.assertIn("pebble-git-commit.txt", app_gradle); vite_cfg = (repo_root / "web/vite.config.ts").read_text(encoding="utf-8"); self.assertIn("reportCompressedSize: false", vite_cfg)
        web_pkg = (repo_root / "web/package.json").read_text(encoding="utf-8"); self.assertIn("node scripts/build.mjs", web_pkg); doc = (repo_root / "docs/rules/local-dev-and-release.md").read_text(encoding="utf-8")
        for token in ("make clean-caches", "FORCE_REBUILD=1", "make install-gc-agent", "scripts/android-gradle.sh"): self.assertIn(token, doc, f"local-dev-and-release.md missing {token}")
        build_macos = (repo_root / "scripts/build-macos-app.sh").read_text(encoding="utf-8")
        self.assertIn('"$APP/Contents/MacOS"/*.dylib', build_macos, "build-macos-app.sh must re-sign Debug *.dylib binaries before signing the app bundle")
        self.assertLess(build_macos.index('"$APP/Contents/MacOS"/*.dylib'), build_macos.index('--entitlements apps/apple/Pebble/PebbleMac.entitlements "$APP"'), "Debug *.dylib re-signing must run before outer app bundle codesign")
    def test_android_gradle_lock_wrapper_serializes_and_overrides(self) -> None:
        wrapper_src = (SCRIPTS_DIR / "android-gradle.sh").read_text(encoding="utf-8")
        with tempfile.TemporaryDirectory(prefix="pebble-gradle-lock-") as td:
            fake_root = Path(td) / "repo"
            (fake_root / "scripts").mkdir(parents=True)
            (fake_root / "apps" / "android").mkdir(parents=True)
            wrapper = fake_root / "scripts" / "android-gradle.sh"
            wrapper.write_text(wrapper_src, encoding="utf-8")
            os.chmod(wrapper, 0o755)
            fake_gradlew = fake_root / "apps" / "android" / "gradlew"
            fake_gradlew.write_text("#!/usr/bin/env bash\nprintf '%s\\n' \"$*\"\n", encoding="utf-8")
            os.chmod(fake_gradlew, 0o755)
            # Test local.properties overrides + env var precedence
            (fake_root / "apps" / "android" / "local.properties").write_text(
                "pebble.gradle.daemon=true\npebble.kotlin.execution.strategy=daemon\npebble.gradle.workers.max=4\n",
                encoding="utf-8",
            )
            lock_file = Path(td) / "test.lock"
            env_base = os.environ.copy()
            for k in (
                "PEBBLE_NO_GRADLE_LOCK",
                "PEBBLE_ANDROID_LOCK_HELD_PATH",
                "PEBBLE_ANDROID_LOCK_SLOTS",
                "PEBBLE_ANDROID_LOCK_BACKEND",
                "PEBBLE_ANDROID_LOCK_TIMEOUT",
                "PEBBLE_GRADLE_DAEMON",
                "PEBBLE_KOTLIN_EXECUTION_STRATEGY",
                "PEBBLE_GRADLE_WORKERS",
                "PEBBLE_GRADLE_JVMARGS",
            ):
                env_base.pop(k, None)
            env_base.update({"PEBBLE_ANDROID_LOCK_FILE": str(lock_file), "PEBBLE_GRADLE_NICE": "0"})
            r_local = subprocess.run([str(wrapper), ":app:testDebugUnitTest"], env=env_base, capture_output=True, text=True, check=True)
            self.assertIn("--daemon", r_local.stdout)
            self.assertIn("-Pkotlin.compiler.execution.strategy=daemon", r_local.stdout)
            self.assertIn("--max-workers=4", r_local.stdout)
            r_env = subprocess.run(
                [str(wrapper), ":app:testDebugUnitTest"],
                env={**env_base, "PEBBLE_GRADLE_DAEMON": "0", "PEBBLE_GRADLE_WORKERS": "2"},
                capture_output=True,
                text=True,
                check=True,
            )
            self.assertIn("--no-daemon", r_env.stdout)
            self.assertIn("--max-workers=2", r_env.stdout)
            # Test nested --run-locked re-entrancy does not self-deadlock
            r_reentrant = subprocess.run(
                [str(wrapper), "--run-locked", "--", str(wrapper), ":app:help"],
                env={**env_base, "PEBBLE_ANDROID_LOCK_TIMEOUT": "5"},
                capture_output=True,
                text=True,
                check=True,
            )
            self.assertIn(":app:help", r_reentrant.stdout)
            # Test mutual exclusion under both mkdir and flock (if available) backends
            backends = ["mkdir"]
            if shutil.which("flock") or Path("/opt/homebrew/opt/util-linux/bin/flock").is_file():
                backends.append("flock")
            for backend in backends:
                log_file = Path(td) / f"events-{backend}.log"
                b_lock = Path(td) / f"lock-{backend}"
                b_env = {**env_base, "PEBBLE_ANDROID_LOCK_FILE": str(b_lock), "PEBBLE_ANDROID_LOCK_BACKEND": backend, "PEBBLE_ANDROID_LOCK_TIMEOUT": "15"}
                cmd_tpl = 'printf "%s:start\\n" "$1" >> "$2"; sleep 0.2; printf "%s:end\\n" "$1" >> "$2"'
                p1 = subprocess.Popen([str(wrapper), "--run-locked", "--", "bash", "-c", cmd_tpl, "_", "A", str(log_file)], env=b_env, stdout=subprocess.PIPE, stderr=subprocess.PIPE, text=True)
                time.sleep(0.05)
                p2 = subprocess.Popen([str(wrapper), "--run-locked", "--", "bash", "-c", cmd_tpl, "_", "B", str(log_file)], env=b_env, stdout=subprocess.PIPE, stderr=subprocess.PIPE, text=True)
                out1, err1 = p1.communicate(timeout=15)
                out2, err2 = p2.communicate(timeout=15)
                self.assertEqual(p1.returncode, 0, msg=err1)
                self.assertEqual(p2.returncode, 0, msg=err2)
                events = log_file.read_text(encoding="utf-8").splitlines()
                self.assertEqual(len(events), 4, msg=f"unexpected events for {backend}: {events} (err1={err1!r}, err2={err2!r})")
                self.assertEqual(events[0].split(":")[0], events[1].split(":")[0], msg=f"concurrent overlap under {backend}: {events} (err1={err1!r}, err2={err2!r})")
                self.assertEqual(events[2].split(":")[0], events[3].split(":")[0], msg=f"concurrent overlap under {backend}: {events} (err1={err1!r}, err2={err2!r})")
            # Test multi-way contention under mkdir backend (guards atomic pid/release/reclaim)
            log_4 = Path(td) / "events-mkdir-4way.log"
            lock_4 = Path(td) / "lock-mkdir-4way"
            env_4 = {**env_base, "PEBBLE_ANDROID_LOCK_FILE": str(lock_4), "PEBBLE_ANDROID_LOCK_BACKEND": "mkdir", "PEBBLE_ANDROID_LOCK_TIMEOUT": "15"}
            cmd_4 = 'printf "%s:start\\n" "$1" >> "$2"; sleep 0.05; printf "%s:end\\n" "$1" >> "$2"'
            procs_4 = [
                subprocess.Popen([str(wrapper), "--run-locked", "--", "bash", "-c", cmd_4, "_", tag, str(log_4)], env=env_4, stdout=subprocess.PIPE, stderr=subprocess.PIPE, text=True)
                for tag in ("A", "B", "C", "D")
            ]
            errs_4 = []
            for p in procs_4:
                _, err = p.communicate(timeout=15)
                self.assertEqual(p.returncode, 0, msg=err)
                errs_4.append(err)
            events_4 = log_4.read_text(encoding="utf-8").splitlines()
            self.assertEqual(len(events_4), 8, msg=f"unexpected 4-way mkdir events: {events_4} (errs={errs_4!r})")
            for idx in range(0, 8, 2):
                self.assertEqual(events_4[idx].split(":")[0], events_4[idx + 1].split(":")[0], msg=f"4-way overlap under mkdir: {events_4} (errs={errs_4!r})")
            # Test stale mkdir lock recovery
            stale_lock = Path(td) / "stale-lock"
            stale_dir = Path(f"{stale_lock}.d")
            stale_dir.mkdir()
            (stale_dir / "pid").write_text("999999\n", encoding="utf-8")
            r_stale = subprocess.run(
                [str(wrapper), "--run-locked", "--", "echo", "recovered"],
                env={**env_base, "PEBBLE_ANDROID_LOCK_FILE": str(stale_lock), "PEBBLE_ANDROID_LOCK_BACKEND": "mkdir", "PEBBLE_ANDROID_LOCK_TIMEOUT": "5"},
                capture_output=True,
                text=True,
                check=True,
            )
            self.assertEqual(r_stale.stdout.strip(), "recovered")
            # Test stale empty mkdir lock recovery (older than 5s)
            empty_stale_lock = Path(td) / "empty-stale-lock"
            empty_stale_dir = Path(f"{empty_stale_lock}.d")
            empty_stale_dir.mkdir()
            old_ts = time.time() - 10
            os.utime(empty_stale_dir, (old_ts, old_ts))
            r_empty_stale = subprocess.run(
                [str(wrapper), "--run-locked", "--", "echo", "recovered-empty"],
                env={**env_base, "PEBBLE_ANDROID_LOCK_FILE": str(empty_stale_lock), "PEBBLE_ANDROID_LOCK_BACKEND": "mkdir", "PEBBLE_ANDROID_LOCK_TIMEOUT": "5"},
                capture_output=True,
                text=True,
                check=True,
            )
            self.assertEqual(r_empty_stale.stdout.strip(), "recovered-empty")
if __name__ == "__main__": unittest.main()
