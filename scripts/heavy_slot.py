#!/usr/bin/env python3
"""Host-wide heavy build/test concurrency slot limiter and kernel flock supervisor.

Uses POSIX kernel flock(2) via Python's standard library fcntl.flock so it works
identically on macOS (without Homebrew util-linux) and Linux, interoperates with
util-linux flock(1) on the same lock inode, prevents FD leaks to background child
daemons via O_CLOEXEC + close_fds=True, and automatically releases locks when a
holder process crashes or receives SIGKILL.
"""

from __future__ import annotations

import argparse
import errno
import fcntl
import os
import platform
import random
import signal
import subprocess
import sys
import time
from datetime import datetime, timezone
from pathlib import Path
from typing import Dict, List, Optional, Sequence, Tuple

DEFAULT_SLOT_DIR = "/tmp/pebble-heavy-build-slots"
DEFAULT_TIMEOUT_SEC = 1800
DEFAULT_HEARTBEAT_SEC = 30
MAX_AUTO_SLOTS = 4
MAX_DARWIN_AUTO_SLOTS = 2
LOW_MEM_DARWIN_GIB = 16.0
PRIORITY_MAP = {"high": 0, "normal": 1}


def parse_proc_meminfo_bytes(text: str) -> int:
    for line in text.splitlines():
        if line.startswith("MemTotal:"):
            parts = line.split()
            if len(parts) >= 2 and parts[1].isdigit():
                return int(parts[1]) * 1024
    return 0


def detect_total_memory_bytes() -> int:
    """Detect host physical memory in bytes on macOS and Linux using stdlib first."""
    try:
        page_size = os.sysconf("SC_PAGE_SIZE")
        phys_pages = os.sysconf("SC_PHYS_PAGES")
        if page_size > 0 and phys_pages > 0:
            return int(page_size) * int(phys_pages)
    except (AttributeError, OSError, ValueError):
        pass

    meminfo = Path("/proc/meminfo")
    if meminfo.is_file():
        try:
            total = parse_proc_meminfo_bytes(meminfo.read_text(encoding="utf-8", errors="replace"))
            if total > 0:
                return total
        except OSError:
            pass

    if platform.system() == "Darwin":
        try:
            out = subprocess.check_output(
                ["sysctl", "-n", "hw.memsize"], text=True, stderr=subprocess.DEVNULL
            ).strip()
            if out.isdigit():
                return int(out)
        except (OSError, subprocess.SubprocessError):
            pass

    return 0


