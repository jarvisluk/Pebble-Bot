#!/usr/bin/env python3
from __future__ import annotations

import argparse
import os
import shutil
import subprocess
import sys
import time
from pathlib import Path

BIG_BUNDLE_NAMESPACES = {
    "apple-mac-product",
    "macos-bundle-signed",
    "apple-ios-sim",
    "android-apk-fastRelease",
    "android-apk-release",
    "android-apk-debug",
}

WORKTREE_PRUNE_REL_PATHS = (
    "build/apple-mac",
    "build/apple-ios-sim",
    "build/apple-ios",
    "build/apple-ios-dev",
    "build/apple-ios-device",
    "build/mobile",
    "apps/android/app/build/intermediates",
    "apps/android/app/build/tmp",
    "apps/android/app/build/kotlin",
    "apps/android/app/src/main/jniLibs",
)

MAIN_LEGACY_REL_PATHS = (
    "build/apple-ios",
    "build/apple-ios-dev",
    "build/apple-mac/CompilationCache.noindex",
    "build/apple-mac/Index.noindex",
    "build/apple-mac/ModuleCache.noindex",
    "build/apple-mac/SDKStatCaches.noindex",
    "build/apple-mac/Build/Intermediates.noindex/BotHub.build",
    "build/apple-ios-sim/CompilationCache.noindex",
    "build/apple-ios-sim/Index.noindex",
    "build/apple-ios-sim/ModuleCache.noindex",
    "build/apple-ios-sim/SDKStatCaches.noindex",
    "build/apple-ios-sim/Build/Intermediates.noindex/BotHub.build",
)


def _file_disk_bytes(st: os.stat_result) -> int:
    blocks = getattr(st, "st_blocks", None)
    if blocks is not None and blocks > 0:
        return blocks * 512
    return st.st_size


def dir_size_bytes(path: Path) -> int:
    if not path.exists() and not path.is_symlink():
        return 0
    if path.is_symlink():
        return 0
    if path.is_file():
        try:
            return _file_disk_bytes(path.stat())
        except OSError:
            return 0
    total = 0
    for dirpath, _, filenames in os.walk(path):
        for fn in filenames:
            fp = Path(dirpath) / fn
            if fp.is_symlink():
                continue
            try:
                total += _file_disk_bytes(fp.stat())
            except OSError:
                pass
    return total


def format_bytes(num: int) -> str:
    val = float(num)
    for unit in ("B", "KB", "MB", "GB", "TB"):
        if val < 1024.0 or unit == "TB":
            return f"{val:.1f} {unit}" if unit != "B" else f"{int(val)} B"
        val /= 1024.0
    return f"{num} B"


def list_active_commands() -> list[str]:
    try:
        res = subprocess.run(["ps", "-eo", "command"], capture_output=True, text=True, check=True)
        return res.stdout.splitlines()
    except Exception:
        return []


def has_active_xcode_compile(cmds: list[str]) -> bool:
    for line in cmds:
        if "xcodebuild" in line or "swift-frontend" in line or "swift-driver" in line:
            return True
    return False


def worktree_has_active_process(wt_path: Path, cmds: list[str]) -> bool:
    s = str(wt_path)
    rs = str(wt_path.resolve())
    for line in cmds:
        if "build-gc.py" in line:
            continue
        if s in line or rs in line:
            return True
    return False


def latest_mtime_within(paths: list[Path]) -> float:
    latest = 0.0
    for p in paths:
        if not p.exists():
            continue
        try:
            st = p.stat()
            if st.st_mtime > latest:
                latest = st.st_mtime
        except OSError:
            continue
        if p.is_dir():
            try:
                for child in p.iterdir():
                    try:
                        cst = child.stat()
                        if cst.st_mtime > latest:
                            latest = cst.st_mtime
                    except OSError:
                        pass
            except OSError:
                pass
    return latest


def remove_path(path: Path, dry_run: bool) -> int:
    if not path.exists() and not path.is_symlink():
        return 0
    size = dir_size_bytes(path)
    if not dry_run:
        if path.is_dir() and not path.is_symlink():
            shutil.rmtree(path, ignore_errors=True)
        else:
            try:
                path.unlink()
            except OSError:
                pass
    return size


def prune_tunnel_cache(tunnel_root: Path, keep: int, dry_run: bool) -> int:
    reclaimed = 0
    ios_dir = tunnel_root / "ios"
    if ios_dir.is_dir():
        entries = [p for p in ios_dir.iterdir() if not p.name.startswith(".") and not p.name.endswith(".lock") and p.is_dir()]
        entries.sort(key=lambda p: p.stat().st_mtime, reverse=True)
        for old in entries[keep:]:
            reclaimed += remove_path(old, dry_run)

    android_dir = tunnel_root / "android"
    if android_dir.is_dir():
        groups: dict[str, list[Path]] = {}
        for p in android_dir.iterdir():
            if p.name.startswith(".") or p.name.endswith(".lock") or not p.is_dir():
                continue
            if p.name.startswith("abi-arm64-v8a-"):
                g = "arm64-v8a"
            elif p.name.startswith("abi-x86_64-"):
                g = "x86_64"
            else:
                g = "legacy"
            groups.setdefault(g, []).append(p)
        for g, items in groups.items():
            items.sort(key=lambda p: p.stat().st_mtime, reverse=True)
            limit = 0 if g == "legacy" else keep
            for old in items[limit:]:
                reclaimed += remove_path(old, dry_run)
    return reclaimed


