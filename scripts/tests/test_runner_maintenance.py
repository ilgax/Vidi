#!/usr/bin/env python3
"""Execute the real watchdog with disposable command doubles; never touch Docker."""

import importlib.util
import contextlib
import io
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
    if os.environ.get('TEST_BLOCK_DF') == '1' and not (root / 'df_started').exists():
        (root / 'df_started').touch()
        while not (root / 'df_continue').exists(): time.sleep(.02)
    print('Size Used Avail Use%')
    print(100000, min(percent, 100) * 1000, (100 - percent) * 1000, str(percent) + '%')
elif name == 'du':
    if os.environ.get('TEST_BLOCK_DU') == '1':
        (root / 'du_started').touch()
        while not (root / 'du_continue').exists(): time.sleep(.02)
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
import json, os, pathlib, time, urllib.request
class Response:
    status = 200
    def __enter__(self): return self
    def __exit__(self, *args): pass
class Opener:
    def open(self, request, timeout):
        pathlib.Path(os.environ['TEST_ROOT'], 'report').write_bytes(request.data)
        if os.environ.get('TEST_BLOCK_REPORT') == '1':
            root = pathlib.Path(os.environ['TEST_ROOT'])
            (root / 'report_started').touch()
            while not (root / 'report_continue').exists(): time.sleep(.02)
        if os.environ.get('TEST_REPORT_FAIL') == '1': raise OSError('DO-NOT-LOG-SECRET')
        return Response()