def compute_default_slots(
    cpus: Optional[int] = None,
    ram_bytes: Optional[int] = None,
    system: Optional[str] = None,
) -> int:
    """Compute conservative default heavy build/test concurrency slots for host hardware.

    Target profile examples:
      - 4c / 8 GiB CI VM        -> 1 slot
      - 10c / 16 GiB Mac mini   -> 1 slot  (Darwin <= 16 GiB capped to avoid OOM/thrashing)
      - 8-12c / 31 GiB Linux    -> 2-3 slots
      - 14-18c / 48 GiB MBP     -> 2 slots (Darwin capped at MAX_DARWIN_AUTO_SLOTS=2)
    """
    if cpus is None:
        cpus = os.cpu_count() or 1
    if ram_bytes is None:
        ram_bytes = detect_total_memory_bytes()
    if system is None:
        system = platform.system()

    effective_cpus = max(1, int(cpus))
    cpu_slots = max(1, effective_cpus // 4)
    ram_gib = (ram_bytes or 0) / float(1024 ** 3)
    if ram_gib > 0:
        ram_slots = max(1, int(ram_gib // 8))
        slots = min(cpu_slots, ram_slots)
    else:
        slots = cpu_slots

    if system == "Darwin":
        if 0 < ram_gib <= LOW_MEM_DARWIN_GIB:
            return 1
        return max(1, min(slots, MAX_DARWIN_AUTO_SLOTS))

    return max(1, min(slots, MAX_AUTO_SLOTS))


def compute_slot_cpu_budget(slots: int, cpus: Optional[int] = None) -> int:
    """Split host logical CPUs fairly across concurrent heavy slots."""
    effective_cpus = max(1, int(cpus if cpus is not None else (os.cpu_count() or 1)))
    slot_count = max(1, int(slots))
    per_slot = max(2, effective_cpus // slot_count)
    return max(1, min(effective_cpus, per_slot))


def apply_go_cpu_budget(child_env: Dict[str, str], slots: int, cpus: Optional[int] = None) -> int:
    """Cap Go build/test parallelism per slot so concurrent slots don't thrash the host."""
    budget = compute_slot_cpu_budget(slots, cpus=cpus)
    child_env["PEBBLE_HEAVY_SLOT_CPUS"] = str(budget)
    if child_env.get("PEBBLE_HEAVY_SLOT_NO_GO_BUDGET") == "1":
        return budget
    if not str(child_env.get("GOMAXPROCS", "")).strip():
        child_env["GOMAXPROCS"] = str(budget)
    raw_goflags = str(child_env.get("GOFLAGS", "")).strip()
    tokens = raw_goflags.split() if raw_goflags else []
    has_p = any(t == "-p" or t.startswith("-p=") for t in tokens)
    if not has_p:
        tokens.append(f"-p={budget}")
        child_env["GOFLAGS"] = " ".join(tokens)
    return budget


def parse_positive_int(raw: str, name: str) -> int:
    try:
        val = int(str(raw).strip())
    except ValueError as exc:
        raise ValueError(f"{name} must be a positive integer (got {raw!r})") from exc
    if val <= 0:
        raise ValueError(f"{name} must be a positive integer (got {raw!r})")
    return val


def parse_non_negative_int(raw: str, name: str) -> int:
    try:
        val = int(str(raw).strip())
    except ValueError as exc:
        raise ValueError(f"{name} must be a non-negative integer (got {raw!r})") from exc
    if val < 0:
        raise ValueError(f"{name} must be a non-negative integer (got {raw!r})")
    return val


def ensure_shared_dir(path: Path) -> None:
    path.mkdir(parents=True, exist_ok=True)
    try:
        os.chmod(path, 0o1777)
    except OSError:
        pass


def open_lock_fd(path: Path) -> int:
    ensure_shared_dir(path.parent)
    flags = os.O_CREAT | os.O_RDWR
    if hasattr(os, "O_CLOEXEC"):
        flags |= os.O_CLOEXEC
    fd = os.open(str(path), flags, 0o666)
    try:
        os.chmod(path, 0o666)
    except OSError:
        pass
    return fd


def try_flock_ex(fd: int) -> bool:
    try:
        fcntl.flock(fd, fcntl.LOCK_EX | fcntl.LOCK_NB)
        return True
    except BlockingIOError:
        return False
    except OSError as exc:
        if exc.errno in (errno.EACCES, errno.EAGAIN, errno.EWOULDBLOCK):
            return False
        raise


def format_metadata(
    pid: int,
    label: str,
    priority: str,
    repo: str,
    cmd: Sequence[str],
    started: Optional[str] = None,
) -> str:
    ts = started or datetime.now(timezone.utc).strftime("%Y-%m-%dT%H:%M:%SZ")
    args_preview = " ".join(cmd)[:200]
    lines = [
        f"pid={pid}",
        f"label={label}",
        f"priority={priority}",
        f"repo={repo}",
        f"started={ts}",
        f"args={args_preview}",
    ]
    return "\n".join(lines) + "\n"


def parse_metadata_text(text: str) -> Dict[str, str]:
    info: Dict[str, str] = {}
    for line in text.splitlines():
        if "=" not in line:
            continue
        k, v = line.split("=", 1)
        info[k.strip()] = v.strip()
    return info


def read_metadata_file(path: Path) -> Dict[str, str]:
    try:
        if not path.is_file():
            return {}
        return parse_metadata_text(path.read_text(encoding="utf-8", errors="replace"))
    except OSError:
        return {}


def write_metadata_fd(fd: int, content: str) -> None:
    try:
        os.lseek(fd, 0, os.SEEK_SET)
        os.ftruncate(fd, 0)
        os.write(fd, content.encode("utf-8", errors="replace"))
        os.fsync(fd)
    except OSError:
        pass


def clear_metadata_fd(fd: int) -> None:
    try:
        os.lseek(fd, 0, os.SEEK_SET)
        os.ftruncate(fd, 0)
    except OSError:
        pass


def write_holder_sidecar(path: Path, content: str) -> None:
    try:
        path.write_text(content, encoding="utf-8")
        try:
            os.chmod(path, 0o666)
        except OSError:
            pass
    except OSError:
        pass


def remove_holder_sidecar(path: Path, owner_pid: int) -> None:
    try:
        if not path.is_file():
            return
        info = read_metadata_file(path)
        if not info or info.get("pid") == str(owner_pid):
            path.unlink(missing_ok=True)
    except OSError:
        pass


class SlotPool:
    """Manages either a multi-slot lock directory or a single/multi lock-file pool."""

    def __init__(
        self,
        *,
        slot_dir: Optional[Path],
        lock_file: Optional[Path],
        slots: int,
    ) -> None:
        if lock_file is not None:
            self.mode = "file"
            self.lock_file = lock_file
            self.slot_dir = lock_file.parent
            self.queue_dir = Path(f"{lock_file}.queue")
        else:
            self.mode = "dir"
            self.lock_file = None
            self.slot_dir = slot_dir or Path(DEFAULT_SLOT_DIR)
            self.queue_dir = self.slot_dir / "queue"
        self.slots = slots

    def slot_path(self, index: int) -> Path:
        if self.mode == "file":
            assert self.lock_file is not None
            if self.slots == 1:
                return self.lock_file
            return Path(f"{self.lock_file}.slot-{index}")
        return self.slot_dir / f"slot-{index}.lock"

    def holder_path(self, index: int) -> Path:
        sp = self.slot_path(index)
        if self.mode == "file":
            return Path(f"{sp}.holder")
        return sp

    def canonical_id(self) -> str:
        target = self.lock_file if self.mode == "file" else self.slot_dir
        assert target is not None
        try:
            ensure_shared_dir(target.parent if self.mode == "file" else target)
        except OSError:
            pass
        return os.path.realpath(str(target))

    def probe_and_clean_slots(self) -> List[Tuple[int, bool, Dict[str, str]]]:
        """Return [(slot_idx, is_busy, metadata)] and wipe stale metadata on unlocked slots."""
        result: List[Tuple[int, bool, Dict[str, str]]] = []
        for idx in range(1, self.slots + 1):
            sp = self.slot_path(idx)
            hp = self.holder_path(idx)
            if not sp.exists():
                if self.mode == "file" and hp.is_file():
                    hp.unlink(missing_ok=True)
                result.append((idx, False, {}))
                continue
            fd: Optional[int] = None
            try:
                fd = open_lock_fd(sp)
                if try_flock_ex(fd):
                    # Slot is free; wipe any leftover metadata from a crashed holder.
                    if self.mode == "dir":
                        clear_metadata_fd(fd)
                    else:
                        hp.unlink(missing_ok=True)
                    result.append((idx, False, {}))
                else:
                    result.append((idx, True, read_metadata_file(hp)))
            except OSError:
                result.append((idx, True, read_metadata_file(hp)))
            finally:
                if fd is not None:
                    try:
                        os.close(fd)
                    except OSError:
                        pass
        return result

    def format_active_summary(self) -> str:
        statuses = self.probe_and_clean_slots()
        active_parts: List[str] = []
        for idx, busy, info in statuses:
            if not busy:
                continue
            label = info.get("label") or "unknown"
            pid = info.get("pid") or "?"
            prio = info.get("priority")
            repo = info.get("repo")
            repo_short = Path(repo).name if repo else ""
            detail = f"pid={pid}"
            if prio and prio != "normal":
                detail += f",prio={prio}"
            if repo_short:
                detail += f",repo={repo_short}"
            if self.mode == "file" and self.slots == 1:
                active_parts.append(f"{label}({detail})")
            else:
                active_parts.append(f"slot-{idx}={label}({detail})")
        return ", ".join(active_parts) if active_parts else "unknown"


class QueueTicket:
    """Flock-backed waiter ticket with atomic tmp->rename creation and crash auto-cleanup."""

    def __init__(self, queue_dir: Path, priority_num: int, meta: str) -> None:
        self.queue_dir = queue_dir
        self.priority_num = priority_num
        self.ts_ns = time.time_ns()
        self.pid = os.getpid()
        self.rand = random.randint(1000, 9999)
        self.name = f"{priority_num}-{self.ts_ns:020d}-{self.pid}-{self.rand}.ticket"
        self.path = queue_dir / self.name
        self.fd: Optional[int] = None
        self.meta = meta

    def enter(self) -> None:
        ensure_shared_dir(self.queue_dir)
        tmp_path = self.queue_dir / f".tmp-{self.pid}-{self.rand}-{time.time_ns()}"
        fd = open_lock_fd(tmp_path)
        try:
            fcntl.flock(fd, fcntl.LOCK_EX)
            write_metadata_fd(fd, self.meta)
            os.rename(str(tmp_path), str(self.path))
            self.fd = fd
        except Exception:
            try:
                tmp_path.unlink(missing_ok=True)
            except OSError:
                pass
            try:
                os.close(fd)
            except OSError:
                pass
            raise

    def leave(self) -> None:
        try:
            self.path.unlink(missing_ok=True)
        except OSError:
            pass
        if self.fd is not None:
            try:
                os.close(self.fd)
            except OSError:
                pass
            self.fd = None


def parse_ticket_key(name: str) -> Optional[Tuple[int, int, str]]:
    if not name.endswith(".ticket"):
        return None
    parts = name[:-7].split("-")
    if len(parts) < 3:
        return None
    try:
        return (int(parts[0]), int(parts[1]), name)
    except ValueError:
        return None


def scan_live_tickets(queue_dir: Path, own_name: Optional[str] = None) -> List[Tuple[int, int, str]]:
    """Return sorted live (locked) ticket keys and reap dead (unlocked) stale tickets."""
    if not queue_dir.is_dir():
        return []
    live: List[Tuple[int, int, str]] = []
    now = time.time()
    try:
        entries = list(queue_dir.iterdir())
    except OSError:
        return []

    for entry in entries:
        name = entry.name
        if name.startswith(".tmp-"):
            try:
                if now - entry.stat().st_mtime > 30:
                    entry.unlink(missing_ok=True)
            except OSError:
                pass
            continue
        key = parse_ticket_key(name)
        if key is None:
            continue
        if own_name is not None and name == own_name:
            live.append(key)
            continue
        fd: Optional[int] = None
        try:
            flags = os.O_RDWR
            if hasattr(os, "O_CLOEXEC"):
                flags |= os.O_CLOEXEC
            fd = os.open(str(entry), flags)
            if try_flock_ex(fd):
                # Unlocked ticket => owning waiter exited or crashed; reap while holding LOCK_EX.
                try:
                    entry.unlink(missing_ok=True)
                except OSError:
                    pass
            else:
                live.append(key)
        except FileNotFoundError:
            continue
        except OSError:
            # Treat unreadable/foreign-permission ticket conservatively as live if recent.
            live.append(key)
        finally:
            if fd is not None:
                try:
                    os.close(fd)
                except OSError:
                    pass
    live.sort()
    return live


def try_acquire_any_slot(
    pool: SlotPool,
    meta: str,
) -> Optional[Tuple[int, int]]:
    """Attempt non-blocking acquisition of any slot in pool; returns (slot_idx, fd) or None."""
    for idx in range(1, pool.slots + 1):
        sp = pool.slot_path(idx)
        fd: Optional[int] = None
        try:
            fd = open_lock_fd(sp)
            if try_flock_ex(fd):
                if pool.mode == "dir":
                    write_metadata_fd(fd, meta)
                else:
                    write_holder_sidecar(pool.holder_path(idx), meta)
                return (idx, fd)
            os.close(fd)
            fd = None
        except OSError:
            if fd is not None:
                try:
                    os.close(fd)
                except OSError:
                    pass
    return None


def release_slot(pool: SlotPool, slot_idx: int, fd: int, owner_pid: int) -> None:
    try:
        if pool.mode == "dir":
            clear_metadata_fd(fd)
        else:
            remove_holder_sidecar(pool.holder_path(slot_idx), owner_pid)
    finally:
        try:
            os.close(fd)
        except OSError:
            pass


def acquire_slot(
    pool: SlotPool,
    *,
    label: str,
    priority: str,
    timeout_sec: int,
    cmd: Sequence[str],
    log_prefix: str,
    verbose: bool = False,
    heartbeat_sec: int = DEFAULT_HEARTBEAT_SEC,
) -> Tuple[int, int, float]:
    """Acquire a slot with priority/FIFO fairness and clear wait diagnostics."""
    prio_num = PRIORITY_MAP[priority]
    pid = os.getpid()
    repo = os.getcwd()
    meta = format_metadata(pid=pid, label=label, priority=priority, repo=repo, cmd=cmd)

    # Fast path: if no strictly higher-priority waiter is queued, try immediate non-blocking lock.
    live_existing = scan_live_tickets(pool.queue_dir)
    higher_waiting = any(k[0] < prio_num for k in live_existing)
    if not higher_waiting:
        acquired = try_acquire_any_slot(pool, meta)
        if acquired is not None:
            idx, fd = acquired
            if verbose:
                sys.stderr.write(
                    f"{log_prefix} acquired slot {idx}/{pool.slots} immediately (label={label}, priority={priority})\n"
                )
                sys.stderr.flush()
            return idx, fd, 0.0

    # Contended path: register a flock-backed ticket in queue/.
    ticket = QueueTicket(pool.queue_dir, prio_num, meta)
    ticket.enter()
    start_mono = time.monotonic()
    last_heartbeat = start_mono
    poll_sleep = 0.04
    logged_wait = False

    try:
        while True:
            live = scan_live_tickets(pool.queue_dir, own_name=ticket.name)
            my_key = (ticket.priority_num, ticket.ts_ns, ticket.name)
            ahead_higher = sum(1 for k in live if k[0] < my_key[0])
            ahead_total = sum(1 for k in live if k < my_key)

            can_try = False
            if ahead_higher == 0:
                if ahead_total == 0:
                    can_try = True
                elif ahead_total < pool.slots:
                    # Only try if more slots are free than tickets ahead of us.
                    free_count = sum(1 for _, busy, _ in pool.probe_and_clean_slots() if not busy)
                    if free_count > ahead_total:
                        can_try = True

            if can_try:
                acquired = try_acquire_any_slot(pool, meta)
                if acquired is not None:
                    idx, fd = acquired
                    waited = time.monotonic() - start_mono
                    if logged_wait or verbose:
                        sys.stderr.write(
                            f"{log_prefix} acquired slot {idx}/{pool.slots} after {waited:.1f}s "
                            f"(label={label}, priority={priority})\n"
                        )
                        sys.stderr.flush()
                    return idx, fd, waited

            now_mono = time.monotonic()
            elapsed = now_mono - start_mono
            if not logged_wait:
                active = pool.format_active_summary()
                target_desc = str(pool.lock_file) if pool.mode == "file" else str(pool.slot_dir)
                sys.stderr.write(
                    f"{log_prefix} waiting for slot (slots={pool.slots}, label={label}, "
                    f"priority={priority}, queue_ahead={ahead_total}, lock={target_desc}; active: {active})\n"
                )
                sys.stderr.flush()
                logged_wait = True
                last_heartbeat = now_mono
            elif heartbeat_sec > 0 and (now_mono - last_heartbeat) >= heartbeat_sec:
                active = pool.format_active_summary()
                sys.stderr.write(
                    f"{log_prefix} still waiting after {int(elapsed)}s (label={label}, "
                    f"priority={priority}, queue_ahead={ahead_total}; active: {active})\n"
                )
                sys.stderr.flush()
                last_heartbeat = now_mono

            if timeout_sec > 0 and elapsed >= timeout_sec:
                active = pool.format_active_summary()
                target_desc = str(pool.lock_file) if pool.mode == "file" else str(pool.slot_dir)
                sys.stderr.write(
                    f"{log_prefix} ERROR: timed out after {timeout_sec}s waiting for {target_desc} "
                    f"(label={label}, priority={priority}; active: {active})\n"
                )
                sys.stderr.flush()
                raise TimeoutError("heavy slot wait timeout")

            time.sleep(poll_sleep)
            if poll_sleep < 0.08:
                poll_sleep = 0.08
            elif poll_sleep < 0.15:
                poll_sleep = 0.15
    finally:
        ticket.leave()


def run_child_under_lock(
    cmd: Sequence[str],
    *,
    env: Dict[str, str],
    nice_inc: int = 0,
) -> int:
    """Spawn child with close_fds=True and forward termination signals cleanly."""
    run_cmd = list(cmd)
    if nice_inc != 0:
        # Use preexec nice adjustment if available, or fall back to nice binary.
        def _apply_nice() -> None:
            try:
                os.nice(nice_inc)
            except OSError:
                pass

        preexec = _apply_nice
    else:
        preexec = None

    proc = subprocess.Popen(run_cmd, env=env, close_fds=True, preexec_fn=preexec)

    def _forward_signal(signum: int, _frame: object) -> None:
        if proc.poll() is None:
            try:
                proc.send_signal(signum)
            except OSError:
                pass

    old_handlers: Dict[int, object] = {}
    for sig in (signal.SIGINT, signal.SIGTERM, signal.SIGHUP):
        try:
            old_handlers[sig] = signal.getsignal(sig)
            signal.signal(sig, _forward_signal)
        except (OSError, ValueError):
            pass

    try:
        while True:
            try:
                rc = proc.wait()
                break
            except KeyboardInterrupt:
                _forward_signal(signal.SIGINT, None)
        if rc < 0:
            return 128 + (-rc)
        return rc
    finally:
        for sig, prev in old_handlers.items():
            try:
                signal.signal(sig, prev)  # type: ignore[arg-type]
            except (OSError, ValueError):
                pass


def print_status(pool: SlotPool) -> int:
    cpus = os.cpu_count() or 1
    ram_bytes = detect_total_memory_bytes()
    ram_gib = ram_bytes / float(1024 ** 3) if ram_bytes > 0 else 0.0
    default_slots = compute_default_slots(cpus, ram_bytes)
    target = str(pool.lock_file) if pool.mode == "file" else str(pool.slot_dir)
    print(
        f"pool={target} mode={pool.mode} slots={pool.slots} "
        f"(default={default_slots}, cpus={cpus}, ram={ram_gib:.1f}GiB)"
    )
    for idx, busy, info in pool.probe_and_clean_slots():
        state = "BUSY" if busy else "FREE"
        if busy:
            summary = " ".join(f"{k}={v}" for k, v in info.items()) or "unknown"
            print(f"  slot-{idx}: {state} {summary}")
        else:
            print(f"  slot-{idx}: {state}")
    live = scan_live_tickets(pool.queue_dir)
    print(f"  waiting={len(live)}")
    for prio, _ts, name in live:
        info = read_metadata_file(pool.queue_dir / name)
        label = info.get("label", "unknown")
        pid = info.get("pid", "?")
        print(f"    ticket {name}: priority={prio} label={label} pid={pid}")
    return 0


def build_arg_parser() -> argparse.ArgumentParser:
    p = argparse.ArgumentParser(
        prog="heavy-slot.sh",
        description="Host-wide heavy build/test concurrency slot limiter (macOS + Linux kernel flock).",
    )
    p.add_argument("--label", default="", help="Human-readable label for wait logs")
    p.add_argument("--slots", default=None, help="Override slot pool size (positive int)")
    p.add_argument("--dir", dest="slot_dir", default=None, help=f"Shared lock directory (default: {DEFAULT_SLOT_DIR})")
    p.add_argument("--lock-file", dest="lock_file", default=None, help="Single/multi lock-file path mode")
    p.add_argument(
        "--priority",
        choices=("high", "normal"),
        default=os.environ.get("PEBBLE_HEAVY_SLOT_PRIORITY", "normal") or "normal",
        help="Wait queue priority (default: normal)",
    )
    p.add_argument("--timeout", default=None, help=f"Wait timeout in seconds, 0=forever (default: {DEFAULT_TIMEOUT_SEC})")
    p.add_argument("--nice", default="0", help="Optional nice increment for child process (default: 0)")
    p.add_argument("--held-env", default="PEBBLE_HEAVY_SLOT_HELD", help="Env var tracking re-entrancy")
    p.add_argument("--held-value", default=None, help="Explicit re-entrancy value to store in --held-env")
    p.add_argument("--log-prefix", default="[heavy-slot]", help="Stderr log prefix")
    p.add_argument("--status", action="store_true", help="Print current slot pool status and exit")
    p.add_argument("--print-slots", action="store_true", help="Print resolved default slot count and exit")
    p.add_argument("cmd", nargs=argparse.REMAINDER, help="Command to execute under the slot lock")
    return p


def main(argv: Optional[Sequence[str]] = None) -> int:
    parser = build_arg_parser()
    args = parser.parse_args(argv)

    cmd = list(args.cmd)
    if cmd and cmd[0] == "--":
        cmd = cmd[1:]

    if args.lock_file:
        slots_raw = args.slots or "1"
    else:
        slots_raw = args.slots or os.environ.get("PEBBLE_HEAVY_SLOTS", "").strip()

    try:
        if slots_raw:
            slots = parse_positive_int(slots_raw, "--slots/PEBBLE_HEAVY_SLOTS")
        else:
            slots = compute_default_slots()
        timeout_raw = (
            args.timeout
            if args.timeout is not None
            else os.environ.get("PEBBLE_HEAVY_SLOT_TIMEOUT", str(DEFAULT_TIMEOUT_SEC))
        )
        timeout_sec = parse_non_negative_int(timeout_raw, "--timeout/PEBBLE_HEAVY_SLOT_TIMEOUT")
        nice_inc = parse_non_negative_int(args.nice, "--nice")
        heartbeat_sec = parse_non_negative_int(
            os.environ.get("PEBBLE_HEAVY_SLOT_HEARTBEAT", str(DEFAULT_HEARTBEAT_SEC)),
            "PEBBLE_HEAVY_SLOT_HEARTBEAT",
        )
    except ValueError as exc:
        sys.stderr.write(f"{args.log_prefix} ERROR: {exc}\n")
        return 2

    if args.print_slots:
        print(slots)
        return 0

    lock_file = Path(args.lock_file) if args.lock_file else None
    slot_dir_str = args.slot_dir or os.environ.get("PEBBLE_HEAVY_SLOT_DIR", "").strip() or DEFAULT_SLOT_DIR
    slot_dir = None if lock_file is not None else Path(slot_dir_str)
    pool = SlotPool(slot_dir=slot_dir, lock_file=lock_file, slots=slots)

    if args.status:
        return print_status(pool)

    if not cmd:
        sys.stderr.write(f"{args.log_prefix} ERROR: missing command to execute\n")
        return 2

    held_env = args.held_env
    held_val = args.held_value if args.held_value is not None else pool.canonical_id()

    # Bypass if explicitly disabled (slot-dir mode only) or already re-entrant on the same pool.
    bypass = (
        (pool.mode == "dir" and os.environ.get("PEBBLE_NO_HEAVY_SLOT") == "1")
        or (held_env and os.environ.get(held_env) == held_val)
    )
    if bypass:
        return run_child_under_lock(cmd, env=os.environ.copy(), nice_inc=nice_inc)

    label = args.label or Path(cmd[0]).name
    verbose = os.environ.get("PEBBLE_HEAVY_SLOT_VERBOSE") == "1"

    try:
        slot_idx, lock_fd, _waited = acquire_slot(
            pool,
            label=label,
            priority=args.priority,
            timeout_sec=timeout_sec,
            cmd=cmd,
            log_prefix=args.log_prefix,
            verbose=verbose,
            heartbeat_sec=heartbeat_sec,
        )
    except TimeoutError:
        return 124

    owner_pid = os.getpid()
    child_env = os.environ.copy()
    if held_env:
        child_env[held_env] = held_val
    if pool.mode == "dir":
        child_env["PEBBLE_HEAVY_SLOT_INDEX"] = str(slot_idx)
        child_env["PEBBLE_HEAVY_SLOT_TOTAL"] = str(pool.slots)
        apply_go_cpu_budget(child_env, pool.slots)

    try:
        return run_child_under_lock(cmd, env=child_env, nice_inc=nice_inc)
    finally:
        release_slot(pool, slot_idx, lock_fd, owner_pid)


if __name__ == "__main__":
    sys.exit(main())