def prune_build_cache(cache_root: Path, dry_run: bool) -> int:
    reclaimed = 0
    if not cache_root.is_dir():
        return 0
    for ns_dir in cache_root.iterdir():
        if ns_dir.name.startswith(".") or not ns_dir.is_dir():
            continue
        keep = 2 if ns_dir.name in BIG_BUNDLE_NAMESPACES else 3
        entries = [p for p in ns_dir.iterdir() if not p.name.startswith(".") and not p.name.endswith(".lock")]
        entries.sort(key=lambda p: p.stat().st_mtime, reverse=True)
        for old in entries[keep:]:
            reclaimed += remove_path(old, dry_run)
    return reclaimed


def prune_xcode_cas(cas_dir: Path, max_mb: int, cmds: list[str], dry_run: bool) -> tuple[int, str]:
    if not cas_dir.is_dir() or max_mb <= 0:
        return 0, "skipped"
    before = dir_size_bytes(cas_dir)
    limit = max_mb * 1024 * 1024
    if before <= limit:
        return 0, f"within cap ({format_bytes(before)} <= {max_mb} MB)"
    if has_active_xcode_compile(cmds):
        return 0, f"skipped (active xcodebuild/swift process, size {format_bytes(before)})"
    if dry_run:
        return before, f"would reset oversized CAS ({format_bytes(before)} > {max_mb} MB)"
    builtin = cas_dir / "builtin"
    llvm_cas = "/Applications/Xcode.app/Contents/Developer/Toolchains/XcodeDefault.xctoolchain/usr/bin/llvm-cas"
    if builtin.is_dir() and os.access(llvm_cas, os.X_OK):
        subprocess.run([llvm_cas, f"--cas={builtin}", "--prune"], stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
    after_prune = dir_size_bytes(cas_dir)
    if after_prune <= limit:
        return max(0, before - after_prune), f"pruned ({format_bytes(before)} -> {format_bytes(after_prune)})"
    tmp_old = cas_dir.parent / f".{cas_dir.name}.old.{os.getpid()}"
    try:
        os.rename(cas_dir, tmp_old)
        cas_dir.mkdir(parents=True, exist_ok=True)
        shutil.rmtree(tmp_old, ignore_errors=True)
    except OSError:
        shutil.rmtree(cas_dir, ignore_errors=True)
        cas_dir.mkdir(parents=True, exist_ok=True)
    return before, f"reset oversized CAS ({format_bytes(before)} -> 0 B, cap {max_mb} MB)"


def prune_gradle_cache(gradle_cache: Path, max_days: int, dry_run: bool) -> int:
    reclaimed = 0
    if not gradle_cache.is_dir() or max_days <= 0:
        return 0
    cutoff = time.time() - max_days * 86400
    for p in gradle_cache.iterdir():
        if p.name.startswith(".") or not p.is_file():
            continue
        try:
            st = p.stat()
        except OSError:
            continue
        if st.st_mtime < cutoff:
            reclaimed += remove_path(p, dry_run)
    return reclaimed


def discover_worktrees(repo_root: Path) -> tuple[Path | None, list[Path]]:
    try:
        res = subprocess.run(
            ["git", "-C", str(repo_root), "worktree", "list", "--porcelain"],
            capture_output=True,
            text=True,
            check=True,
        )
    except Exception:
        return None, []
    paths: list[Path] = []
    for line in res.stdout.splitlines():
        if line.startswith("worktree "):
            p = Path(line[len("worktree "):].strip())
            if p.is_dir():
                paths.append(p)
    if not paths:
        return None, []
    return paths[0], paths[1:]


def prune_worktrees(
    main_root: Path | None,
    worktrees: list[Path],
    cmds: list[str],
    min_idle_minutes: int,
    include_main_legacy: bool,
    dry_run: bool,
) -> tuple[int, int, int]:
    reclaimed = 0
    cleaned_wts = 0
    skipped_wts = 0
    cutoff = time.time() - min_idle_minutes * 60

    for wt in worktrees:
        if worktree_has_active_process(wt, cmds):
            skipped_wts += 1
            continue
        targets = [wt / rel for rel in WORKTREE_PRUNE_REL_PATHS if (wt / rel).exists()]
        if not targets:
            continue
        if min_idle_minutes > 0 and latest_mtime_within(targets) > cutoff:
            skipped_wts += 1
            continue
        wt_bytes = 0
        for t in targets:
            wt_bytes += remove_path(t, dry_run)
        if wt_bytes > 0:
            cleaned_wts += 1
            reclaimed += wt_bytes

    if include_main_legacy and main_root is not None and not worktree_has_active_process(main_root, cmds):
        for rel in MAIN_LEGACY_REL_PATHS:
            target = main_root / rel
            if target.exists():
                reclaimed += remove_path(target, dry_run)

    return reclaimed, cleaned_wts, skipped_wts


def main() -> int:
    parser = argparse.ArgumentParser(prog="build-gc.py")
    parser.add_argument("--root", default=str(Path(__file__).resolve().parent.parent))
    parser.add_argument("--dry-run", action="store_true")
    parser.add_argument("--tunnel-keep", type=int, default=2)
    parser.add_argument("--cas-max-mb", type=int, default=2048)
    parser.add_argument("--gradle-max-days", type=int, default=7)
    parser.add_argument("--min-idle-minutes", type=int, default=10)
    parser.add_argument("--auto-throttle-hours", type=float, default=0.0)
    parser.add_argument("--skip-worktrees", action="store_true")
    parser.add_argument("--skip-cas", action="store_true")
    parser.add_argument("--tunnel-cache-dir", default="")
    parser.add_argument("--build-cache-dir", default="")
    parser.add_argument("--cas-dir", default="")
    parser.add_argument("--gradle-cache-dir", default="")
    args = parser.parse_args()

    root = Path(args.root).resolve()
    home = Path.home()
    xdg = Path(os.environ.get("XDG_CACHE_HOME", "").strip() or (home / ".cache"))
    tunnel_root = Path(args.tunnel_cache_dir) if args.tunnel_cache_dir else Path(os.environ.get("PEBBLE_TUNNEL_CACHE_DIR", "").strip() or (xdg / "pebble-tunnel"))
    if args.build_cache_dir:
        build_cache_root = Path(args.build_cache_dir)
    elif os.environ.get("PEBBLE_BUILD_CACHE_DIR", "").strip():
        build_cache_root = Path(os.environ["PEBBLE_BUILD_CACHE_DIR"].strip())
    elif sys.platform == "darwin":
        build_cache_root = home / "Library" / "Caches" / "Pebble" / "build-cache"
    else:
        build_cache_root = xdg / "pebble-build"

    cas_dir = Path(args.cas_dir) if args.cas_dir else (home / "Library" / "Caches" / "Pebble" / "CompilationCache.noindex")
    gradle_cache = Path(args.gradle_cache_dir) if args.gradle_cache_dir else (home / ".gradle" / "caches" / "build-cache-1")

    if args.auto_throttle_hours > 0:
        build_cache_root.mkdir(parents=True, exist_ok=True)
        stamp = build_cache_root / ".last-gc-ts"
        now = time.time()
        window_sec = args.auto_throttle_hours * 3600.0
        if stamp.is_file():
            try:
                last_ts = float(stamp.read_text(encoding="utf-8").strip())
                if (now - last_ts) < window_sec:
                    return 0
            except Exception:
                pass
        if not args.dry_run:
            lock_dir = build_cache_root / ".gc-throttle.lock"
            try:
                os.mkdir(lock_dir)
            except FileExistsError:
                return 0
            try:
                if stamp.is_file():
                    try:
                        last_ts = float(stamp.read_text(encoding="utf-8").strip())
                        if (time.time() - last_ts) < window_sec:
                            return 0
                    except Exception:
                        pass
                tmp = build_cache_root / f".last-gc-ts.tmp.{os.getpid()}"
                tmp.write_text(f"{now:.3f}\n", encoding="utf-8")
                os.replace(tmp, stamp)
            finally:
                try:
                    os.rmdir(lock_dir)
                except OSError:
                    pass

    cmds = list_active_commands()
    prefix = "[dry-run] " if args.dry_run else ""

    t_bytes = prune_tunnel_cache(tunnel_root, args.tunnel_keep, args.dry_run)
    b_bytes = prune_build_cache(build_cache_root, args.dry_run)
    c_bytes, cas_note = (0, "skipped") if args.skip_cas else prune_xcode_cas(cas_dir, args.cas_max_mb, cmds, args.dry_run)
    g_bytes = prune_gradle_cache(gradle_cache, args.gradle_max_days, args.dry_run)

    w_bytes = cleaned_wts = skipped_wts = 0
    if not args.skip_worktrees:
        main_root, wts = discover_worktrees(root)
        w_bytes, cleaned_wts, skipped_wts = prune_worktrees(
            main_root,
            wts,
            cmds,
            args.min_idle_minutes,
            include_main_legacy=True,
            dry_run=args.dry_run,
        )

    total = t_bytes + b_bytes + c_bytes + g_bytes + w_bytes
    print(f"{prefix}tunnel cache:  reclaimed {format_bytes(t_bytes)}")
    print(f"{prefix}build cache:   reclaimed {format_bytes(b_bytes)}")
    print(f"{prefix}xcode CAS:     reclaimed {format_bytes(c_bytes)} ({cas_note})")
    print(f"{prefix}gradle cache:  reclaimed {format_bytes(g_bytes)}")
    print(f"{prefix}worktrees:     reclaimed {format_bytes(w_bytes)} (cleaned={cleaned_wts}, skipped_active_or_recent={skipped_wts})")
    print(f"{prefix}TOTAL RECLAIMED: {format_bytes(total)}")
    return 0


if __name__ == "__main__":
    sys.exit(main())
