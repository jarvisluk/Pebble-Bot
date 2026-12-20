#!/usr/bin/env python3
from __future__ import annotations

import argparse
from concurrent.futures import ThreadPoolExecutor
import ctypes
import hashlib
import json
import os
from pathlib import Path
import random
import shlex
import shutil
import stat
import subprocess
import sys
import time

_LIBC = None
_RACY_CLEAN_NS = 1_000_000_000  # 1s racy-clean guard for stat-based shortcuts
_STAT_HASH_CACHE: dict[str, str] | None = None
_STAT_HASH_DIRTY = False
_STAT_HASH_PATH: Path | None = None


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
            if os.lstat(src).st_dev == os.stat(dst.parent).st_dev:
                lib = _get_darwin_clonefile()
                if lib is not None:
                    rc = lib.clonefile(os.fsencode(src), os.fsencode(dst), 0)
                    if rc == 0:
                        return "APFS clone"
                res = subprocess.run(
                    ["cp", "-cRp", str(src), str(dst)],
                    stdout=subprocess.DEVNULL,
                    stderr=subprocess.DEVNULL,
                )
                if res.returncode == 0:
                    return "APFS clone (cp -c)"
                if dst.exists() or dst.is_symlink():
                    if dst.is_dir() and not dst.is_symlink():
                        shutil.rmtree(dst, ignore_errors=True)
                    else:
                        try:
                            dst.unlink()
                        except OSError:
                            pass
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
    if sys.platform.startswith("linux"):
        res = subprocess.run(
            ["cp", "-a", "--reflink=auto", str(src), str(dst)],
            stdout=subprocess.DEVNULL,
            stderr=subprocess.DEVNULL,
        )
        if res.returncode == 0:
            return "copy (reflink=auto)"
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


def default_cache_root() -> Path:
    env = os.environ.get("PEBBLE_BUILD_CACHE_DIR", "").strip()
    if env:
        return Path(env)
    if sys.platform == "darwin":
        return Path.home() / "Library" / "Caches" / "Pebble" / "build-cache"
    xdg = os.environ.get("XDG_CACHE_HOME", "").strip()
    base = Path(xdg) if xdg else Path.home() / ".cache"
    return base / "pebble-build"


def _load_stat_hash_cache() -> dict[str, str]:
    global _STAT_HASH_CACHE, _STAT_HASH_PATH
    if _STAT_HASH_CACHE is not None:
        return _STAT_HASH_CACHE
    _STAT_HASH_PATH = default_cache_root() / ".file-hash-cache.json"
    try:
        if _STAT_HASH_PATH.is_file():
            data = json.loads(_STAT_HASH_PATH.read_text(encoding="utf-8"))
            if isinstance(data, dict):
                _STAT_HASH_CACHE = data
                return _STAT_HASH_CACHE
    except Exception:
        pass
    _STAT_HASH_CACHE = {}
    return _STAT_HASH_CACHE


def _save_stat_hash_cache() -> None:
    global _STAT_HASH_DIRTY
    if not _STAT_HASH_DIRTY or _STAT_HASH_CACHE is None or _STAT_HASH_PATH is None:
        return
    try:
        # Cap cache size to prevent unbounded growth
        data = _STAT_HASH_CACHE
        if len(data) > 8192:
            keys = list(data.keys())[-4096:]
            data = {k: data[k] for k in keys}
        _STAT_HASH_PATH.parent.mkdir(parents=True, exist_ok=True)
        tmp = _STAT_HASH_PATH.parent / f".file-hash-cache.tmp.{os.getpid()}.{random.randint(100000, 999999)}"
        tmp.write_text(json.dumps(data, separators=(",", ":")), encoding="utf-8")
        os.replace(tmp, _STAT_HASH_PATH)
        _STAT_HASH_DIRTY = False
    except Exception:
        pass