urllib.request.build_opener = lambda *args: Opener()
"""


class MaintenanceTests(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        import sys
        import types
        if os.name == "nt":
            sys.modules["fcntl"] = types.ModuleType("fcntl")
        spec = importlib.util.spec_from_file_location("runner_v2", ROOT / "deploy/runner-maintenance-v2.py")
        cls.v2 = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(cls.v2)

    def setUp(self):
        self.temp = tempfile.TemporaryDirectory()
        self.addCleanup(self.temp.cleanup)
        self.base = Path(self.temp.name)
        self.bin = self.base / "bin"
        self.bin.mkdir()
        self.commands = self.base / "docker-calls"
        docker = self.bin / "docker"
        docker.write_text("#!/usr/bin/env python3\nimport json,os,sys\n"
                          "with open(os.environ['DOCKER_CALLS'],'a') as f: f.write(json.dumps(sys.argv[1:])+'\\n')\n")
        docker.chmod(0o755)
        self.config = self.defaults("dedicated")

    def defaults(self, mode):
        values = {"VIDI_RUNNER_HOST_MODE": mode, "VIDI_RUNNER_CLEANUP_THRESHOLD": 70,
                  "VIDI_RUNNER_WARNING_THRESHOLD": 80, "VIDI_RUNNER_CRITICAL_THRESHOLD": 90,
                  "VIDI_RUNNER_RESOLVE_THRESHOLD": 70, "VIDI_RUNNER_CACHE_MAX_AGE": "72h",
                  "VIDI_RUNNER_TEMP_MAX_AGE": "24h", "VIDI_RUNNER_DIAG_MAX_AGE": "336h",
                  "VIDI_RUNNER_CONCURRENT_ADMISSION_FREE_GIB": 10}
        cleanup, warning, critical, admission = (12, 8, 5, 4) if mode == "dedicated" else (15, 10, 7, 5)
        values.update({"VIDI_RUNNER_CLEANUP_FREE_GIB": cleanup,
                       "VIDI_RUNNER_WARNING_FREE_GIB": warning,
                       "VIDI_RUNNER_CRITICAL_FREE_GIB": critical,
                       "VIDI_RUNNER_ADMISSION_FREE_GIB": admission})
        return values

    def sample(self, percent, free):
        size = 50 * self.v2.GIB
        return size, min(size, size * percent // 100), free * self.v2.GIB, percent

    def test_policy_refresh_stays_world_readable_under_service_umask(self):
        policy = self.base / "runner-maintenance.policy"
        old = os.umask(0o077)  # Matches UMask= in vidi-runner-maintenance.service.
        try:
            with patch.object(self.v2, "POLICY", policy):
                self.v2.public_policy(self.config)
        finally:
            os.umask(old)
        self.assertEqual(policy.stat().st_mode & 0o777, 0o644)
        self.assertIn("VIDI_RUNNER_HOST_MODE=dedicated", policy.read_text())

    def test_dedicated_and_shared_percent_and_absolute_thresholds(self):
        for mode in ("dedicated", "shared"):
            config = self.defaults(mode)
            self.assertEqual(self.v2.level(config, self.sample(60, 25)), "none")
            self.assertEqual(self.v2.level(config, self.sample(70, 25)), "routine")
            self.assertEqual(self.v2.level(config, self.sample(60, config["VIDI_RUNNER_CLEANUP_FREE_GIB"] - 1)), "routine")
            self.assertEqual(self.v2.level(config, self.sample(80, 25)), "pressure")
            self.assertEqual(self.v2.level(config, self.sample(60, config["VIDI_RUNNER_WARNING_FREE_GIB"] - 1)), "pressure")
            self.assertEqual(self.v2.level(config, self.sample(90, 25)), "critical")
            self.assertEqual(self.v2.level(config, self.sample(60, config["VIDI_RUNNER_CRITICAL_FREE_GIB"] - 1)), "critical")
            self.assertEqual(self.v2.level(config, self.sample(99, 0)), "critical")

    @unittest.skipUnless(os.name == "posix", "Docker command double requires POSIX executable semantics")
    def test_shared_cleanup_only_uses_owned_label(self):
        with patch.dict(os.environ, {"PATH": str(self.bin) + ":" + os.environ["PATH"], "DOCKER_CALLS": str(self.commands)}):
            for tier in ("routine", "pressure", "critical"):
                self.assertTrue(self.v2.docker_prune(self.defaults("shared"), tier))
        calls = [json.loads(line) for line in self.commands.read_text().splitlines()]
        self.assertEqual(len(calls), 12)
        for call in calls:
            self.assertNotIn("builder", call)
            self.assertNotIn("system", call)
            self.assertIn("label=vidi.ci.ephemeral=true", call)
            self.assertNotIn("until=72h", call)
        self.assertEqual({call[0] for call in calls}, {"image", "container", "network", "volume"})

    @unittest.skipUnless(os.name == "posix", "Docker command double requires POSIX executable semantics")
    def test_dedicated_levels_and_volume_label(self):
        with patch.dict(os.environ, {"PATH": str(self.bin) + ":" + os.environ["PATH"], "DOCKER_CALLS": str(self.commands)}):
            for tier in ("routine", "pressure", "critical"):
                self.assertTrue(self.v2.docker_prune(self.config, tier))
        calls = [json.loads(line) for line in self.commands.read_text().splitlines()]
        self.assertEqual(len(calls), 15)
        self.assertIn("until=72h", calls[0])
        self.assertIn("until=24h", calls[5])
        self.assertEqual(calls[10][:2], ["builder", "prune"])
        self.assertFalse(any(arg.startswith("until=") for arg in calls[10]))
        for call in calls:
            if call[0] == "volume": self.assertIn("label=vidi.ci.ephemeral=true", call)

    def test_admission_rejects_low_disk_even_when_unrelated_workloads_caused_it(self):
        config = self.defaults("shared")
        fd = os.open(self.base / "gate", os.O_CREAT | os.O_RDONLY, 0o644)
        with (patch.object(self.v2, "settings", return_value=config), patch.object(self.v2, "roots", return_value=[]),
              patch.object(self.v2, "locked", return_value=fd), patch.object(self.v2, "workers", return_value=1),
              patch.object(self.v2, "disk", side_effect=[self.sample(99, 1), self.sample(99, 1)]),
              patch.object(self.v2, "clean", return_value=True) as clean):
            with self.assertRaisesRegex(ValueError, "hard free-space floor"):
                self.v2.admit()
            clean.assert_called_once()

    def test_reporting_failure_is_bounded_and_does_not_raise(self):
        config = self.defaults("shared")
        config.update({"VIDI_RUNNER_NAME": "nexum", "VIDI_RUNNER_DISK_PATH": "/",
                       "VIDI_RUNNER_HEALTH_URL": "https://example.invalid/runner-health",
                       "VIDI_RUNNER_HEALTH_KEY": "secret" * 8})
        output = io.StringIO()
        with (patch.object(self.v2, "diagnostics", return_value={}),
              patch.object(self.v2.urllib.request, "build_opener", side_effect=OSError("secret" * 8)),
              contextlib.redirect_stdout(output)):
            self.v2.report(config, self.sample(99, 1), self.v2.GIB, "critical", "succeeded", [])
        self.assertIn("reporting failed", output.getvalue())
        self.assertNotIn("secret", output.getvalue())

    def test_second_worker_below_ten_gib_rejected_without_cleanup(self):
        fd = os.open(self.base / "gate", os.O_CREAT | os.O_RDONLY, 0o644)
        with (patch.object(self.v2, "settings", return_value=self.defaults("shared")),
              patch.object(self.v2, "roots", return_value=[]), patch.object(self.v2, "locked", return_value=fd),
              patch.object(self.v2, "workers", return_value=2),
              patch.object(self.v2, "disk", return_value=self.sample(75, 9)),
              patch.object(self.v2, "clean") as clean):
            with self.assertRaisesRegex(ValueError, "concurrent job"):
                self.v2.admit()
            clean.assert_not_called()

    def test_second_worker_also_respects_higher_configured_hard_floor(self):
        config = self.defaults("shared")
        config["VIDI_RUNNER_ADMISSION_FREE_GIB"] = 12
        fd = os.open(self.base / "gate", os.O_CREAT | os.O_RDONLY, 0o644)
        with (patch.object(self.v2, "settings", return_value=config),
              patch.object(self.v2, "roots", return_value=[]), patch.object(self.v2, "locked", return_value=fd),
              patch.object(self.v2, "workers", return_value=2),
              patch.object(self.v2, "disk", return_value=self.sample(75, 11)),
              patch.object(self.v2, "clean") as clean):
            with self.assertRaisesRegex(ValueError, "hard free-space floor"):
                self.v2.admit()
            clean.assert_not_called()

    def test_only_current_worker_may_clean_and_admit_after_remeasurement(self):
        fd = os.open(self.base / "gate", os.O_CREAT | os.O_RDONLY, 0o644)
        with (patch.object(self.v2, "settings", return_value=self.config), patch.object(self.v2, "roots", return_value=[]),
              patch.object(self.v2, "locked", return_value=fd), patch.object(self.v2, "workers", return_value=1),
              patch.object(self.v2, "disk", side_effect=[self.sample(92, 3), self.sample(68, 11)]),
              patch.object(self.v2, "clean", return_value=True) as clean):
            self.v2.admit()
            clean.assert_called_once()

    @unittest.skipUnless(os.name == "posix", "fd-pinned cleanup is Linux-only")
    def test_toolcache_retention_unknown_and_malformed_are_preserved(self):
        root = self.base / "runner"
        tool = root / "_work/_tool"
        for family in ("Python", "go", "node", "Java_Zulu_jdk", "Android"):
            for version in ("1.0.0", "2.0.0", "3.0.0", "malformed"):
                version_dir = tool / family / version
                (version_dir / "x64").mkdir(parents=True)
                (version_dir / "x64.complete").touch()
        self.assertTrue(self.v2.trim_tools(root, "pressure"))
        self.assertTrue((tool / "Python/2.0.0").exists())
        self.assertFalse((tool / "Python/1.0.0").exists())
        self.assertFalse((tool / "Java_Zulu_jdk/2.0.0").exists())
        self.assertTrue((tool / "Android/1.0.0").exists())
        self.assertTrue((tool / "Python/malformed").exists())
        self.assertTrue(self.v2.trim_tools(root, "critical"))
        self.assertFalse((tool / "Python/2.0.0").exists())
        self.assertTrue((tool / "Python/3.0.0").exists())

    @unittest.skipUnless(os.name == "posix", "fd-pinned cleanup is Linux-only")
    def test_temp_and_diag_age_cleanup_preserves_directories_and_update(self):
        root = self.base / "runner"
        temp = root / "_work/_temp"
        diag = root / "_diag"
        update = root / "_work/_update"
        temp.mkdir(parents=True); diag.mkdir(); update.mkdir()
        old_temp = temp / "old"; old_temp.write_text("discard")
        old_diag = diag / "old.log"; old_diag.write_text("discard")
        (update / "keep").write_text("runner update")
        old = time.time() - 30 * 24 * 3600
        os.utime(old_temp, (old, old)); os.utime(old_diag, (old, old))
        self.assertTrue(self.v2.remove_old_entries(temp, 24))
        self.assertTrue(self.v2.remove_old_entries(diag, 336))
        self.assertTrue(temp.is_dir() and diag.is_dir())
        self.assertFalse(old_temp.exists() or old_diag.exists())
        self.assertEqual((update / "keep").read_text(), "runner update")

    @unittest.skipUnless(os.name == "posix", "fd-pinned cleanup is Linux-only")
    def test_completed_hook_refuses_outside_and_symlink_paths(self):
        root = self.base / "runner"
        (root / "_work/_temp").mkdir(parents=True)
        outside = self.base / "outside"; outside.mkdir()
        (outside / "keep").write_text("keep")
        link = root / "_work/_temp/link"
        try:
            link.symlink_to(outside, target_is_directory=True)
        except OSError:
            pass  # Windows without Developer Mode still exercises outside-path refusal.
        fd = os.open(self.base / "gate", os.O_CREAT | os.O_RDONLY, 0o644)
        with (patch.object(self.v2, "roots", return_value=[root]), patch.object(self.v2, "locked", return_value=fd),
              patch.dict(os.environ, {"RUNNER_TEMP": str(root / "_work/_temp"), "GITHUB_WORKSPACE": str(outside),
                                   "GITHUB_REPOSITORY": "ilgax/Vidi"})):
            self.v2.complete()
        self.assertEqual((outside / "keep").read_text(), "keep")
        self.assertFalse(link.exists())
        (root / "_work/_temp").rmdir()
        (root / "_work/_temp").symlink_to(outside, target_is_directory=True)
        fd = os.open(self.base / "gate", os.O_RDONLY)
        with (patch.object(self.v2, "roots", return_value=[root]), patch.object(self.v2, "locked", return_value=fd),
              patch.dict(os.environ, {"RUNNER_TEMP": str(root / "_work/_temp"), "GITHUB_WORKSPACE": str(outside),
                                   "GITHUB_REPOSITORY": "ilgax/Vidi"})):
            with self.assertRaises(OSError):
                self.v2.complete()
        self.assertEqual((outside / "keep").read_text(), "keep")

    def test_source_has_no_generic_shared_cleanup_or_daemon_deletion(self):
        source = (ROOT / "deploy/runner-maintenance-v2.py").read_text()
        for forbidden in ("docker system prune", "/var/lib/docker", "/var/lib/containerd", "_update).unlink", "Android SDK"):
            self.assertNotIn(forbidden, source)
        self.assertIn('if mode == "dedicated"', source)
        self.assertIn('"--filter", LABEL', source)

    def test_shared_cleanup_never_vacuums_journal(self):
        with (patch.object(self.v2, "docker_prune", return_value=True),
              patch.object(self.v2.subprocess, "run") as run):
            self.assertTrue(self.v2.clean(self.defaults("shared"), "critical", []))
            run.assert_not_called()

    @unittest.skipUnless(os.name == "posix", "doctor checks Linux ownership and systemd")
    def test_doctor_success_missing_hook_and_invalid_mode(self):
        import contextlib
        import io
        import types
        library = self.base / "lib"; library.mkdir()
        state = self.base / "state"; state.mkdir()
        for name in ("runner-maintenance.sh", "runner-maintenance-v2.py", "runner-job-start.sh",
                     "runner-job-completed.sh", "runner-job-guard.py"):
            (library / name).touch(); (library / name).chmod(0o755)
        for name, mode in (("maintenance.lock", 0o600), ("host.lock", 0o644)):
            path = state / name; path.touch(); path.chmod(mode)
        actual_stat = Path.stat
        def root_stat(path, *args, **kwargs):
            info = actual_stat(path, *args, **kwargs)
            return types.SimpleNamespace(st_mode=info.st_mode, st_uid=0, st_nlink=info.st_nlink)
        healthy = types.SimpleNamespace(returncode=0)
        with (patch.object(self.v2, "BASE", state), patch.object(self.v2, "LIB", library),
              patch.object(Path, "stat", root_stat), patch.object(self.v2, "settings", return_value=self.config),
              patch.object(self.v2, "disk", return_value=self.sample(60, 15)),
              patch.object(self.v2, "roots", return_value=[self.base / "runner"]),
              patch.object(self.v2, "diagnostics", return_value={"runner_update": (123, "measured")}),
              patch.object(self.v2.subprocess, "run", return_value=healthy)):
            output = io.StringIO()
            with contextlib.redirect_stdout(output):
                self.assertEqual(self.v2.doctor(), 0)
            self.assertIn("Result: HEALTHY", output.getvalue())
            self.assertNotIn("health key", output.getvalue().lower())
            (library / "runner-job-completed.sh").unlink()
            with contextlib.redirect_stdout(io.StringIO()):
                self.assertNotEqual(self.v2.doctor(), 0)
        with patch.object(self.v2, "settings", side_effect=ValueError("Invalid host mode")):
            with contextlib.redirect_stdout(io.StringIO()):
                self.assertNotEqual(self.v2.doctor(), 0)


class GuardTests(unittest.TestCase):
    def test_v1_defaults_migrate_and_operator_override_survives(self):
        with tempfile.TemporaryDirectory() as temp:
            config = Path(temp) / "runner-maintenance.env"
            config.write_text("# preserve\nVIDI_RUNNER_CLEANUP_THRESHOLD=75\nVIDI_RUNNER_WARNING_THRESHOLD=81\n"
                              "VIDI_RUNNER_CRITICAL_THRESHOLD=90\nVIDI_RUNNER_RESOLVE_THRESHOLD=75\n"
                              "VIDI_RUNNER_CACHE_MAX_AGE=168h\nVIDI_RUNNER_HEALTH_KEY=secret-value\n")
            migrated, public = GUARD.prepare_config(config, "shared")
            self.assertIn(b"VIDI_RUNNER_HOST_MODE=shared", migrated)
            self.assertIn(b"VIDI_RUNNER_CLEANUP_THRESHOLD=70", migrated)
            self.assertIn(b"VIDI_RUNNER_RESOLVE_THRESHOLD=70", migrated)
            self.assertIn(b"VIDI_RUNNER_CACHE_MAX_AGE=72h", migrated)
            self.assertIn(b"VIDI_RUNNER_CLEANUP_FREE_GIB=15", migrated)
            self.assertIn(b"VIDI_RUNNER_WARNING_THRESHOLD=81", migrated)
            self.assertIn(b"VIDI_RUNNER_HEALTH_KEY=secret-value", migrated)
            self.assertNotIn(b"secret-value", public)
            with self.assertRaisesRegex(ValueError, "--host-mode"):
                GUARD.prepare_config(config, None)

    def test_custom_completed_hook_is_rejected_without_any_changes(self):
        roots, registry, _ = self.retirement_fixture()
        first = roots[0] / ".env"
        second = roots[1] / ".env"
        first.write_text("UNRELATED=keep\n")
        second.write_text(f"{GUARD.COMPLETED_KEY}=/custom/completed\n")
        before = first.read_bytes(), registry.read_bytes()
        with patch.object(GUARD, "runner_processes", return_value=[]):
            with self.assertRaisesRegex(ValueError, "Existing completed-job hook"):
                GUARD.install_hooks(roots, registry)
        self.assertEqual((first.read_bytes(), registry.read_bytes()), before)

    def retirement_fixture(self):
        temp = tempfile.TemporaryDirectory()
        self.addCleanup(temp.cleanup)
        base = Path(temp.name)
        roots = [base / "runner-a", base / "runner-b"]
        for root in roots:
            (root / "bin").mkdir(parents=True)
            (root / "bin/Runner.Listener").touch()
            (root / ".runner").touch()
            (root / ".env").write_text(
                f"SECRET=keep\n{GUARD.HOOK_KEY}={GUARD.HOOK}\n{GUARD.COMPLETED_KEY}={GUARD.COMPLETED_HOOK}\nOTHER=keep-too\n"
            )
        registry = base / "registry"
        registry.write_bytes(GUARD.registry_bytes(roots))
        proc = base / "proc"
        proc.mkdir()
        return roots, registry, proc

    def test_retire_existing_runner_preserves_other_entries_and_custom_hook(self):
        roots, registry, _ = self.retirement_fixture()
        other = (roots[1] / ".env").read_bytes()
        env = roots[0] / ".env"
        env.write_bytes(env.read_bytes() + f"{GUARD.HOOK_KEY}=/custom-hook\n".encode())
        with patch.object(GUARD, "runner_processes", return_value=[]):
            GUARD.remove_runner(roots[0], registry)
        self.assertEqual(
            env.read_text(),
            f"SECRET=keep\nOTHER=keep-too\n{GUARD.HOOK_KEY}=/custom-hook\n",
        )
        self.assertEqual(GUARD.registered_roots(registry), {roots[1]})
        self.assertEqual((roots[1] / ".env").read_bytes(), other)

    def test_explicit_stale_retirement_restores_cleanup(self):
        roots, registry, proc = self.retirement_fixture()
        shutil.rmtree(roots[0])
        with self.assertRaises(FileNotFoundError):
            GUARD.check_idle(registry, proc)
        with patch.object(GUARD, "runner_processes", return_value=[]):
            # Omitting a stale entry from normal installation never retires it.
            with self.assertRaises(ValueError):
                GUARD.install_hooks([roots[1]], registry)
            GUARD.remove_runner(roots[0], registry)
        self.assertEqual(GUARD.check_idle(registry, proc), 0)

    def test_retirement_rejects_unregistered_and_last_runner(self):
        roots, registry, _ = self.retirement_fixture()
        original = registry.read_bytes()
        with patch.object(GUARD, "runner_processes", return_value=[]):
            with self.assertRaisesRegex(ValueError, "not registered"):
                GUARD.remove_runner(registry.parent / "unknown", registry)
            self.assertEqual(registry.read_bytes(), original)
            GUARD.remove_runner(roots[0], registry)
            with self.assertRaisesRegex(ValueError, "last runner"):
                GUARD.remove_runner(roots[1], registry)
        self.assertEqual(GUARD.registered_roots(registry), {roots[1]})

    def test_retirement_refuses_listeners_and_workers(self):
        roots, registry, _ = self.retirement_fixture()
        original = registry.read_bytes()
        for name in ("Runner.Listener", "Runner.Worker"):
            with (
                patch.object(
                    GUARD, "runner_processes", return_value=[(name, Path("/proc/42"))]
                ),
                self.assertRaisesRegex(ValueError, "Stop all runner services"),
            ):
                GUARD.remove_runner(roots[0], registry)
            self.assertEqual(registry.read_bytes(), original)

    def test_multi_runner_io_failure_rolls_back_environment_changes(self):
        roots, registry, _ = self.retirement_fixture()
        for root in roots:
            (root / ".env").write_text("SECRET=original\n")
        original = registry.read_bytes()
        replace = os.replace

        def fail_second(source, target):
            if target == roots[1] / ".env":
                raise OSError("injected replacement failure")
            replace(source, target)

        with (
            patch.object(GUARD, "runner_processes", return_value=[]),
            patch.object(GUARD.os, "replace", side_effect=fail_second),
            self.assertRaises(OSError),
        ):
            GUARD.install_hooks(roots, registry)
        for root in roots:
            self.assertEqual((root / ".env").read_text(), "SECRET=original\n")
        self.assertEqual(registry.read_bytes(), original)

    def test_all_runners_are_validated_before_any_hook_change(self):
        roots, registry, _ = self.retirement_fixture()
        (roots[0] / ".env").write_text("SECRET=original\n")
        (roots[1] / ".env").write_text(f"{GUARD.HOOK_KEY}=/custom\n")
        with (
            patch.object(GUARD, "runner_processes", return_value=[]),
            self.assertRaisesRegex(ValueError, "Existing pre-job hook"),
        ):
            GUARD.install_hooks(roots, registry)
        self.assertEqual((roots[0] / ".env").read_text(), "SECRET=original\n")

    def test_guard_checks_workers_registration_and_hook(self):
        with tempfile.TemporaryDirectory() as temp:
            base = Path(temp)
            root = base / "runner"
            (root / "bin").mkdir(parents=True)
            (root / "bin/Runner.Listener").touch()
            (root / ".env").write_text(f"{GUARD.HOOK_KEY}={GUARD.HOOK}\n{GUARD.COMPLETED_KEY}={GUARD.COMPLETED_HOOK}\n")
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
                "--host-mode", "dedicated",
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
            config.write_text(config.read_text().replace("VIDI_RUNNER_HEALTH_KEY=", "VIDI_RUNNER_HEALTH_KEY=preserve-this-secret"))
            lock = dest / "var/lib/vidi-runner-maintenance/host.lock"
            inode = lock.stat().st_ino
            singleton = dest / "var/lib/vidi-runner-maintenance/maintenance.lock"
            singleton_inode = singleton.stat().st_ino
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
            self.assertIn("VIDI_RUNNER_HEALTH_KEY=preserve-this-secret", config.read_text())
            self.assertEqual(config.stat().st_mode & 0o777, 0o600)
            self.assertEqual(lock.stat().st_ino, inode)
            self.assertEqual(lock.stat().st_mode & 0o777, 0o644)
            self.assertEqual(singleton.stat().st_ino, singleton_inode)
            self.assertEqual(singleton.stat().st_mode & 0o777, 0o600)
            self.assertEqual((runner / ".env").read_bytes(), runner_env)
            self.assertEqual(
                (dest / "usr/local/lib/vidi/runner-maintenance.sh").stat().st_mode
                & 0o777,
                0o755,
            )
            self.assertTrue(
                (dest / "etc/systemd/system/vidi-runner-maintenance.timer").is_file()
            )
            # Exercise the public CLI: a normal install stays additive, then
            # explicit retirement changes only the requested registration/hook.
            other = base / "other-runner"
            (other / "bin").mkdir(parents=True)
            (other / "bin/Runner.Listener").touch()
            (other / ".runner").touch()
            additive = subprocess.run(
                [*command[:4], str(other)],
                env=env,
                capture_output=True,
                timeout=10,
                check=False,
            )
            self.assertEqual(additive.returncode, 0, additive.stderr)
            registry = dest / "etc/vidi/runner-maintenance.runners"
            self.assertEqual(GUARD.registered_roots(registry), {runner, other})
            other_env = (other / ".env").read_bytes()
            retired = subprocess.run(
                [*command[:2], "--remove-runner", str(runner)],
                env=env,
                capture_output=True,
                timeout=10,
                check=False,
            )
            self.assertEqual(retired.returncode, 0, retired.stderr)
            self.assertEqual(GUARD.registered_roots(registry), {other})
            self.assertEqual((runner / ".env").read_bytes(), b"EXISTING=keep\n\n")
            self.assertEqual((other / ".env").read_bytes(), other_env)
            self.assertIn("VIDI_RUNNER_HEALTH_KEY=preserve-this-secret", config.read_text())

    def test_runtime_install_failure_never_modifies_runner_environment(self):
        with tempfile.TemporaryDirectory() as temp:
            base = Path(temp)
            source = base / "deploy"
            shutil.copytree(ROOT / "deploy", source)
            proc = base / "proc"
            proc.mkdir()
            guard = source / "runner-job-guard.py"
            guard.write_text(
                guard.read_text().replace('proc=Path("/proc")', f'proc=Path("{proc}")')
            )
            runner = base / "runner"
            (runner / "bin").mkdir(parents=True)
            (runner / "bin/Runner.Listener").touch()
            (runner / ".runner").touch()
            env_file = runner / ".env"
            env_file.write_text("SECRET=preserve\n")
            fakebin = base / "bin"
            fakebin.mkdir()
            real_install = shutil.which("install")
            installer = fakebin / "install"
            installer.write_text(
                f'#!/bin/bash\n[[ "$*" != *runner-job-start.sh* ]] || exit 42\nexec "{real_install}" "$@"\n'
            )
            installer.chmod(0o755)
            for name in ("docker", "systemctl"):
                command = fakebin / name
                command.write_text("#!/bin/sh\nexit 99\n")
                command.chmod(0o755)
            dest = base / "stage"
            result = subprocess.run(
                ["bash", str(source / "install-runner-maintenance.sh"), "--host-mode", "dedicated", str(runner)],
                env={
                    **os.environ,
                    "PATH": str(fakebin) + ":" + os.environ["PATH"],
                    "DESTDIR": str(dest),
                },
                capture_output=True,
                timeout=10,
                check=False,
            )
            self.assertEqual(result.returncode, 42, result.stderr)
            self.assertEqual(env_file.read_text(), "SECRET=preserve\n")
            self.assertFalse((dest / "etc/vidi/runner-maintenance.runners").exists())


if __name__ == "__main__":
    unittest.main()
