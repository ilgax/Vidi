#!/usr/bin/env python3
"""Validate shipped units without installing Vidi or changing the CI host.

systemd-analyze checks command existence as well as unit syntax. Stage unchanged
units in an isolated root with an explicit inventory of executable placeholders
and OS dependencies. Nothing is executed, enabled or installed on the host.
The negative cases ensure unavailable commands and dependencies still fail.
"""

import configparser
import os
import shutil
import subprocess
import tempfile
import unittest
from pathlib import Path

ROOT = Path(__file__).resolve().parents[2]
EXECUTABLES = (
    "usr/bin/bash",
    "usr/bin/test",
    "usr/bin/flock",
    "usr/bin/docker",
    "usr/bin/true",
    "opt/vidi-operations/venv/bin/python",
)
TARGETS = (
    "basic",
    "sysinit",
    "shutdown",
    "network-online",
    "multi-user",
    "timers",
)


class SystemdUnitsTest(unittest.TestCase):
    def setUp(self):
        self.temporary = tempfile.TemporaryDirectory(prefix="vidi-systemd-check-")
        self.addCleanup(self.temporary.cleanup)
        self.root = Path(self.temporary.name)
        self.units = self.root / "usr/lib/systemd/system"
        self.units.mkdir(parents=True)
        for relative in EXECUTABLES:
            path = self.root / relative
            path.parent.mkdir(parents=True, exist_ok=True)
            path.write_text("#!/bin/sh\nexit 1\n")
            path.chmod(0o755)
        for target in TARGETS:
            (self.units / f"{target}.target").write_text(
                "[Unit]\nDescription=Unit validation dependency\nDefaultDependencies=no\n"
            )
        (self.units / "docker.service").write_text(
            "[Unit]\nDescription=Unit validation Docker dependency\n"
            "[Service]\nExecStart=/usr/bin/true\n"
        )
        self.shipped = sorted(
            path
            for path in (ROOT / "deploy/systemd").iterdir()
            if path.suffix in {".service", ".timer"}
        )
        self.assertTrue(self.shipped)
        for path in self.shipped:
            shutil.copyfile(path, self.units / path.name)

    def verify(self):
        names = {path.name for path in self.shipped}
        # verify does not automatically load a timer's target service. Include
        # those explicitly so a misspelled Unit= cannot pass unnoticed.
        for path in self.shipped:
            if path.suffix == ".timer":
                timer = configparser.ConfigParser(interpolation=None, strict=False)
                timer.read(self.units / path.name)
                names.add(timer.get("Timer", "Unit", fallback=path.stem + ".service"))
        return subprocess.run(
            [
                "systemd-analyze",
                "verify",
                "--man=no",
                "--recursive-errors=yes",
                f"--root={self.root}",
                *(f"/usr/lib/systemd/system/{name}" for name in sorted(names)),
            ],
            env={**os.environ, "LC_ALL": "C", "SYSTEMD_COLORS": "0"},
            capture_output=True,
            text=True,
            timeout=30,
            check=False,
        )

    def test_all_shipped_units(self):
        result = self.verify()
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)

    def test_missing_operations_executable_is_rejected(self):
        (self.root / "opt/vidi-operations/venv/bin/python").unlink()
        result = self.verify()
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("/opt/vidi-operations/venv/bin/python", result.stderr)

    def test_missing_required_service_is_rejected(self):
        (self.units / "docker.service").unlink()
        result = self.verify()
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("docker.service", result.stderr)

    def test_missing_timer_service_is_rejected(self):
        path = self.units / "vidi-backup.timer"
        path.write_text(
            path.read_text().replace("Unit=vidi-backup.service", "Unit=missing.service")
        )
        result = self.verify()
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("missing.service", result.stderr)

    def test_service_without_start_command_is_rejected(self):
        path = self.units / "vidi-operations.service"
        path.write_text(
            "\n".join(
                line
                for line in path.read_text().splitlines()
                if not line.startswith("ExecStart=")
            )
        )
        result = self.verify()
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("vidi-operations.service", result.stderr)


if __name__ == "__main__":
    unittest.main()