def _sha256_file_uncached(path: Path) -> str:
    h = hashlib.sha256()
    with path.open("rb") as f:
        while True:
            chunk = f.read(1024 * 1024)
            if not chunk:
                break
            h.update(chunk)
    return h.hexdigest()


def sha256_file(path: Path, st: os.stat_result | None = None, now_ns: int | None = None) -> str:
    global _STAT_HASH_DIRTY
    try:
        if st is None:
            st = os.stat(path)
        if now_ns is None:
            now_ns = time.time_ns()
        if (now_ns - st.st_mtime_ns) > _RACY_CLEAN_NS:
            cache = _load_stat_hash_cache()
            ckey = f"{st.st_dev}:{st.st_ino}:{st.st_size}:{st.st_mtime_ns}"
            cached = cache.get(ckey)
            if cached is not None:
                return cached
            digest = _sha256_file_uncached(path)
            cache[ckey] = digest
            _STAT_HASH_DIRTY = True
            return digest
    except OSError:
        pass
    return _sha256_file_uncached(path)


def _hash_files_batch(items: list[tuple[Path, os.stat_result | None]], now_ns: int) -> dict[Path, str]:
    global _STAT_HASH_DIRTY
    results: dict[Path, str] = {}
    to_hash: list[tuple[Path, str | None]] = []
    cache = _load_stat_hash_cache()
    for p, st in items:
        try:
            if st is None:
                st = os.stat(p)
            if (now_ns - st.st_mtime_ns) > _RACY_CLEAN_NS:
                ckey = f"{st.st_dev}:{st.st_ino}:{st.st_size}:{st.st_mtime_ns}"
                cached = cache.get(ckey)
                if cached is not None:
                    results[p] = cached
                    continue
                to_hash.append((p, ckey))
            else:
                to_hash.append((p, None))
        except OSError:
            to_hash.append((p, None))

    if len(to_hash) >= 4:
        workers = min(16, max(4, os.cpu_count() or 8), len(to_hash))
        with ThreadPoolExecutor(max_workers=workers) as ex:
            digests = list(ex.map(lambda item: _sha256_file_uncached(item[0]), to_hash))
        for (p, ckey), digest in zip(to_hash, digests):
            results[p] = digest
            if ckey is not None:
                cache[ckey] = digest
                _STAT_HASH_DIRTY = True
    else:
        for p, ckey in to_hash:
            digest = _sha256_file_uncached(p)
            results[p] = digest
            if ckey is not None:
                cache[ckey] = digest
                _STAT_HASH_DIRTY = True
    return results


def _collect_tree_entries(target: Path, skip_names: set[str]) -> list[tuple[Path, bool, os.stat_result | None]]:
    out: list[tuple[Path, bool, os.stat_result | None]] = []
    stack = [target]
    while stack:
        cur = stack.pop()
        try:
            with os.scandir(cur) as it:
                entries = list(it)
        except OSError:
            continue
        dirs: list[Path] = []
        files: list[tuple[Path, bool, os.stat_result | None]] = []
        for entry in entries:
            name = entry.name
            if name in skip_names:
                continue
            p = Path(entry.path)
            try:
                st = entry.stat(follow_symlinks=False)
            except OSError:
                files.append((p, False, None))
                continue
            mode = st.st_mode
            if stat.S_ISLNK(mode):
                files.append((p, True, st))
            elif stat.S_ISDIR(mode):
                dirs.append(p)
            else:
                files.append((p, False, st))
        files.sort(key=lambda x: x[0].name)
        out.extend(files)
        dirs.sort(key=lambda d: d.name, reverse=True)
        stack.extend(dirs)
    return out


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
    entries = _collect_tree_entries(target, skip_names)
    entries.sort(key=lambda item: item[0].relative_to(root).as_posix())
    now_ns = time.time_ns()
    file_items = [(p, st) for p, is_link, st in entries if not is_link]
    digests = _hash_files_batch(file_items, now_ns) if file_items else {}
    for p, is_link, _ in entries:
        rp = p.relative_to(root).as_posix()
        if is_link:
            hasher.update(f"LINK:{rp}->{os.readlink(p)}\n".encode())
        else:
            hasher.update(f"FILE:{rp}:{digests[p]}\n".encode())


