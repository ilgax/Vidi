#!/usr/bin/env python3
"""Execute the real watchdog with disposable command doubles; never touch Docker."""

import importlib.util
import json
import os
import shutil
import subprocess
import tempfile
import time
import unittest
from pathlib import Path
from unittest.mock import patch

ROOT = Path(__file__).resolve().parents[2]
SPEC = importlib.util.spec_from_file_location(
    "runner_guard", ROOT / "deploy/runner-job-guard.py"
)
GUARD = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(GUARD)

FAKE_COMMAND = r"""#!/usr/bin/env python3
import json, os, pathlib, sys, time
root = pathlib.Path(os.environ['TEST_ROOT'])
name = pathlib.Path(sys.argv[0]).name
with (root / 'calls').open('a') as out:
    out.write(json.dumps([name, *sys.argv[1:]]) + '\n')
if name == 'df':
    samples = json.loads((root / 'samples').read_text())
    percent = samples[0]
    (root / 'samples').write_text(json.dumps(samples[1:] or samples))
    print('Size Used Avail Use%')
    print(100000, min(percent, 100) * 1000, (100 - percent) * 1000, str(percent) + '%')
elif name == 'du':
    print('123456\t' + sys.argv[-1])
elif name == 'docker':
    if os.environ.get('TEST_BLOCK_DOCKER') == '1':
        (root / 'docker_started').touch()
        while not (root / 'docker_continue').exists(): time.sleep(.02)
    sys.exit(int(os.environ.get('TEST_DOCKER_FAIL', '0')))
else:
    raise SystemExit('Forbidden command: ' + name)
"""

REPORT_STUB = r"""
import json, os, pathlib, urllib.request
class Response:
    status = 200
    def __enter__(self): return self
    def __exit__(self, *args): pass
class Opener:
    def open(self, request, timeout):
        pathlib.Path(os.environ['TEST_ROOT'], 'report').write_bytes(request.data)
        if os.environ.get('TEST_REPORT_FAIL') == '1': raise OSError('DO-NOT-LOG-SECRET')
        return Response()
urllib.request.build_opener = lambda *args: Opener()
"""


