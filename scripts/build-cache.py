#!/usr/bin/env python3
from __future__ import annotations

import argparse
import ctypes
import hashlib
import json
import os
import random
import shutil
import subprocess
import sys
import time
from pathlib import Path

_LIBC = None


def _get_darwin_clonefile():
    global _LIBC
    if sys.platform != "darwin":
        return None
    if _LIBC is None:
        try:
            lib = ctypes.CDLL("/usr/lib/libSystem.B.dylib")
            lib.clonefile.argtypes = [ctypes.c_char_p, ctypes.c_char_p, ctypes.c_uint32]
            lib.clonefile.restype = ctypes.c_int
            _LIBC = lib
        except Exception:
            _LIBC = False
    return _LIBC if _LIBC else None


def clone_path(src: Path, dst: Path) -> str:
    src = Path(src)
    dst = Path(dst)
    dst.parent.mkdir(parents=True, exist_ok=True)
    if dst.exists() or dst.is_symlink():
        if dst.is_dir() and not dst.is_symlink():
            shutil.rmtree(dst)
        else:
            dst.unlink()
    if sys.platform == "darwin":
        try:
            if os.stat(src).st_dev == os.stat(dst.parent).st_dev:
                lib = _get_darwin_clonefile()
                if lib is not None:
                    rc = lib.clonefile(os.fsencode(src), os.fsencode(dst), 0)
                    if rc == 0:
                        return "APFS clone"
        except OSError:
            pass
    if src.is_symlink():
        os.symlink(os.readlink(src), dst)
        return "symlink"
    if src.is_dir():
        if sys.platform.startswith("linux"):
            res = subprocess.run(
                ["cp", "-a", "--reflink=auto", str(src), str(dst)],
                stdout=subprocess.DEVNULL,
                stderr=subprocess.DEVNULL,
            )
            if res.returncode == 0:
                return "copy (reflink=auto)"
            if dst.exists():
                shutil.rmtree(dst, ignore_errors=True)
        shutil.copytree(src, dst, symlinks=True)
        return "copy"
    shutil.copy2(src, dst)
    return "copy"


def atomic_clone_into(src: Path, dst: Path) -> str:
    dst = Path(dst)
    dst.parent.mkdir(parents=True, exist_ok=True)
    tmp = dst.parent / f".{dst.name}.tmp.{os.getpid()}.{random.randint(100000, 999999)}"
    backup = None
    try:
        method = clone_path(src, tmp)
        if dst.exists() or dst.is_symlink():
            if dst.is_file() or dst.is_symlink():
                os.replace(tmp, dst)
                return method
            backup = dst.parent / f".{dst.name}.old.{os.getpid()}.{random.randint(100000, 999999)}"
            os.rename(dst, backup)
            try:
                os.rename(tmp, dst)
            except Exception:
                os.rename(backup, dst)
                raise
            shutil.rmtree(backup, ignore_errors=True)
            backup = None
            return method
        os.rename(tmp, dst)
        return method
    except Exception:
        if tmp.exists() or tmp.is_symlink():
            if tmp.is_dir() and not tmp.is_symlink():
                shutil.rmtree(tmp, ignore_errors=True)
            else:
                try:
                    tmp.unlink()
                except OSError:
                    pass
        if backup is not None and backup.exists() and not dst.exists():
            try:
                os.rename(backup, dst)
            except OSError:
                pass
        raise


def sha256_file(path: Path) -> str:
    h = hashlib.sha256()
    with path.open("rb") as f:
        while True:
            chunk = f.read(1024 * 1024)
            if not chunk:
                break
            h.update(chunk)
    return h.hexdigest()


def hash_tree_direct(root: Path, rel_path: str, hasher, skip_names: set[str]) -> None:
    target = root / rel_path
    if not os.path.lexists(target):
        hasher.update(f"MISSING:{rel_path}\n".encode())
        return
    if target.is_symlink():
        hasher.update(f"LINK:{rel_path}->{os.readlink(target)}\n".encode())
        return
    if target.is_file():
        hasher.update(f"FILE:{rel_path}:{sha256_file(target)}\n".encode())
        return
    entries = []
    for dirpath, dirnames, filenames in os.walk(target):
        dirnames[:] = sorted(d for d in dirnames if d not in skip_names)
        filenames.sort()
        for fn in filenames:
            if fn in skip_names:
                continue
            p = Path(dirpath) / fn
            entries.append(p)
    for p in entries:
        rp = p.relative_to(root).as_posix()
        if p.is_symlink():
            hasher.update(f"LINK:{rp}->{os.readlink(p)}\n".encode())
        else:
            hasher.update(f"FILE:{rp}:{sha256_file(p)}\n".encode())