def hash_git_inputs(root: Path, git_paths: list[str], hasher) -> bool:
    if not git_paths:
        return True
    tree_specs = ["HEAD", *(f"HEAD:{p}" for p in git_paths)]
    # Launch rev-parse and status concurrently to cut git wall-clock latency in half
    p_rev = subprocess.Popen(
        ["git", "-C", str(root), "rev-parse", *tree_specs],
        stdout=subprocess.PIPE,
        stderr=subprocess.PIPE,
        text=True,
    )
    p_st = subprocess.Popen(
        ["git", "-C", str(root), "status", "--porcelain=v1", "-z", "-uall", "--", *git_paths],
        stdout=subprocess.PIPE,
        stderr=subprocess.PIPE,
    )
    rev_out, _ = p_rev.communicate()
    st_out, _ = p_st.communicate()

    if p_rev.returncode == 0:
        lines = rev_out.splitlines()
        if len(lines) != len(git_paths) + 1:
            return False
        for p, oid in zip(git_paths, lines[1:]):
            hasher.update(f"GIT_TREE:{p}:{oid}\n".encode())
    else:
        head_chk = subprocess.run(
            ["git", "-C", str(root), "rev-parse", "--verify", "HEAD"],
            stdout=subprocess.DEVNULL,
            stderr=subprocess.DEVNULL,
        )
        if head_chk.returncode != 0:
            return False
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

    if p_st.returncode != 0:
        return False

    items = st_out.split(b"\0")
    i = 0
    dirty: list[tuple[str, str, str]] = []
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

    now_ns = time.time_ns()
    dirty_stats: list[tuple[str, str, str, Path, os.stat_result | None]] = []
    dirty_files: list[tuple[Path, os.stat_result | None]] = []
    for status, rel, orig in dirty:
        full = root / rel
        try:
            st = os.lstat(full)
        except OSError:
            st = None
        dirty_stats.append((status, rel, orig, full, st))
        if st is not None and stat.S_ISREG(st.st_mode):
            dirty_files.append((full, st))
    digests = _hash_files_batch(dirty_files, now_ns) if dirty_files else {}

    for status, rel, orig, full, st in dirty_stats:
        if st is None:
            hasher.update(f"DIRTY:{status}:{rel}:{orig}:DELETED\n".encode("utf-8", errors="surrogateescape"))
        elif stat.S_ISLNK(st.st_mode):
            hasher.update(
                f"DIRTY:{status}:{rel}:{orig}:LINK:{os.readlink(full)}\n".encode("utf-8", errors="surrogateescape")
            )
        elif stat.S_ISREG(st.st_mode):
            hasher.update(
                f"DIRTY:{status}:{rel}:{orig}:FILE:{digests[full]}\n".encode("utf-8", errors="surrogateescape")
            )
        elif stat.S_ISDIR(st.st_mode):
            hash_tree_direct(root, rel, hasher, {".git", ".DS_Store", "__pycache__", ".pytest_cache"})
    return True


def compute_key(root: Path, namespace: str, git_paths: list[str], extra_paths: list[str], salts: list[str]) -> str:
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
    _save_stat_hash_cache()
    return h.hexdigest()