class MaintenanceTests(unittest.TestCase):
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory()
        self.addCleanup(self.temp.cleanup)
        self.root = Path(self.temp.name)
        self.bin = self.root / "bin"
        self.bin.mkdir()
        self.work = self.root / "_work"
        self.work.mkdir()
        (self.work / "keep").write_text("active-job-output")
        self.lock = self.root / "host.lock"
        self.lock.touch()
        self.script = self.root / "runner-maintenance.sh"
        self.script.write_text(
            (ROOT / "deploy/runner-maintenance.sh")
            .read_text()
            .replace("/var/lib/vidi-runner-maintenance/host.lock", str(self.lock))
        )
        (self.root / "runner-job-guard.py").write_text(
            "import os, sys; sys.exit(int(os.environ.get('TEST_GUARD', '0')))\n"
        )
        (self.root / "sitecustomize.py").write_text(REPORT_STUB)
        for name in ("df", "du", "docker", "rm"):
            command = self.bin / name
            command.write_text(FAKE_COMMAND)
            command.chmod(0o755)
        self.env = {
            **os.environ,
            "PATH": str(self.bin) + ":" + os.environ["PATH"],
            "PYTHONPATH": str(self.root),
            "TEST_ROOT": str(self.root),
            "VIDI_RUNNER_NAME": "Another Runner",
            "VIDI_RUNNER_WORK_DIR": str(self.work),
            "VIDI_RUNNER_HEALTH_URL": "https://core.example/api/internal/runner-health",
            "VIDI_RUNNER_HEALTH_KEY": "test-runner-key-0123456789abcdefghijk",
        }

    def run_check(self, samples, **env):
        (self.root / "samples").write_text(json.dumps(samples))
        result = subprocess.run(
            ["bash", str(self.script)],
            check=False,
            env={**self.env, **env},
            capture_output=True,
            text=True,
            timeout=15,
        )
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual((self.work / "keep").read_text(), "active-job-output")
        calls = [
            json.loads(line) for line in (self.root / "calls").read_text().splitlines()
        ]
        docker = [call[1:] for call in calls if call[0] == "docker"]
        for call in docker:
            self.assertIn(
                call[:3],
                [
                    ["builder", "prune", "-af"],
                    ["image", "prune", "-af"],
                    ["container", "prune", "-f"],
                ],
            )
            self.assertIn(call[3:], [[], ["--filter", "until=168h"]])
        self.assertFalse(any(call[0] == "rm" for call in calls))
        self.assertNotIn(
            self.env["VIDI_RUNNER_HEALTH_KEY"], result.stdout + result.stderr
        )
        report_path = self.root / "report"
        report = json.loads(report_path.read_text()) if report_path.exists() else None
        return result, docker, report

    def test_thresholds(self):
        cases = [
            ([74], 0, "none", 74),
            ([75, 74], 3, "aged", 74),
            ([80, 79], 3, "aged", 79),
            ([80, 80], 3, "aged", 80),
            ([89, 89], 3, "aged", 89),
            ([90, 90, 90], 6, "aggressive", 90),
            ([92, 92, 70], 6, "aggressive", 70),
            ([92, 70], 3, "aged", 70),
        ]
        for samples, count, level, percent in cases:
            with self.subTest(samples=samples):
                (self.root / "calls").write_text("")
                result, calls, report = self.run_check(samples)
                self.assertEqual(len(calls), count)
                self.assertEqual(report["cleanup_level"], level)
                self.assertEqual(report["used_percent"], percent)
                self.assertEqual(report["runner_work_bytes"], 123456)
                self.assertNotIn(str(self.work), json.dumps(report))
                self.assertEqual(report["cleanup_attempted"], count > 0)
                self.assertEqual(report["cleanup_succeeded"], count > 0)
                if percent < 75:
                    self.assertIn("state=healthy", result.stdout)
                elif percent < 80:
                    self.assertIn("state=watch", result.stdout)
                elif percent < 90:
                    self.assertIn("state=warning", result.stdout)
                else:
                    self.assertIn("state=critical", result.stdout)

    def test_docker_failure_is_bounded_evidence(self):
        _, calls, report = self.run_check([92, 92, 92], TEST_DOCKER_FAIL="1")
        self.assertEqual(len(calls), 6)
        self.assertFalse(report["cleanup_succeeded"])
        self.assertEqual(report["cleanup_status"], "failed")

    def test_reserved_blocks_exhausted_still_reclaims(self):
        _, calls, report = self.run_check([105, 105, 105])
        self.assertEqual(len(calls), 6)
        self.assertEqual(report["used_percent"], 100)
        self.assertEqual(report["free_bytes"], 0)

    def test_reporting_failure_keeps_local_cleanup(self):
        result, calls, report = self.run_check([92, 92, 70], TEST_REPORT_FAIL="1")
        self.assertEqual(len(calls), 6)
        self.assertEqual(report["used_percent"], 70)
        self.assertIn("reporting failed", result.stdout)
        self.assertNotIn("DO-NOT-LOG-SECRET", result.stdout + result.stderr)

    def test_missing_health_config_keeps_local_cleanup(self):
        _, calls, report = self.run_check(
            [80, 70], VIDI_RUNNER_HEALTH_KEY="", VIDI_RUNNER_HEALTH_URL=""
        )
        self.assertEqual(len(calls), 3)
        self.assertIsNone(report)

    def test_non_https_and_credential_urls_never_report(self):
        for url in (
            "http://core.example/health",
            "https://user:secret@core.example/health",
            "https://core.example/health?key=secret",
        ):
            with self.subTest(url=url):
                _, _, report = self.run_check([74], VIDI_RUNNER_HEALTH_URL=url)
                self.assertIsNone(report)

    def test_active_job_and_broken_guard_skip_all_cleanup(self):
        for code, status in (("1", "job_active"), ("2", "guard_unavailable")):
            with self.subTest(code=code):
                _, calls, report = self.run_check([95], TEST_GUARD=code)
                self.assertEqual(calls, [])
                self.assertEqual(report["cleanup_status"], status)
                self.assertEqual(report["used_percent"], 95)

    def test_workspace_unavailable_is_not_zero(self):
        _, _, report = self.run_check(
            [74], VIDI_RUNNER_WORK_DIR=str(self.root / "missing")
        )
        self.assertIsNone(report["runner_work_bytes"])
        self.assertEqual(report["runner_work_status"], "unavailable")

    def test_concurrent_maintenance_and_job_start_are_locked(self):
        (self.root / "samples").write_text("[80,70]")
        first = subprocess.Popen(
            ["bash", str(self.script)],
            env={**self.env, "TEST_BLOCK_DOCKER": "1"},
            stdout=subprocess.PIPE,
            stderr=subprocess.PIPE,
            text=True,
        )
        self.addCleanup(lambda: first.poll() is None and first.kill())
        deadline = time.monotonic() + 10
        while not (self.root / "docker_started").exists():
            self.assertLess(time.monotonic(), deadline)
            time.sleep(0.02)
        second = subprocess.run(
            ["bash", str(self.script)],
            check=False,
            env=self.env,
            capture_output=True,
            text=True,
            timeout=2,
        )
        self.assertEqual(second.returncode, 0)
        self.assertIn("already running", second.stdout)
        hook = self.root / "hook.sh"
        hook.write_text(
            (ROOT / "deploy/runner-job-start.sh")
            .read_text()
            .replace("/var/lib/vidi-runner-maintenance/host.lock", str(self.lock))
        )
        job = subprocess.Popen(
            ["bash", str(hook)], stdout=subprocess.PIPE, stderr=subprocess.PIPE
        )
        self.addCleanup(lambda: job.poll() is None and job.kill())
        time.sleep(0.15)
        self.assertIsNone(job.poll(), "Job passed hook during cleanup")
        (self.root / "docker_continue").touch()
        first.communicate(timeout=10)
        job.communicate(timeout=5)
        self.assertEqual(first.returncode, 0)
        self.assertEqual(job.returncode, 0)

    def test_cleanup_has_no_destructive_fallback(self):
        source = (ROOT / "deploy/runner-maintenance.sh").read_text()
        for forbidden in (
            "volume prune",
            "--volumes",
            "/var/lib/docker",
            "/var/lib/containerd",
            "rm -",
            "find ",
        ):
            self.assertNotIn(forbidden, source)