def hash_git_inputs(root: Path, git_paths: list[str], hasher) -> bool:
    if not git_paths:
        return True
    rev_args = ["git", "-C", str(root), "rev-parse", "--verify", "HEAD"]
    if subprocess.run(rev_args, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL).returncode != 0:
        return False

    tree_specs = [f"HEAD:{p}" for p in git_paths]
    rev = subprocess.run(
        ["git", "-C", str(root), "rev-parse", *tree_specs],
        capture_output=True,
        text=True,
    )
    if rev.returncode == 0:
        lines = rev.stdout.splitlines()
        if len(lines) != len(git_paths):
            return False
        for p, oid in zip(git_paths, lines):
            hasher.update(f"GIT_TREE:{p}:{oid}\n".encode())
    else:
        for p in git_paths:
            single = subprocess.run(
                ["git", "-C", str(root), "rev-parse", f"HEAD:{p}"],
                capture_output=True,
                text=True,
            )
            if single.returncode == 0:
                hasher.update(f"GIT_TREE:{p}:{single.stdout.strip()}\n".encode())
            else:
                hasher.update(f"GIT_TREE:{p}:NONE\n".encode())

    st = subprocess.run(
        ["git", "-C", str(root), "status", "--porcelain=v1", "-z", "-uall", "--", *git_paths],
        capture_output=True,
    )
    if st.returncode != 0:
        return False
    raw = st.stdout
    items = raw.split(b"\0")
    i = 0
    dirty = []
    while i < len(items):
        entry = items[i]
        i += 1
        if not entry:
            continue
        status = entry[:2].decode("utf-8", errors="replace")
        path_bytes = entry[3:]
        rel = path_bytes.decode("utf-8", errors="surrogateescape")
        if status[0] in ("R", "C") and i < len(items):
            orig = items[i].decode("utf-8", errors="surrogateescape")
            i += 1
            dirty.append((status, rel, orig))
        else:
            dirty.append((status, rel, ""))
    dirty.sort()
    for status, rel, orig in dirty:
        full = root / rel
        if not os.path.lexists(full):
            hasher.update(f"DIRTY:{status}:{rel}:{orig}:DELETED\n".encode("utf-8", errors="surrogateescape"))
        elif full.is_symlink():
            hasher.update(
                f"DIRTY:{status}:{rel}:{orig}:LINK:{os.readlink(full)}\n".encode("utf-8", errors="surrogateescape")
            )
        elif full.is_file():
            hasher.update(
                f"DIRTY:{status}:{rel}:{orig}:FILE:{sha256_file(full)}\n".encode("utf-8", errors="surrogateescape")
            )
        elif full.is_dir():
            hash_tree_direct(root, rel, hasher, {".git", ".DS_Store"})
    return True


def compute_key(
    root: Path,
    namespace: str,
    git_paths: list[str],
    extra_paths: list[str],
    salts: list[str],
) -> str:
    h = hashlib.sha256()
    h.update(f"NS:{namespace}\n".encode())
    for s in sorted(salts):
        h.update(f"SALT:{s}\n".encode())
    skip = {".git", "node_modules", "build", ".gradle", ".DS_Store"}
    if git_paths:
        if not hash_git_inputs(root, git_paths, h):
            for gp in sorted(git_paths):
                hash_tree_direct(root, gp, h, skip)
    for ep in sorted(extra_paths):
        hash_tree_direct(root, ep, h, {".git", ".DS_Store"})
    return h.hexdigest()


def default_cache_root() -> Path:
    env = os.environ.get("PEBBLE_BUILD_CACHE_DIR", "").strip()
    if env:
        return Path(env)
    if sys.platform == "darwin":
        return Path.home() / "Library" / "Caches" / "Pebble" / "build-cache"
    xdg = os.environ.get("XDG_CACHE_HOME", "").strip()
    base = Path(xdg) if xdg else Path.home() / ".cache"
    return base / "pebble-build"


