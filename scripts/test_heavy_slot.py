from __future__ import annotations

import fcntl
import os
import shutil
import signal
import subprocess
import sys
import tempfile
import time
import unittest
from pathlib import Path

SCRIPTS_DIR = Path(__file__).resolve().parent
REPO_ROOT = SCRIPTS_DIR.parent
HEAVY_SLOT_SH = SCRIPTS_DIR / "heavy-slot.sh"
HEAVY_SLOT_PY = SCRIPTS_DIR / "heavy_slot.py"
ANDROID_GRADLE_SH = SCRIPTS_DIR / "android-gradle.sh"

sys.path.insert(0, str(SCRIPTS_DIR))
import heavy_slot  # noqa: E402


class HeavySlotTests(unittest.TestCase):
    def _clean_env(self, extra: dict[str, str] | None = None) -> dict[str, str]:
        env = os.environ.copy()
        for k in (
            "PEBBLE_HEAVY_SLOT_HELD",
            "PEBBLE_HEAVY_SLOT_INDEX",
            "PEBBLE_HEAVY_SLOT_TOTAL",
            "PEBBLE_NO_HEAVY_SLOT",
            "PEBBLE_HEAVY_SLOTS",
            "PEBBLE_HEAVY_SLOT_DIR",
            "PEBBLE_HEAVY_SLOT_TIMEOUT",
            "PEBBLE_HEAVY_SLOT_PRIORITY",
            "PEBBLE_ANDROID_LOCK_HELD_PATH",
            "PEBBLE_ANDROID_LOCK_FILE",
            "PEBBLE_ANDROID_LOCK_SLOTS",
            "PEBBLE_ANDROID_LOCK_TIMEOUT",
            "PEBBLE_ANDROID_LOCK_BACKEND",
            "PEBBLE_NO_GRADLE_LOCK",
            "PEBBLE_ANDROID_USE_HEAVY_SLOT",
        ):
            env.pop(k, None)
        if extra:
            env.update(extra)
        return env

    def test_compute_default_slots_profiles(self) -> None:
        gib = 1024 ** 3
        # Linux profiles
        self.assertEqual(heavy_slot.compute_default_slots(2, 4 * gib, system="Linux"), 1)
        self.assertEqual(heavy_slot.compute_default_slots(4, 8 * gib, system="Linux"), 1)
        self.assertEqual(heavy_slot.compute_default_slots(8, 16 * gib, system="Linux"), 2)
        self.assertEqual(heavy_slot.compute_default_slots(10, 16 * gib, system="Linux"), 2)
        # predator (8c-12c / 31 GiB)
        self.assertEqual(heavy_slot.compute_default_slots(8, 31 * gib, system="Linux"), 2)
        self.assertEqual(heavy_slot.compute_default_slots(12, 31 * gib, system="Linux"), 3)
        self.assertEqual(heavy_slot.compute_default_slots(14, 48 * gib, system="Linux"), 3)
        self.assertEqual(heavy_slot.compute_default_slots(16, 48 * gib, system="Linux"), 4)
        # Upper clamp on very large Linux hosts
        self.assertEqual(heavy_slot.compute_default_slots(64, 128 * gib, system="Linux"), 4)
        # Unknown RAM fallback uses CPU only
        self.assertEqual(heavy_slot.compute_default_slots(8, 0, system="Linux"), 2)
        # Linux /proc/meminfo parser (e.g. predator 31 GiB)
        linux_meminfo = "MemTotal:       32651264 kB\nMemFree:         1024000 kB\n"
        self.assertEqual(heavy_slot.parse_proc_meminfo_bytes(linux_meminfo), 32651264 * 1024)
        self.assertEqual(
            heavy_slot.compute_default_slots(12, heavy_slot.parse_proc_meminfo_bytes(linux_meminfo), system="Linux"),
            3,
        )

        # Darwin (macOS) profiles: <= 16 GiB capped at 1 slot; larger Macs capped at 2 slots.
        self.assertEqual(heavy_slot.compute_default_slots(4, 8 * gib, system="Darwin"), 1)
        self.assertEqual(heavy_slot.compute_default_slots(8, 16 * gib, system="Darwin"), 1)
        # Mac mini (10c / 16 GiB) -> 1 slot
        self.assertEqual(heavy_slot.compute_default_slots(10, 16 * gib, system="Darwin"), 1)
        # MacBook Pro (14c-18c / 48 GiB) -> 2 slots
        self.assertEqual(heavy_slot.compute_default_slots(14, 48 * gib, system="Darwin"), 2)
        self.assertEqual(heavy_slot.compute_default_slots(16, 48 * gib, system="Darwin"), 2)
        self.assertEqual(heavy_slot.compute_default_slots(18, 48 * gib, system="Darwin"), 2)
        # Upper clamp on very large macOS hosts
        self.assertEqual(heavy_slot.compute_default_slots(64, 128 * gib, system="Darwin"), 2)
        # Unknown RAM fallback uses CPU only, still capped at Darwin max
        self.assertEqual(heavy_slot.compute_default_slots(8, 0, system="Darwin"), 2)

    def test_concurrent_slot_limit_enforced_and_wait_logs(self) -> None:
        with tempfile.TemporaryDirectory(prefix="pebble-hslot-conc-") as td:
            slot_dir = Path(td) / "slots"
            state_file = Path(td) / "state.txt"
            state_lock = Path(td) / "state.lock"
            state_file.write_text("0 0\n", encoding="utf-8")

            worker_py = (
                "import fcntl, sys, time\n"
                "sf, sl = sys.argv[1], sys.argv[2]\n"
                "def update(delta):\n"
                "  with open(sl, 'a+') as lf:\n"
                "    fcntl.flock(lf.fileno(), fcntl.LOCK_EX)\n"
                "    with open(sf, 'r+') as f:\n"
                "      cur, peak = map(int, f.read().split())\n"
                "      cur += delta\n"
                "      peak = max(peak, cur)\n"
                "      f.seek(0); f.truncate(); f.write(f'{cur} {peak}\\n'); f.flush()\n"
                "update(1)\n"
                "time.sleep(0.28)\n"
                "update(-1)\n"
            )
            env = self._clean_env(
                {
                    "PEBBLE_HEAVY_SLOT_DIR": str(slot_dir),
                    "PEBBLE_HEAVY_SLOTS": "2",
                    "PEBBLE_HEAVY_SLOT_TIMEOUT": "15",
                }
            )
            procs = []
            for i in range(5):
                p = subprocess.Popen(
                    [
                        str(HEAVY_SLOT_SH),
                        "--label",
                        f"job-{i}",
                        "--",
                        sys.executable,
                        "-c",
                        worker_py,
                        str(state_file),
                        str(state_lock),
                    ],
                    env=env,
                    stdout=subprocess.PIPE,
                    stderr=subprocess.PIPE,
                    text=True,
                )
                procs.append(p)
                time.sleep(0.03)

            stderrs = []
            for p in procs:
                out, err = p.communicate(timeout=20)
                self.assertEqual(p.returncode, 0, msg=err)
                stderrs.append(err)

            cur, peak = map(int, state_file.read_text(encoding="utf-8").split())
            self.assertEqual(cur, 0)
            self.assertEqual(peak, 2, msg=f"expected peak concurrency 2, got {peak}")
            # At least one contended worker should emit waiting + acquired logs.
            combined_err = "\n".join(stderrs)
            self.assertIn("waiting for slot", combined_err)
            self.assertIn("acquired slot", combined_err)

    def test_sigkill_holder_and_waiter_auto_release_and_cleanup(self) -> None:
        with tempfile.TemporaryDirectory(prefix="pebble-hslot-kill-") as td:
            slot_dir = Path(td) / "slots"
            env = self._clean_env(
                {
                    "PEBBLE_HEAVY_SLOT_DIR": str(slot_dir),
                    "PEBBLE_HEAVY_SLOTS": "1",
                    "PEBBLE_HEAVY_SLOT_TIMEOUT": "10",
                }
            )
            # Launch holder that holds slot 1 with a short-lived child.
            holder = subprocess.Popen(
                [str(HEAVY_SLOT_SH), "--label", "doomed-holder", "--", sys.executable, "-c", "import time; time.sleep(4)"],
                env=env,
                stdout=subprocess.DEVNULL,
                stderr=subprocess.DEVNULL,
            )
            slot1 = slot_dir / "slot-1.lock"
            deadline = time.monotonic() + 5.0
            while time.monotonic() < deadline:
                if slot1.is_file() and "doomed-holder" in slot1.read_text(encoding="utf-8", errors="replace"):
                    break
                time.sleep(0.03)
            self.assertTrue(slot1.is_file(), "holder never acquired slot-1.lock")

            # Launch a waiter that will register a queue ticket, then SIGKILL it too.
            doomed_waiter = subprocess.Popen(
                [str(HEAVY_SLOT_SH), "--label", "doomed-waiter", "--priority", "high", "--", "echo", "never"],
                env=env,
                stdout=subprocess.DEVNULL,
                stderr=subprocess.DEVNULL,
            )
            qdir = slot_dir / "queue"
            deadline = time.monotonic() + 5.0
            while time.monotonic() < deadline:
                if qdir.is_dir() and any(p.name.endswith(".ticket") for p in qdir.iterdir()):
                    break
                time.sleep(0.03)
            self.assertTrue(any(p.name.endswith(".ticket") for p in qdir.iterdir()), "waiter ticket never appeared")

            # Hard-kill both waiter and holder (no trap/finally runs).
            doomed_waiter.kill()
            doomed_waiter.wait(timeout=5)
            holder.kill()
            holder.wait(timeout=5)

            # Next normal worker must immediately acquire slot 1 and reap the dead high-priority ticket.
            t0 = time.monotonic()
            res = subprocess.run(
                [str(HEAVY_SLOT_SH), "--label", "survivor", "--", "echo", "recovered-ok"],
                env=env,
                capture_output=True,
                text=True,
                timeout=10,
                check=True,
            )
            elapsed = time.monotonic() - t0
            self.assertEqual(res.stdout.strip(), "recovered-ok")
            self.assertLess(elapsed, 3.0, f"recovery took too long ({elapsed:.2f}s): {res.stderr}")
            remaining_tickets = [p for p in qdir.iterdir() if p.name.endswith(".ticket")] if qdir.is_dir() else []
            self.assertEqual(remaining_tickets, [], f"stale ticket was not reaped: {remaining_tickets}")

    def test_high_priority_waiter_beats_normal_waiter(self) -> None:
        with tempfile.TemporaryDirectory(prefix="pebble-hslot-prio-") as td:
            slot_dir = Path(td) / "slots"
            order_log = Path(td) / "order.log"
            env = self._clean_env(
                {
                    "PEBBLE_HEAVY_SLOT_DIR": str(slot_dir),
                    "PEBBLE_HEAVY_SLOTS": "1",
                    "PEBBLE_HEAVY_SLOT_TIMEOUT": "15",
                }
            )
            append_py = (
                "import sys, time\n"
                "with open(sys.argv[1], 'a') as f: f.write(sys.argv[2] + '\\n'); f.flush()\n"
                "time.sleep(float(sys.argv[3]))\n"
            )
            p_hold = subprocess.Popen(
                [str(HEAVY_SLOT_SH), "--label", "holder", "--", sys.executable, "-c", append_py, str(order_log), "H", "0.7"],
                env=env,
                stdout=subprocess.PIPE,
                stderr=subprocess.PIPE,
                text=True,
            )
            deadline = time.monotonic() + 5.0
            while time.monotonic() < deadline and not order_log.is_file():
                time.sleep(0.02)
            self.assertTrue(order_log.is_file())

            # Normal waiter enters first.
            p_norm = subprocess.Popen(
                [
                    str(HEAVY_SLOT_SH),
                    "--label",
                    "normal-waiter",
                    "--priority",
                    "normal",
                    "--",
                    sys.executable,
                    "-c",
                    append_py,
                    str(order_log),
                    "N",
                    "0.05",
                ],
                env=env,
                stdout=subprocess.PIPE,
                stderr=subprocess.PIPE,
                text=True,
            )
            time.sleep(0.15)
            # High-priority waiter enters second while H still holds the slot.
            p_high = subprocess.Popen(
                [
                    str(HEAVY_SLOT_SH),
                    "--label",
                    "high-waiter",
                    "--priority",
                    "high",
                    "--",
                    sys.executable,
                    "-c",
                    append_py,
                    str(order_log),
                    "P",
                    "0.05",
                ],
                env=env,
                stdout=subprocess.PIPE,
                stderr=subprocess.PIPE,
                text=True,
            )
            for p in (p_hold, p_norm, p_high):
                _out, err = p.communicate(timeout=15)
                self.assertEqual(p.returncode, 0, msg=err)

            order = order_log.read_text(encoding="utf-8").splitlines()
            self.assertEqual(order, ["H", "P", "N"], msg=f"high priority did not preempt normal waiter: {order}")

    def test_reentrancy_bypass_timeout_and_sigterm(self) -> None:
        with tempfile.TemporaryDirectory(prefix="pebble-hslot-edge-") as td:
            slot_dir = Path(td) / "slots"
            env = self._clean_env(
                {
                    "PEBBLE_HEAVY_SLOT_DIR": str(slot_dir),
                    "PEBBLE_HEAVY_SLOTS": "1",
                    "PEBBLE_HEAVY_SLOT_TIMEOUT": "5",
                }
            )
            # Re-entrant nested invocation on 1-slot pool must not deadlock.
            r_nest = subprocess.run(
                [str(HEAVY_SLOT_SH), "--label", "outer", "--", str(HEAVY_SLOT_SH), "--label", "inner", "--", "echo", "nested-ok"],
                env=env,
                capture_output=True,
                text=True,
                timeout=10,
                check=True,
            )
            self.assertEqual(r_nest.stdout.strip(), "nested-ok")

            # Hold slot 1 to test timeout + bypass + SIGTERM cleanup.
            holder = subprocess.Popen(
                [str(HEAVY_SLOT_SH), "--label", "long-holder", "--", sys.executable, "-c", "import time; time.sleep(30)"],
                env=env,
                stdout=subprocess.DEVNULL,
                stderr=subprocess.DEVNULL,
            )
            slot1 = slot_dir / "slot-1.lock"
            deadline = time.monotonic() + 5.0
            while time.monotonic() < deadline:
                if slot1.is_file() and "long-holder" in slot1.read_text(encoding="utf-8", errors="replace"):
                    break
                time.sleep(0.02)

            # PEBBLE_NO_HEAVY_SLOT=1 bypasses immediately.
            r_bypass = subprocess.run(
                [str(HEAVY_SLOT_SH), "--label", "bypass", "--", "echo", "bypassed"],
                env={**env, "PEBBLE_NO_HEAVY_SLOT": "1"},
                capture_output=True,
                text=True,
                timeout=5,
                check=True,
            )
            self.assertEqual(r_bypass.stdout.strip(), "bypassed")

            # Timeout returns 124 with active holder info.
            r_to = subprocess.run(
                [str(HEAVY_SLOT_SH), "--label", "will-timeout", "--timeout", "1", "--", "echo", "nope"],
                env=env,
                capture_output=True,
                text=True,
                timeout=10,
            )
            self.assertEqual(r_to.returncode, 124)
            self.assertIn("timed out", r_to.stderr)
            self.assertIn("long-holder", r_to.stderr)

            # SIGTERM forwards to child and releases slot cleanly.
            holder.send_signal(signal.SIGTERM)
            holder.wait(timeout=5)
            r_after = subprocess.run(
                [str(HEAVY_SLOT_SH), "--label", "after-term", "--", "echo", "free-again"],
                env=env,
                capture_output=True,
                text=True,
                timeout=5,
                check=True,
            )
            self.assertEqual(r_after.stdout.strip(), "free-again")

    def test_android_gradle_coordination_priority_no_fd_leak_and_no_flock_bin(self) -> None:
        with tempfile.TemporaryDirectory(prefix="pebble-android-coord-") as td:
            fake_root = Path(td) / "repo"
            (fake_root / "scripts").mkdir(parents=True)
            (fake_root / "apps" / "android").mkdir(parents=True)
            for name in ("android-gradle.sh", "heavy-slot.sh", "heavy_slot.py"):
                dst = fake_root / "scripts" / name
                shutil.copy2(SCRIPTS_DIR / name, dst)
                os.chmod(dst, 0o755)

            wrapper = fake_root / "scripts" / "android-gradle.sh"
            heavy_sh = fake_root / "scripts" / "heavy-slot.sh"
            fake_gradlew = fake_root / "apps" / "android" / "gradlew"
            # Fake gradlew records events and optionally spawns a detached background daemon
            # (to prove close_fds=True prevents lock FD leaks).
            fake_gradlew.write_text(
                "#!/usr/bin/env bash\n"
                "set -euo pipefail\n"
                "if [ -n \"${TEST_EVENT_LOG:-}\" ]; then\n"
                "  printf '%s:start\\n' \"${TEST_TAG:-A}\" >> \"$TEST_EVENT_LOG\"\n"
                "fi\n"
                "if [ \"${TEST_SPAWN_DAEMON:-0}\" = \"1\" ]; then\n"
                "  (sleep 4 >/dev/null 2>&1 </dev/null &)\n"
                "fi\n"
                "if [ -n \"${TEST_SLEEP:-}\" ]; then\n"
                "  sleep \"$TEST_SLEEP\"\n"
                "fi\n"
                "if [ -n \"${TEST_EVENT_LOG:-}\" ]; then\n"
                "  printf '%s:end\\n' \"${TEST_TAG:-A}\" >> \"$TEST_EVENT_LOG\"\n"
                "fi\n"
                "printf 'gradle-ok %s\\n' \"$*\"\n",
                encoding="utf-8",
            )
            os.chmod(fake_gradlew, 0o755)

            slot_dir = Path(td) / "heavy-slots"
            android_lock = Path(td) / "android.lock"
            # Build a minimal PATH WITHOUT Homebrew flock to simulate default macOS without util-linux.
            py_dir = str(Path(sys.executable).resolve().parent)
            minimal_path = f"{py_dir}:/usr/bin:/bin"
            base_env = self._clean_env(
                {
                    "PATH": minimal_path,
                    "PEBBLE_HEAVY_SLOT_DIR": str(slot_dir),
                    "PEBBLE_HEAVY_SLOTS": "2",
                    "PEBBLE_HEAVY_SLOT_TIMEOUT": "15",
                    "PEBBLE_ANDROID_LOCK_FILE": str(android_lock),
                    "PEBBLE_ANDROID_LOCK_TIMEOUT": "15",
                    "PEBBLE_GRADLE_NICE": "0",
                }
            )

            # 1) Waiting Android build must NOT hold a heavy slot while queued on android-gradle.lock.
            ev_log = Path(td) / "coord.log"
            pa = subprocess.Popen(
                [str(wrapper), ":app:testA"],
                env={**base_env, "TEST_EVENT_LOG": str(ev_log), "TEST_TAG": "AND_A", "TEST_SLEEP": "0.6"},
                stdout=subprocess.PIPE,
                stderr=subprocess.PIPE,
                text=True,
            )
            deadline = time.monotonic() + 5.0
            while time.monotonic() < deadline and not ev_log.is_file():
                time.sleep(0.02)
            self.assertTrue(ev_log.is_file())

            pb = subprocess.Popen(
                [str(wrapper), ":app:testB"],
                env={**base_env, "TEST_EVENT_LOG": str(ev_log), "TEST_TAG": "AND_B", "TEST_SLEEP": "0.1"},
                stdout=subprocess.PIPE,
                stderr=subprocess.PIPE,
                text=True,
            )
            time.sleep(0.15)
            # Go job C should immediately take heavy slot #2 even while AND_A runs and AND_B waits.
            t0 = time.monotonic()
            rc = subprocess.run(
                [str(heavy_sh), "--label", "go-test", "--", "echo", "go-ran-immediately"],
                env=base_env,
                capture_output=True,
                text=True,
                timeout=10,
                check=True,
            )
            go_elapsed = time.monotonic() - t0
            self.assertEqual(rc.stdout.strip(), "go-ran-immediately")
            self.assertLess(go_elapsed, 0.35, f"waiting Android build starved Go job ({go_elapsed:.2f}s)")

            for p in (pa, pb):
                _o, e = p.communicate(timeout=15)
                self.assertEqual(p.returncode, 0, msg=e)

            events = ev_log.read_text(encoding="utf-8").splitlines()
            self.assertEqual(events, ["AND_A:start", "AND_A:end", "AND_B:start", "AND_B:end"])

            # 2) Android lock holder gets HIGH priority on heavy-slot over normal waiters.
            prio_log = Path(td) / "android-prio.log"
            env_1slot = {**base_env, "PEBBLE_HEAVY_SLOTS": "1"}
            append_py = (
                "import sys, time\n"
                "with open(sys.argv[1], 'a') as f: f.write(sys.argv[2] + '\\n'); f.flush()\n"
                "time.sleep(float(sys.argv[3]))\n"
            )
            ph = subprocess.Popen(
                [str(heavy_sh), "--label", "go-hold", "--", sys.executable, "-c", append_py, str(prio_log), "H", "0.7"],
                env=env_1slot,
                stdout=subprocess.PIPE,
                stderr=subprocess.PIPE,
                text=True,
            )
            deadline = time.monotonic() + 5.0
            while time.monotonic() < deadline and not prio_log.is_file():
                time.sleep(0.02)
            pn = subprocess.Popen(
                [str(heavy_sh), "--label", "go-wait", "--", sys.executable, "-c", append_py, str(prio_log), "GO_N", "0.05"],
                env=env_1slot,
                stdout=subprocess.PIPE,
                stderr=subprocess.PIPE,
                text=True,
            )
            time.sleep(0.15)
            p_and = subprocess.Popen(
                [str(wrapper), ":app:prioTest"],
                env={**env_1slot, "TEST_EVENT_LOG": str(prio_log), "TEST_TAG": "AND", "TEST_SLEEP": "0.05"},
                stdout=subprocess.PIPE,
                stderr=subprocess.PIPE,
                text=True,
            )
            for p in (ph, pn, p_and):
                _o, e = p.communicate(timeout=15)
                self.assertEqual(p.returncode, 0, msg=e)
            prio_events = prio_log.read_text(encoding="utf-8").splitlines()
            self.assertEqual(prio_events, ["H", "AND:start", "AND:end", "GO_N"], msg=f"unexpected order: {prio_events}")

            # 3) External wrap heavy-slot.sh -- android-gradle.sh must not AB-BA deadlock on 1-slot pool.
            r_guard = subprocess.run(
                [str(heavy_sh), "--label", "external", "--", str(wrapper), ":app:guardTest"],
                env=env_1slot,
                capture_output=True,
                text=True,
                timeout=10,
                check=True,
            )
            self.assertIn("gradle-ok :app:guardTest", r_guard.stdout)

            # 4) Detached daemon spawned by gradlew must NOT inherit and pin the lock FD.
            t0 = time.monotonic()
            r_d1 = subprocess.run(
                [str(wrapper), ":app:daemonTest"],
                env={**env_1slot, "TEST_SPAWN_DAEMON": "1"},
                capture_output=True,
                text=True,
                timeout=10,
                check=True,
            )
            self.assertIn("gradle-ok :app:daemonTest", r_d1.stdout)
            r_d2 = subprocess.run(
                [str(wrapper), ":app:afterDaemon"],
                env=env_1slot,
                capture_output=True,
                text=True,
                timeout=10,
                check=True,
            )
            self.assertIn("gradle-ok :app:afterDaemon", r_d2.stdout)
            self.assertLess(time.monotonic() - t0, 2.5, "background daemon leaked lock FD!")

            # 5) pyflock <-> flock(1) interoperability on the exact same lock file (if flock binary installed).
            flock_bin = shutil.which("flock") or (
                "/opt/homebrew/opt/util-linux/bin/flock"
                if Path("/opt/homebrew/opt/util-linux/bin/flock").is_file()
                else None
            )
            if flock_bin:
                interop_log = Path(td) / "interop.log"
                interop_lock = Path(td) / "interop.lock"
                full_env = self._clean_env(
                    {
                        "PEBBLE_HEAVY_SLOT_DIR": str(slot_dir),
                        "PEBBLE_HEAVY_SLOTS": "2",
                        "PEBBLE_ANDROID_LOCK_FILE": str(interop_lock),
                        "PEBBLE_ANDROID_LOCK_TIMEOUT": "15",
                        "PEBBLE_GRADLE_NICE": "0",
                    }
                )
                cmd_tpl = 'printf "%s:start\\n" "$1" >> "$2"; sleep 0.25; printf "%s:end\\n" "$1" >> "$2"'
                p1 = subprocess.Popen(
                    [str(wrapper), "--run-locked", "--", "bash", "-c", cmd_tpl, "_", "PY", str(interop_log)],
                    env={**full_env, "PEBBLE_ANDROID_LOCK_BACKEND": "pyflock"},
                    stdout=subprocess.PIPE,
                    stderr=subprocess.PIPE,
                    text=True,
                )
                time.sleep(0.05)
                p2 = subprocess.Popen(
                    [str(wrapper), "--run-locked", "--", "bash", "-c", cmd_tpl, "_", "FL", str(interop_log)],
                    env={**full_env, "PEBBLE_ANDROID_LOCK_BACKEND": "flock"},
                    stdout=subprocess.PIPE,
                    stderr=subprocess.PIPE,
                    text=True,
                )
                for p in (p1, p2):
                    _o, e = p.communicate(timeout=15)
                    self.assertEqual(p.returncode, 0, msg=e)
                ie = interop_log.read_text(encoding="utf-8").splitlines()
                self.assertEqual(len(ie), 4, msg=f"unexpected interop events: {ie}")
                self.assertEqual(ie[0].split(":")[0], ie[1].split(":")[0], msg=f"pyflock/flock overlap: {ie}")
                self.assertEqual(ie[2].split(":")[0], ie[3].split(":")[0], msg=f"pyflock/flock overlap: {ie}")

    def test_repo_heavy_slot_wiring_invariants(self) -> None:
        self.assertTrue(HEAVY_SLOT_SH.is_file() and os.access(HEAVY_SLOT_SH, os.X_OK))
        self.assertTrue(HEAVY_SLOT_PY.is_file() and os.access(HEAVY_SLOT_PY, os.X_OK))

        makefile = (REPO_ROOT / "Makefile").read_text(encoding="utf-8")
        self.assertIn("HEAVY_SLOT ?= ./scripts/heavy-slot.sh", makefile)
        for label in ("web-build", "go-build", "go-test", "go-test-fast", "web-test", "go-vet"):
            self.assertIn(f"--label {label}", makefile, f"Makefile missing heavy-slot label {label}")

        pre_push = (REPO_ROOT / "scripts/pre-push-check.sh").read_text(encoding="utf-8")
        self.assertIn('HEAVY_SLOT="$ROOT/scripts/heavy-slot.sh"', pre_push)
        self.assertIn("run_heavy", pre_push)
        # android-gradle.sh must NOT be wrapped externally in run_heavy (strict Level 1 -> Level 2 order).
        self.assertNotIn("run_heavy \"pre-push-android\" ./scripts/android-gradle.sh", pre_push)
        self.assertIn('start_job "android-unit-tests" ./scripts/android-gradle.sh', pre_push)

        for rel in (
            "scripts/build-macos-app.sh",
            "scripts/build-ios-sim.sh",
            "scripts/build-tunnel-ios.sh",
            "scripts/build-tunnel-android.sh",
            "scripts/run-ios-ui-tests.sh",
            "scripts/android-gradle.sh",
        ):
            text = (REPO_ROOT / rel).read_text(encoding="utf-8")
            self.assertIn("heavy-slot.sh", text, f"{rel} missing heavy-slot.sh integration")

    def test_xcode_build_scripts_syntax_and_default_jobs_bounds(self) -> None:
        build_macos = REPO_ROOT / "scripts/build-macos-app.sh"
        run_ios_ui = REPO_ROOT / "scripts/run-ios-ui-tests.sh"

        for script in (HEAVY_SLOT_SH, build_macos, run_ios_ui):
            res = subprocess.run(["bash", "-n", str(script)], capture_output=True, text=True)
            self.assertEqual(res.returncode, 0, msg=f"bash -n failed for {script}: {res.stderr}")

        build_macos_text = build_macos.read_text(encoding="utf-8")
        run_ios_ui_text = run_ios_ui.read_text(encoding="utf-8")
        self.assertIn('local -a xcode_jobs_args=(-jobs "$xcode_jobs")', build_macos_text)
        self.assertIn('MEM_BYTES="$(sysctl -n hw.memsize 2>/dev/null || echo 0)"', build_macos_text)
        self.assertIn('-jobs "$XCODE_JOBS"', run_ios_ui_text)
        self.assertIn('xcode_args+=(-parallel-testing-enabled NO)', run_ios_ui_text)

        # Exercise the exact bash block for default -jobs calculation and parallel testing flag.
        gib = 1024 ** 3
        cases = [
            # (ncpu, mem_bytes, env_jobs, expected_jobs, expected_no_parallel)
            (1, 8 * gib, "", 1, True),
            (4, 8 * gib, "", 2, True),
            (10, 16 * gib, "", 4, True),
            (14, 48 * gib, "", 6, False),
            (18, 48 * gib, "", 6, False),
            (10, 16 * gib, "3", 3, True),
            (18, 48 * gib, "8", 8, False),
        ]
        probe_sh = (
            'set -euo pipefail\n'
            'NCPU="$1"\n'
            'MEM_BYTES="$2"\n'
            'MEM_GIB="$(( MEM_BYTES / 1073741824 ))"\n'
            'XCODE_JOBS="${PEBBLE_XCODE_JOBS:-}"\n'
            'if [ -z "$XCODE_JOBS" ]; then\n'
            '  XCODE_JOBS=$(( NCPU / 2 ))\n'
            '  if [ "$XCODE_JOBS" -lt 1 ]; then XCODE_JOBS=1; fi\n'
            '  if [ "$MEM_GIB" -gt 0 ] && [ "$MEM_GIB" -le 16 ]; then\n'
            '    if [ "$XCODE_JOBS" -gt 4 ]; then XCODE_JOBS=4; fi\n'
            '  elif [ "$XCODE_JOBS" -gt 6 ]; then\n'
            '    XCODE_JOBS=6\n'
            '  fi\n'
            'fi\n'
            'NO_PAR=0\n'
            'if [ "$MEM_GIB" -gt 0 ] && [ "$MEM_GIB" -le 16 ]; then\n'
            '  NO_PAR=1\n'
            'fi\n'
            'printf "%s %s\\n" "$XCODE_JOBS" "$NO_PAR"\n'
        )
        for ncpu, mem_bytes, env_jobs, want_jobs, want_no_par in cases:
            env = self._clean_env({"PEBBLE_XCODE_JOBS": env_jobs} if env_jobs else None)
            if not env_jobs:
                env.pop("PEBBLE_XCODE_JOBS", None)
            res = subprocess.run(
                ["bash", "-c", probe_sh, "_", str(ncpu), str(mem_bytes)],
                env=env,
                capture_output=True,
                text=True,
                check=True,
            )
            got_jobs, got_no_par = map(int, res.stdout.strip().split())
            self.assertEqual(got_jobs, want_jobs, msg=f"ncpu={ncpu} mem={mem_bytes} env={env_jobs!r}")
            self.assertEqual(bool(got_no_par), want_no_par, msg=f"ncpu={ncpu} mem={mem_bytes} env={env_jobs!r}")

    def test_apply_go_cpu_budget_splits_cpus_and_respects_overrides(self) -> None:
        self.assertEqual(heavy_slot.compute_slot_cpu_budget(slots=2, cpus=8), 4)
        self.assertEqual(heavy_slot.compute_slot_cpu_budget(slots=2, cpus=18), 9)
        self.assertEqual(heavy_slot.compute_slot_cpu_budget(slots=1, cpus=10), 10)
        self.assertEqual(heavy_slot.compute_slot_cpu_budget(slots=2, cpus=1), 1)

        env: dict[str, str] = {}
        heavy_slot.apply_go_cpu_budget(env, slots=2, cpus=8)
        self.assertEqual(env["PEBBLE_HEAVY_SLOT_CPUS"], "4")
        self.assertEqual(env["GOMAXPROCS"], "4")
        self.assertEqual(env["GOFLAGS"], "-p=4")

        # Existing explicit GOMAXPROCS and GOFLAGS -p must be preserved.
        preset = {"GOMAXPROCS": "6", "GOFLAGS": "-mod=readonly -p=3"}
        heavy_slot.apply_go_cpu_budget(preset, slots=2, cpus=8)
        self.assertEqual(preset["GOMAXPROCS"], "6")
        self.assertEqual(preset["GOFLAGS"], "-mod=readonly -p=3")

        # Opt-out flag skips Go env injection while still exposing PEBBLE_HEAVY_SLOT_CPUS.
        optout = {"PEBBLE_HEAVY_SLOT_NO_GO_BUDGET": "1"}
        heavy_slot.apply_go_cpu_budget(optout, slots=2, cpus=8)
        self.assertEqual(optout["PEBBLE_HEAVY_SLOT_CPUS"], "4")
        self.assertNotIn("GOMAXPROCS", optout)
        self.assertNotIn("GOFLAGS", optout)


if __name__ == "__main__":
    unittest.main()