def _resolve_git_meta(root: Path) -> tuple[str, str]:
    """Read Git HEAD SHA and index stat directly without spawning git."""
    dot_git = root / ".git"
    if not dot_git.exists():
        return "", ""
    if dot_git.is_file():
        try:
            text = dot_git.read_text(encoding="utf-8").strip()
            if not text.startswith("gitdir:"):
                return "", ""
            raw_gd = text[len("gitdir:"):].strip()
            gd = Path(raw_gd)
            if not gd.is_absolute():
                gd = (root / gd).resolve()
        except OSError:
            return "", ""
    else:
        gd = dot_git

    head_file = gd / "HEAD"
    index_file = gd / "index"
    if not head_file.is_file() or not index_file.is_file():
        return "", ""

    try:
        head_raw = head_file.read_text(encoding="utf-8").strip()
        head_sha = ""
        if head_raw.startswith("ref:"):
            ref = head_raw[len("ref:"):].strip()
            commondir_file = gd / "commondir"
            common_gd = gd
            if commondir_file.is_file():
                cd_raw = commondir_file.read_text(encoding="utf-8").strip()
                common_gd = Path(cd_raw) if Path(cd_raw).is_absolute() else (gd / cd_raw).resolve()
            ref_path = gd / ref
            if not ref_path.is_file():
                ref_path = common_gd / ref
            if ref_path.is_file():
                head_sha = ref_path.read_text(encoding="utf-8").strip()
            else:
                packed = common_gd / "packed-refs"
                if packed.is_file():
                    for line in packed.read_text(encoding="utf-8", errors="ignore").splitlines():
                        if not line or line.startswith("#") or line.startswith("^"):
                            continue
                        parts = line.split(" ", 1)
                        if len(parts) == 2 and parts[1].strip() == ref:
                            head_sha = parts[0].strip()
                            break
        else:
            head_sha = head_raw
        ist = os.stat(index_file)
        index_stat = f"{ist.st_size}:{int(ist.st_mtime)}:{ist.st_ino}"
        return head_sha, index_stat
    except OSError:
        return "", ""


def _salts_sig(namespace: str, git_paths: list[str], extra_paths: list[str], salts: list[str]) -> str:
    h = hashlib.sha256()
    h.update(f"NS:{namespace}\n".encode())
    for p in sorted(git_paths):
        h.update(f"GP:{p}\n".encode())
    for p in sorted(extra_paths):
        h.update(f"EP:{p}\n".encode())
    for s in sorted(salts):
        h.update(f"S:{s}\n".encode())
    return h.hexdigest()


def _any_path_newer_than(root: Path, rel_paths: list[str], ref_mtime_ns: int, skip_names: set[str]) -> bool:
    for rel in rel_paths:
        target = root / rel
        try:
            st = os.lstat(target)
        except OSError:
            return True
        if st.st_mtime_ns >= ref_mtime_ns:
            return True
        if not os.path.islink(target) and os.path.isdir(target):
            stack = [os.fspath(target)]
            while stack:
                cur = stack.pop()
                try:
                    with os.scandir(cur) as it:
                        for entry in it:
                            if entry.name in skip_names:
                                continue
                            try:
                                est = entry.stat(follow_symlinks=False)
                            except OSError:
                                return True
                            if est.st_mtime_ns >= ref_mtime_ns:
                                return True
                            if stat.S_ISDIR(est.st_mode):
                                stack.append(entry.path)
                except OSError:
                    return True
    return False


def output_stat(path: Path, sentinel: str = "") -> dict | None:
    if not path.exists():
        return None
    if path.is_file():
        st = path.stat()
        return {"kind": "file", "size": st.st_size, "mtime_ns": st.st_mtime_ns, "ino": st.st_ino}
    if path.is_dir():
        if sentinel:
            sp = path / sentinel
            if not sp.exists():
                return None
            st = sp.stat()
            return {"kind": "dir", "sentinel": sentinel, "size": st.st_size, "mtime_ns": st.st_mtime_ns, "ino": st.st_ino}
        try:
            has_child = any(path.iterdir())
        except OSError:
            return None
        if not has_child:
            return None
        st = path.stat()
        return {"kind": "dir", "mtime_ns": st.st_mtime_ns, "ino": st.st_ino}
    return None


def _output_shell_stat(path: Path, sentinel: str = "") -> str:
    target = (path / sentinel) if (sentinel and path.is_dir()) else path
    try:
        st = os.stat(target)
        return f"{st.st_size}:{int(st.st_mtime)}:{st.st_ino}"
    except OSError:
        return ""