def output_stat(path: Path, sentinel: str = "") -> dict | None:
    if not path.exists():
        return None
    if path.is_file():
        st = path.stat()
        return {"kind": "file", "size": st.st_size, "mtime_ns": st.st_mtime_ns}
    if path.is_dir():
        if sentinel:
            sp = path / sentinel
            if not sp.exists():
                return None
            st = sp.stat()
            return {"kind": "dir", "sentinel": sentinel, "size": st.st_size, "mtime_ns": st.st_mtime_ns}
        try:
            has_child = any(path.iterdir())
        except OSError:
            return None
        if not has_child:
            return None
        st = path.stat()
        return {"kind": "dir", "mtime_ns": st.st_mtime_ns}
    return None


def stamp_matches(stamp_path: Path, key: str, out_path: Path, sentinel: str = "") -> bool:
    if not stamp_path.is_file():
        return False
    try:
        data = json.loads(stamp_path.read_text(encoding="utf-8"))
    except Exception:
        return False
    if data.get("key") != key:
        return False
    cur = output_stat(out_path, sentinel)
    if cur is None:
        return False
    return cur == data.get("stat")


def write_stamp(stamp_path: Path, key: str, out_path: Path, sentinel: str = "") -> None:
    st = output_stat(out_path, sentinel)
    if st is None:
        return
    stamp_path.parent.mkdir(parents=True, exist_ok=True)
    tmp = stamp_path.parent / f".{stamp_path.name}.tmp.{os.getpid()}.{random.randint(100000, 999999)}"
    tmp.write_text(json.dumps({"key": key, "stat": st}) + "\n", encoding="utf-8")
    os.replace(tmp, stamp_path)


def prune_namespace(ns_dir: Path, max_entries: int) -> None:
    if max_entries <= 0 or not ns_dir.is_dir():
        return
    entries = []
    for p in ns_dir.iterdir():
        if p.name.startswith(".") or p.name.endswith(".lock"):
            continue
        try:
            entries.append((p.stat().st_mtime, p))
        except OSError:
            continue
    if len(entries) <= max_entries:
        return
    entries.sort(reverse=True)
    for _, old in entries[max_entries:]:
        if old.is_dir() and not old.is_symlink():
            shutil.rmtree(old, ignore_errors=True)
        else:
            try:
                old.unlink()
            except OSError:
                pass


def cmd_clone(args) -> int:
    src = Path(args.src)
    dst = Path(args.dst)
    method = clone_path(src, dst)
    if args.print_method:
        print(method)
    return 0


def cmd_key(args) -> int:
    root = Path(args.root).resolve()
    key = compute_key(root, args.namespace, args.git_path, args.extra_path, args.salt)
    print(key)
    return 0


def cmd_fetch(args) -> int:
    if os.environ.get("FORCE_REBUILD") == "1" or os.environ.get("PEBBLE_NO_BUILD_CACHE") == "1":
        return 1
    root = Path(args.root).resolve()
    out_path = Path(args.output)
    if not out_path.is_absolute():
        out_path = root / out_path
    stamp_path = Path(args.stamp)
    if not stamp_path.is_absolute():
        stamp_path = root / stamp_path
    key = args.key or compute_key(root, args.namespace, args.git_path, args.extra_path, args.salt)

    if stamp_matches(stamp_path, key, out_path, args.sentinel):
        if args.quiet is False:
            print(f"{args.namespace}: up-to-date ({key[:12]})")
        return 0

    cache_entry = default_cache_root() / args.namespace / key / "payload"
    if cache_entry.exists():
        try:
            method = atomic_clone_into(cache_entry, out_path)
            if args.executable and out_path.is_file():
                os.chmod(out_path, out_path.stat().st_mode | 0o111)
            write_stamp(stamp_path, key, out_path, args.sentinel)
            try:
                os.utime(cache_entry.parent, None)
            except OSError:
                pass
            if args.quiet is False:
                print(f"{args.namespace}: restored from shared cache ({key[:12]}, {method})")
            return 0
        except Exception:
            pass
    if args.key_out:
        kp = Path(args.key_out)
        kp.parent.mkdir(parents=True, exist_ok=True)
        kp.write_text(key + "\n", encoding="utf-8")
    return 1


