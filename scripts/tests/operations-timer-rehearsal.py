#!/usr/bin/env python3
"""Opt-in native systemd rehearsal on a disposable Ubuntu host only.

Requires VIDI_TEST_NATIVE_TIMERS=1 and all verifier timer/service paths absent.
Uses a harmless, failing fixture job, never a real backup or restore. Run with
PYTHONPATH=services/operations from a source tree with Docker Compose installed.
"""

import json
import os
import shutil
import subprocess
import uuid
from pathlib import Path
from types import SimpleNamespace

from vidi_ops import timers
from vidi_ops.executor import Runner


def main():
    assert os.environ.get("VIDI_TEST_NATIVE_TIMERS") == "1" and os.geteuid() == 0
    assert Path("/run/systemd/system").is_dir()
    names = ("vidi-backup-verify.timer", "vidi-backup-verify.service")
    stamp = Path("/var/lib/systemd/timers/stamp-" + names[0])
    assert not stamp.exists() and not stamp.is_symlink()
    for directory in (
        "/etc/systemd/system",
        "/run/systemd/system",
        "/usr/lib/systemd/system",
        "/lib/systemd/system",
    ):
        for name in names:
            for suffix in ("", ".d"):
                path = Path(directory) / (name + suffix)
                assert not path.exists() and not path.is_symlink(), (
                    "Existing verifier configuration; rehearsal refused"
                )
    for name in names:
        state = subprocess.check_output(
            ["systemctl", "show", "--value", "-p", "LoadState", name], text=True
        ).strip()
        assert state == "not-found", "Existing verifier unit; rehearsal refused"

    root = Path("/opt/vidi-timer-rehearsal-" + uuid.uuid4().hex)
    root.mkdir(mode=0o700)
    runner = Runner(root)
    adapter = SimpleNamespace(root=root, state=root, role="verifier", runner=runner)
    manager = timers.BackupTimers(adapter)
    template_source = timers.TEMPLATES
    proof = []
    try:
        (root / ".deploy").mkdir()
        (root / "deploy").mkdir()
        (root / ".deploy/image-tag.env").write_text("VIDI_IMAGE_TAG=9.9.9\n")
        (root / "deploy/verify-backup.sh").write_text(
            "#!/usr/bin/bash\necho 'Harmless timer rehearsal job'\nexit 71\n"
        )
        (root / "deploy/backup-verifier.compose.yml").write_text(
            "name: " + root.name + "\nservices:\n  probe:\n    image: busybox:1.36\n"
        )
        templates = root / "definitions"
        templates.mkdir()
        for name in names:
            path = templates / name
            path.write_bytes((template_source / name).read_bytes())
            path.chmod(0o644)
        timers.TEMPLATES = templates
        for scenario in ("missing", "damaged", "masked"):
            if scenario != "missing":
                assert runner.run(["systemctl", "disable", "--now", names[0]])[0] == 0
                path = timers.SYSTEMD / names[1]
                if scenario == "masked":
                    path.unlink()
                    path.symlink_to("/dev/null")
                else:
                    path.write_text(
                        "[Service]\nType=oneshot\nExecStart=/usr/bin/false\n"
                    )
                assert runner.run(["systemctl", "daemon-reload"])[0] == 0
            before = manager.inspect(names[0])
            assert (
                before["available"] and before["repairable"] and not before["ready"]
            ), before
            result = manager.repair(names[0], before["revision"], runner.run)
            assert result["exit_code"] == 0 and result["data"]["timer"]["ready"], result
            proof.append(scenario)

        # The shipped service retries failures. Exhaust its bounded start limit
        # with this harmless fixture, cancelling each pending retry first.
        for attempt in range(3):
            if attempt:
                assert runner.run(["systemctl", "stop", names[1]], timeout=None)[0] == 0
            code, _ = runner.run(["systemctl", "start", names[1]], timeout=None)
            assert code != 0
        before = manager.inspect(names[0])
        assert before["service_state"] == "failed" and before["service_exit"] == "71", (
            before
        )
        result = manager.repair(names[0], before["revision"], runner.run)
        assert (
            result["exit_code"] == 0
            and result["data"]["timer"]["service_state"] == "failed"
        ), result
        proof.append("failed_job_evidence_preserved")
        print(
            json.dumps(
                {
                    "native_timer_repair": "passed",
                    "cases": proof,
                    "job": "harmless fixture only",
                }
            ),
            flush=True,
        )
    finally:
        # Only units proven absent at entry are touched. The fixture compose
        # project is unique and no containers or volumes are created by this test.
        runner.run(["systemctl", "disable", "--now", names[0]], timeout=None)
        runner.run(["systemctl", "stop", names[1]], timeout=None)
        runner.run(["systemctl", "reset-failed", *names], timeout=None)
        for name in names:
            (timers.SYSTEMD / name).unlink(missing_ok=True)
        stamp.unlink(missing_ok=True)
        runner.run(["systemctl", "daemon-reload"], timeout=None)
        timers.TEMPLATES = template_source
        assert root.resolve().parent == Path("/opt") and root.name.startswith(
            "vidi-timer-rehearsal-"
        )
        shutil.rmtree(root)


if __name__ == "__main__":
    main()