class GuardTests(unittest.TestCase):
    def test_guard_checks_workers_registration_and_hook(self):
        with tempfile.TemporaryDirectory() as temp:
            base = Path(temp)
            root = base / "runner"
            (root / "bin").mkdir(parents=True)
            (root / "bin/Runner.Listener").touch()
            (root / ".env").write_text(f"{GUARD.HOOK_KEY}={GUARD.HOOK}\n")
            registry = base / "registry"
            registry.write_text(str(root) + "\n")
            proc = base / "proc"
            entry = proc / "42"
            entry.mkdir(parents=True)
            (entry / "comm").write_text("Runner.Listener\n")
            (entry / "environ").write_bytes(b"SAFE=value\0")
            (entry / "exe").symlink_to(root / "bin/Runner.Listener")
            self.assertEqual(GUARD.check_idle(registry, proc), 0)
            (entry / "comm").write_text("Runner.Worker\n")
            self.assertEqual(GUARD.check_idle(registry, proc), 1)
            (entry / "comm").write_text("Runner.Listener\n")
            (entry / "environ").write_bytes(
                (GUARD.HOOK_KEY + "=/other/hook\0").encode()
            )
            self.assertEqual(GUARD.check_idle(registry, proc), 2)
            (root / ".env").write_text("SECRET=preserved\n")
            self.assertEqual(GUARD.check_idle(registry, proc), 2)

    def test_installer_preserves_config_and_rejects_existing_hooks(self):
        with (
            tempfile.TemporaryDirectory() as temp,
            patch.object(GUARD, "runner_processes", return_value=iter([])),
        ):
            base = Path(temp)
            root = base / "runner"
            (root / "bin").mkdir(parents=True)
            (root / "bin/Runner.Listener").touch()
            (root / ".runner").touch()
            env = root / ".env"
            env.write_text("SECRET=preserved\n")
            registry = base / "registry"
            GUARD.install_hooks([str(root)], registry)
            first = env.read_bytes()
            GUARD.install_hooks([str(root)], registry)
            self.assertEqual(first, env.read_bytes())
            self.assertIn(b"SECRET=preserved", first)
            env.write_text(f"{GUARD.HOOK_KEY}=/existing-hook\n")
            with self.assertRaisesRegex(ValueError, "Existing pre-job hook"):
                GUARD.install_hooks([str(root)], registry)
            self.assertEqual(env.read_text(), f"{GUARD.HOOK_KEY}=/existing-hook\n")

    def test_installer_never_stops_an_active_runner(self):
        with (
            patch.object(
                GUARD,
                "runner_processes",
                return_value=iter([("Runner.Worker", Path("/proc/42"))]),
            ),
            self.assertRaisesRegex(ValueError, "Stop all runner services"),
        ):
            GUARD.install_hooks([])