def _stat_dict_matches(cur: dict, saved: dict | None) -> bool:
    if not isinstance(saved, dict):
        return False
    for k in ("kind", "sentinel", "size", "mtime_ns"):
        if cur.get(k) != saved.get(k):
            return False
    if "ino" in saved and cur.get("ino") != saved.get("ino"):
        return False
    return True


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
    return _stat_dict_matches(cur, data.get("stat"))


def try_l1_stamp_fastpath(
    root: Path,
    stamp_path: Path,
    out_path: Path,
    sentinel: str,
    namespace: str,
    git_paths: list[str],
    extra_paths: list[str],
    salts: list[str],
) -> str | None:
    """Fast L1 stat-fingerprint check without spawning git or hashing file contents."""
    if os.environ.get("PEBBLE_DISABLE_L1_FASTPATH") == "1":
        return None
    if not stamp_path.is_file():
        return None
    try:
        stamp_st = os.stat(stamp_path)
        if (time.time_ns() - stamp_st.st_mtime_ns) <= _RACY_CLEAN_NS:
            return None
        data = json.loads(stamp_path.read_text(encoding="utf-8"))
    except Exception:
        return None
    l1 = data.get("l1")
    key = data.get("key")
    if not isinstance(l1, dict) or not isinstance(key, str) or not key:
        return None
    cur_out = output_stat(out_path, sentinel)
    if cur_out is None or not _stat_dict_matches(cur_out, data.get("stat")):
        return None
    if l1.get("salts_sig") != _salts_sig(namespace, git_paths, extra_paths, salts):
        return None
    if git_paths:
        head_sha, index_stat = _resolve_git_meta(root)
        if not head_sha or not index_stat:
            return None
        if l1.get("git_head") != head_sha or l1.get("git_index_stat") != index_stat:
            return None
        if _any_path_newer_than(root, git_paths, stamp_st.st_mtime_ns, {".git", "node_modules", "build", ".gradle", ".DS_Store"}):
            return None
    if extra_paths:
        if _any_path_newer_than(root, extra_paths, stamp_st.st_mtime_ns, {".git", ".DS_Store"}):
            return None
    return key


def write_l1_sidecar(
    root: Path,
    stamp_path: Path,
    key: str,
    out_path: Path,
    sentinel: str,
    env_sig: str,
) -> None:
    l1_path = Path(str(stamp_path) + ".l1")
    out_sig = _output_shell_stat(out_path, sentinel)
    head_sha, index_stat = _resolve_git_meta(root)
    if not out_sig or not head_sha or not index_stat:
        try:
            l1_path.unlink()
        except OSError:
            pass
        return
    lines = [
        f"L1_KEY={shlex.quote(key)}",
        f"L1_KEY_SHORT={shlex.quote(key[:12])}",
        f"L1_OUT_STAT={shlex.quote(out_sig)}",
        f"L1_GIT_HEAD={shlex.quote(head_sha)}",
        f"L1_GIT_INDEX_STAT={shlex.quote(index_stat)}",
        f"L1_ENV_SIG={shlex.quote(env_sig)}",
    ]
    l1_path.parent.mkdir(parents=True, exist_ok=True)
    tmp = l1_path.parent / f".{l1_path.name}.tmp.{os.getpid()}.{random.randint(100000, 999999)}"
    tmp.write_text("\n".join(lines) + "\n", encoding="utf-8")
    os.replace(tmp, l1_path)