def maybe_trigger_auto_gc(root: Path, cache_root: Path) -> None:
    if os.environ.get("PEBBLE_DISABLE_AUTO_GC") == "1":
        return
    if os.environ.get("PEBBLE_BUILD_CACHE_DIR", "").strip():
        return
    gc_script = Path(__file__).resolve().parent / "build-gc.py"
    if not gc_script.is_file():
        return
    stamp = cache_root / ".last-gc-ts"
    now = time.time()
    if stamp.is_file():
        try:
            if (now - float(stamp.read_text(encoding="utf-8").strip())) < 86400.0:
                return
        except Exception:
            pass
    cmd = [sys.executable, str(gc_script), "--root", str(root), "--auto-throttle-hours", "24"]
    if shutil.which("nice"):
        cmd = ["nice", "-n", "15", *cmd]
    try:
        subprocess.Popen(
            cmd,
            stdout=subprocess.DEVNULL,
            stderr=subprocess.DEVNULL,
            stdin=subprocess.DEVNULL,
            start_new_session=True,
        )
    except Exception:
        pass


def cmd_store(args) -> int:
    if os.environ.get("PEBBLE_NO_BUILD_CACHE") == "1":
        return 0
    root = Path(args.root).resolve()
    out_path = Path(args.output)
    if not out_path.is_absolute():
        out_path = root / out_path
    stamp_path = Path(args.stamp)
    if not stamp_path.is_absolute():
        stamp_path = root / stamp_path
    if not out_path.exists():
        return 0
    key = args.key or compute_key(root, args.namespace, args.git_path, args.extra_path, args.salt)
    write_stamp(stamp_path, key, out_path, args.sentinel)

    ns_dir = default_cache_root() / args.namespace
    ns_dir.mkdir(parents=True, exist_ok=True)
    entry_dir = ns_dir / key
    if not (entry_dir / "payload").exists() or os.environ.get("FORCE_REBUILD") == "1":
        lock_dir = ns_dir / f".{key}.lock"
        got_lock = False
        try:
            os.mkdir(lock_dir)
            got_lock = True
        except FileExistsError:
            pass
        if got_lock:
            tmp_entry = ns_dir / f".tmp.{key}.{os.getpid()}.{random.randint(100000, 999999)}"
            try:
                tmp_entry.mkdir(parents=True, exist_ok=True)
                clone_path(out_path, tmp_entry / "payload")
                if entry_dir.exists():
                    old_entry = ns_dir / f".old.{key}.{os.getpid()}.{random.randint(100000, 999999)}"
                    os.rename(entry_dir, old_entry)
                    try:
                        os.rename(tmp_entry, entry_dir)
                    except Exception:
                        os.rename(old_entry, entry_dir)
                        raise
                    shutil.rmtree(old_entry, ignore_errors=True)
                else:
                    os.rename(tmp_entry, entry_dir)
            except Exception:
                shutil.rmtree(tmp_entry, ignore_errors=True)
            finally:
                try:
                    os.rmdir(lock_dir)
                except OSError:
                    pass
    prune_namespace(ns_dir, args.max_entries)
    maybe_trigger_auto_gc(root, default_cache_root())
    return 0


def build_parser() -> argparse.ArgumentParser:
    p = argparse.ArgumentParser(prog="build-cache.py")
    sub = p.add_subparsers(dest="cmd", required=True)

    pc = sub.add_parser("clone")
    pc.add_argument("src")
    pc.add_argument("dst")
    pc.add_argument("--print-method", action="store_true")
    pc.set_defaults(func=cmd_clone)

    def add_common(sp):
        sp.add_argument("--root", default=".")
        sp.add_argument("--namespace", required=True)
        sp.add_argument("--git-path", action="append", default=[])
        sp.add_argument("--extra-path", action="append", default=[])
        sp.add_argument("--salt", action="append", default=[])

    pk = sub.add_parser("key")
    add_common(pk)
    pk.set_defaults(func=cmd_key)

    pf = sub.add_parser("fetch")
    add_common(pf)
    pf.add_argument("--key", default="")
    pf.add_argument("--key-out", default="")
    pf.add_argument("--output", required=True)
    pf.add_argument("--stamp", required=True)
    pf.add_argument("--sentinel", default="")
    pf.add_argument("--executable", action="store_true")
    pf.add_argument("--quiet", action="store_true")
    pf.set_defaults(func=cmd_fetch)

    ps = sub.add_parser("store")
    add_common(ps)
    ps.add_argument("--key", default="")
    ps.add_argument("--output", required=True)
    ps.add_argument("--stamp", required=True)
    ps.add_argument("--sentinel", default="")
    ps.add_argument("--max-entries", type=int, default=6)
    ps.set_defaults(func=cmd_store)

    return p


def main() -> int:
    parser = build_parser()
    args = parser.parse_args()
    return args.func(args)


if __name__ == "__main__":
    sys.exit(main())