class InstallerTests(unittest.TestCase):
    def test_staged_install_is_idempotent_and_preserves_secret_and_lock(self):
        with tempfile.TemporaryDirectory() as temp:
            base = Path(temp)
            runner = base / "actions-runner"
            # Exercise the full installer in an isolated process namespace double.
            # CI itself runs under Runner.Worker; it must never be stopped or hidden
            # from the production guard, only from this staged test copy.
            source = base / "deploy"
            shutil.copytree(ROOT / "deploy", source)
            proc = base / "proc"
            proc.mkdir()
            guard = source / "runner-job-guard.py"
            guard.write_text(
                guard.read_text().replace('proc=Path("/proc")', f'proc=Path("{proc}")')
            )
            (runner / "bin").mkdir(parents=True)
            (runner / "bin/Runner.Listener").touch()
            (runner / ".runner").touch()
            (runner / ".env").write_text("EXISTING=keep\n")
            fakebin = base / "bin"
            fakebin.mkdir()
            for name in ("docker", "systemctl"):
                stub = fakebin / name
                stub.write_text("#!/bin/sh\nexit 99\n")
                stub.chmod(0o755)
            dest = base / "stage"
            env = {
                **os.environ,
                "DESTDIR": str(dest),
                "PATH": str(fakebin) + ":" + os.environ["PATH"],
            }
            command = [
                "bash",
                str(source / "install-runner-maintenance.sh"),
                str(runner),
            ]
            first = subprocess.run(
                command,
                env=env,
                capture_output=True,
                text=True,
                timeout=10,
                check=False,
            )
            self.assertEqual(first.returncode, 0, first.stderr)
            config = dest / "etc/vidi/runner-maintenance.env"
            config.write_text("VIDI_RUNNER_HEALTH_KEY=preserve-this-secret\n")
            lock = dest / "var/lib/vidi-runner-maintenance/host.lock"
            inode = lock.stat().st_ino
            runner_env = (runner / ".env").read_bytes()
            second = subprocess.run(
                command,
                env=env,
                capture_output=True,
                text=True,
                timeout=10,
                check=False,
            )
            self.assertEqual(second.returncode, 0, second.stderr)
            self.assertEqual(
                config.read_text(), "VIDI_RUNNER_HEALTH_KEY=preserve-this-secret\n"
            )
            self.assertEqual(config.stat().st_mode & 0o777, 0o600)
            self.assertEqual(lock.stat().st_ino, inode)
            self.assertEqual((runner / ".env").read_bytes(), runner_env)
            self.assertEqual(
                (dest / "usr/local/lib/vidi/runner-maintenance.sh").stat().st_mode
                & 0o777,
                0o755,
            )
            self.assertTrue(
                (dest / "etc/systemd/system/vidi-runner-maintenance.timer").is_file()
            )


if __name__ == "__main__":
    unittest.main()