def write_stamp(
    root: Path,
    stamp_path: Path,
    key: str,
    out_path: Path,
    sentinel: str = "",
    namespace: str = "",
    git_paths: list[str] | None = None,
    extra_paths: list[str] | None = None,
    salts: list[str] | None = None,
    l1_env_sig: str | None = None,
) -> None:
    st = output_stat(out_path, sentinel)
    if st is None:
        return
    payload: dict = {"key": key, "stat": st}
    if namespace:
        head_sha, index_stat = _resolve_git_meta(root)
        if head_sha and index_stat:
            payload["l1"] = {
                "git_head": head_sha,
                "git_index_stat": index_stat,
                "salts_sig": _salts_sig(namespace, git_paths or [], extra_paths or [], salts or []),
            }
    stamp_path.parent.mkdir(parents=True, exist_ok=True)
    tmp = stamp_path.parent / f".{stamp_path.name}.tmp.{os.getpid()}.{random.randint(100000, 999999)}"
    tmp.write_text(json.dumps(payload) + "\n", encoding="utf-8")
    os.replace(tmp, stamp_path)
    if l1_env_sig is not None:
        write_l1_sidecar(root, stamp_path, key, out_path, sentinel, l1_env_sig)


def prune_namespace(ns_dir: Path, max_entries: int) -> None:
    if max_entries <= 0 or not ns_dir.is_dir():
        return
    entries = []
    with os.scandir(ns_dir) as it:
        for entry in it:
            name = entry.name
            if name.startswith(".") or name.endswith(".lock"):
                continue
            try:
                entries.append((entry.stat().st_mtime, Path(entry.path)))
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
        if args.key_out:
            try:
                Path(args.key_out).unlink()
            except OSError:
                pass
        return 1
    root = Path(args.root).resolve()
    out_path = Path(args.output)
    if not out_path.is_absolute():
        out_path = root / out_path
    stamp_path = Path(args.stamp)
    if not stamp_path.is_absolute():
        stamp_path = root / stamp_path

    if not args.key:
        l1_key = try_l1_stamp_fastpath(
            root, stamp_path, out_path, args.sentinel, args.namespace, args.git_path, args.extra_path, args.salt
        )
        if l1_key is not None:
            if args.l1_env_sig is not None:
                write_l1_sidecar(root, stamp_path, l1_key, out_path, args.sentinel, args.l1_env_sig)
            if args.quiet is False:
                print(f"{args.namespace}: up-to-date ({l1_key[:12]})")
            return 0

    key = args.key or compute_key(root, args.namespace, args.git_path, args.extra_path, args.salt)
    if stamp_matches(stamp_path, key, out_path, args.sentinel):
        if args.l1_env_sig is not None:
            write_l1_sidecar(root, stamp_path, key, out_path, args.sentinel, args.l1_env_sig)
        if args.quiet is False:
            print(f"{args.namespace}: up-to-date ({key[:12]})")
        return 0
    cache_entry = default_cache_root() / args.namespace / key / "payload"
    if cache_entry.exists():
        try:
            method = atomic_clone_into(cache_entry, out_path)
            if args.executable and out_path.is_file():
                os.chmod(out_path, out_path.stat().st_mode | 0o111)
            write_stamp(
                root,
                stamp_path,
                key,
                out_path,
                args.sentinel,
                namespace=args.namespace,
                git_paths=args.git_path,
                extra_paths=args.extra_path,
                salts=args.salt,
                l1_env_sig=args.l1_env_sig,
            )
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
    write_stamp(
        root,
        stamp_path,
        key,
        out_path,
        args.sentinel,
        namespace=args.namespace,
        git_paths=args.git_path,
        extra_paths=args.extra_path,
        salts=args.salt,
        l1_env_sig=args.l1_env_sig,
    )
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
    pf.add_argument("--l1-env-sig", default=None)
    pf.set_defaults(func=cmd_fetch)

    ps = sub.add_parser("store")
    add_common(ps)
    ps.add_argument("--key", default="")
    ps.add_argument("--output", required=True)
    ps.add_argument("--stamp", required=True)
    ps.add_argument("--sentinel", default="")
    ps.add_argument("--max-entries", type=int, default=6)
    ps.add_argument("--l1-env-sig", default=None)
    ps.set_defaults(func=cmd_store)
    return p


def main() -> int:
    parser = build_parser()
    args = parser.parse_args()
    return args.func(args)


if __name__ == "__main__":
    sys.exit(main())
