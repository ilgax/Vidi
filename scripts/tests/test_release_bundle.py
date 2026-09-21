"""Archive boundaries and real Linux flock/symlink activation contracts."""

import importlib.util
import io
import json
import os
import stat
import tarfile
import tempfile
import unittest
from datetime import UTC, datetime
from pathlib import Path
from unittest.mock import patch

ROOT = Path(__file__).resolve().parents[2]
SPEC = importlib.util.spec_from_file_location(
    "release_bundle", ROOT / "deploy/production/release-bundle.py"
)
BUNDLE = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(BUNDLE)
BACKUP_SPEC = importlib.util.spec_from_file_location(
    "backup_receipt", ROOT / "deploy/production/backup-receipt.py"
)
BACKUP = importlib.util.module_from_spec(BACKUP_SPEC)
BACKUP_SPEC.loader.exec_module(BACKUP)


class BackupReceiptTest(unittest.TestCase):
    def setUp(self):
        self.now = 1789082000
        self.report = {
            "format": 1,
            "snapshot_key": "rolling/2026/09/vidi-test-sha256_" + "a" * 64 + ".tar.age",
            "snapshot_created_at": self.timestamp(self.now - 30),
            "completed_at": self.now - 1,
            "release": "v1.4.1",
            "schema": {"alembic": "oldrev", "nanomdm": "1"},
            "physical_backup_checks": "passed",
            "ciphertext_checks": "passed",
            "signature_checks": "passed",
        }

    def timestamp(self, seconds):
        return datetime.fromtimestamp(seconds, UTC).strftime("%Y-%m-%dT%H:%M:%SZ")

    def validate(self, report=None, started=None):
        return BACKUP.validate(
            json.dumps(report or self.report),
            "v1.4.1",
            "oldrev",
            self.now - 60 if started is None else started,
            self.now,
        )

    def test_complete_fresh_receipt_is_accepted(self):
        self.assertEqual(self.validate(), self.report)

    def test_incomplete_or_wrong_release_and_schema_are_rejected(self):
        for key, value in (
            ("release", "v1.4.2"),
            ("schema", {"alembic": "newrev", "nanomdm": "1"}),
            ("schema", {"alembic": "oldrev", "nanomdm": "1", "password": "private"}),
            ("physical_backup_checks", "failed"),
            ("ciphertext_checks", "unknown"),
            ("signature_checks", "failed"),
            ("format", True),
        ):
            with self.subTest(key=key, value=value), self.assertRaises(ValueError):
                self.validate({**self.report, key: value})

    def test_stale_future_and_replayed_receipts_are_rejected(self):
        for key, value in (
            ("completed_at", self.now + 1),
            ("completed_at", self.now - 50),
            ("snapshot_created_at", self.timestamp(self.now - 61)),
            ("snapshot_created_at", self.timestamp(self.now + 1)),
            ("snapshot_created_at", "2026-09-31T00:00:00Z"),
            ("snapshot_key", self.report["snapshot_key"].replace("2026/09", "9999/12")),
        ):
            with self.subTest(key=key, value=value), self.assertRaises(ValueError):
                self.validate({**self.report, key: value})
        with self.assertRaises(ValueError):
            self.validate(started=self.now - BACKUP.MAX_AGE - 1)

    def test_private_extra_or_unbounded_output_is_rejected(self):
        for raw in (
            b"x" * (BACKUP.MAX_RECEIPT + 1),
            b"[]",
            b"{}",
            b"private error output",
            json.dumps({**self.report, "password": "private"}),
        ):
            with self.assertRaises(ValueError):
                BACKUP.validate(raw, "v1.4.1", "oldrev", self.now - 60, self.now)

    def test_initial_backup_requires_explicit_matching_bundle_and_schema(self):
        report = {**self.report, "schema": {"alembic": "initial-provisioning", "nanomdm": "initial-provisioning"}, "initial_deployment_bundle": "a" * 64}
        self.assertEqual(BACKUP.validate(json.dumps(report), "v1.4.1", "initial-provisioning", self.now - 60, self.now, initial_bundle="a" * 64), report)
        for change in ({"initial_deployment_bundle": "b" * 64}, {"schema": {"alembic": "oldrev", "nanomdm": "initial-provisioning"}}):
            with self.assertRaises(ValueError):
                BACKUP.validate(json.dumps({**report, **change}), "v1.4.1", "initial-provisioning", self.now - 60, self.now, initial_bundle="a" * 64)
        with self.assertRaises(ValueError):
            BACKUP.validate(json.dumps(report), "v1.4.1", "initial-provisioning", self.now - 60, self.now)
        with self.assertRaises(ValueError):
            BACKUP.validate(json.dumps(self.report), "v1.4.1", "oldrev", self.now - 60, self.now, initial_bundle="a" * 64)


class BundleTest(unittest.TestCase):
    def setUp(self):
        self.temporary = tempfile.TemporaryDirectory()
        self.addCleanup(self.temporary.cleanup)
        self.work = Path(self.temporary.name)
        self.source = self.work / "source"
        self.runtime = self.work / "runtime"
        self.archive = self.work / "bundle.tar"
        self.source.mkdir()
        self.runtime.mkdir()
        self.populate(self.source, "new")
        self.populate(self.runtime, "old")
        (self.runtime / ".env").write_text("PRIVATE_CONFIGURATION=test-only\n")
        (self.runtime / ".deploy").mkdir()
        (self.runtime / ".deploy/active-release").write_text("v1.4.1")
        self.digest = BUNDLE.pack(self.source, self.archive, "v1.4.2", "a" * 40)

    def populate(self, root, version):
        for name in BUNDLE.FILES:
            path = root / name
            path.parent.mkdir(parents=True, exist_ok=True)
            path.write_text(version + ":" + name)
        (root / "deploy/operations-lock.sh").write_bytes(
            (ROOT / "deploy/operations-lock.sh").read_bytes()
        )
        # Exercise the production script's actual lock-adoption prologue.
        prologue = (
            (ROOT / "deploy/production/deploy.sh")
            .read_text()
            .split('previous_release=""', 1)[0]
        )
        (root / "deploy/production/deploy.sh").write_text(
            prologue
            + """
if flock -n .deploy/operations.lock true; then exit 81; fi
if flock -n .deploy/production-deploy.lock true; then exit 82; fi
if [[ ${BUNDLE_TEST_FAIL:-} == recovery ]]; then printf '%s' "$release" > .deploy/recovery-required; exit 42; fi
if [[ ${BUNDLE_TEST_FAIL:-} == preparation ]]; then exit 42; fi
printf '%s' "$release" > .deploy/active-release
rm -f .deploy/recovery-required
""",
            newline="\n",
        )

    def test_archive_is_deterministic_and_exactly_scoped(self):
        second = BUNDLE.pack(self.source, self.work / "second.tar", "v1.4.2", "a" * 40)
        self.assertEqual(self.digest, second)
        manifest, files = BUNDLE.verify(self.archive, self.digest, "v1.4.2")
        self.assertEqual(set(files), set(BUNDLE.FILES))
        self.assertEqual(manifest["commit"], "a" * 40)
        self.assertNotIn(".env", files)
        for digest, release in (("0" * 64, "v1.4.2"), (self.digest, "v1.4.3")):
            with self.assertRaises(ValueError):
                BUNDLE.verify(self.archive, digest, release)

    def test_archive_rejects_traversal_links_duplicates_and_rewritten_content(self):
        for case in ("traversal", "symlink", "duplicate", "modified"):
            with self.subTest(case=case):
                candidate = self.work / (case + ".tar")
                with (
                    tarfile.open(self.archive) as old,
                    tarfile.open(candidate, "w") as new,
                ):
                    for member in old:
                        data = old.extractfile(member).read()
                        if case == "modified" and member.name == "docker-compose.yml":
                            data = b"forged contents"
                            member.size = len(data)
                        new.addfile(member, io.BytesIO(data))
                    if case != "modified":
                        entry = tarfile.TarInfo(
                            "../.env" if case == "traversal" else "docker-compose.yml"
                        )
                        if case == "symlink":
                            entry.type, entry.linkname = tarfile.SYMTYPE, "/etc/passwd"
                        new.addfile(entry, io.BytesIO(b""))
                with self.assertRaises(ValueError):
                    BUNDLE.verify(
                        candidate, BUNDLE.sha(candidate.read_bytes()), "v1.4.2"
                    )

    @unittest.skipUnless(os.name == "posix", "Linux rollback bundle pointers")
    def test_rollback_accepts_a_pre_relay_bundle_with_fewer_files(self):
        # The preceding release predates a newly bundled file. Rollback must
        # validate exactly what that bundle declared instead of rejecting it.
        old_names = [
            name
            for name in BUNDLE.FILES
            if name != "deploy/sync-relay-certificates.sh"
        ]
        old_files = {name: (self.source / name).read_bytes() for name in old_names}
        old_manifest = {
            "format": 1,
            "release": "v1.4.1",
            "commit": "b" * 40,
            "files": {name: BUNDLE.sha(data) for name, data in old_files.items()},
        }
        new_files = {name: (self.source / name).read_bytes() for name in BUNDLE.FILES}
        new_manifest = {
            "format": 1,
            "release": "v1.4.2",
            "commit": "a" * 40,
            "files": {name: BUNDLE.sha(data) for name, data in new_files.items()},
        }
        state = self.runtime / ".deploy"
        state.mkdir(parents=True, exist_ok=True)
        bundles = state / "bundles"
        bundles.mkdir(exist_ok=True)
        previous = BUNDLE.materialize(bundles, "b" * 64, old_manifest, old_files)
        current = BUNDLE.materialize(bundles, "a" * 64, new_manifest, new_files)
        BUNDLE.switch_link(state / "current-bundle", current)
        BUNDLE.switch_link(state / "previous-bundle", previous)
        (state / "bundle-attempt.json").write_text(
            json.dumps(
                {
                    "status": "deploying",
                    "bundle": "a" * 64,
                    "release": "v1.4.2",
                    "previous_release": "v1.4.1",
                }
            )
        )
        (state / "recovery-required").write_text("v1.4.2")
        (state / "active-release").write_text("v1.4.1")
        operation_lock = state / "operations.lock"
        deployment_lock = state / "production-deploy.lock"
        operation_lock.touch()
        deployment_lock.touch()
        descriptors = [
            os.open(operation_lock, os.O_RDWR),
            os.open(deployment_lock, os.O_RDWR),
        ]
        self.addCleanup(lambda: [os.close(fd) for fd in descriptors])
        with patch.dict(
            os.environ,
            {
                "VIDI_OPERATIONS_LOCK_FD": str(descriptors[0]),
                "VIDI_DEPLOYMENT_LOCK_FD": str(descriptors[1]),
            },
        ):
            BUNDLE.rollback_files(self.runtime, "v1.4.1", "a" * 64)
        self.assertEqual((state / "current-bundle").resolve(), previous)
        self.assertFalse((previous / "deploy/sync-relay-certificates.sh").exists())

    @unittest.skipUnless(
        os.name == "posix", "Linux activation is exercised in the container rehearsal"
    )
    def test_activation_holds_both_real_locks_and_changes_one_bundle_pointer(self):
        self.assertEqual(
            BUNDLE.activate(
                self.runtime, self.archive, self.digest, "v1.4.2", "v1.4.1"
            ),
            0,
        )
        self.assertEqual(
            (self.runtime / ".deploy/current-bundle").resolve().name, self.digest
        )
        for name in BUNDLE.FILES:
            self.assertTrue((self.runtime / name).is_symlink())
            self.assertEqual(stat.S_IMODE((self.runtime / name).stat().st_mode), 0o644)
            self.assertEqual(
                (self.runtime / name).read_bytes(), (self.source / name).read_bytes()
            )
        self.assertEqual(
            (self.runtime / ".env").read_text(), "PRIVATE_CONFIGURATION=test-only\n"
        )
        with self.assertRaises(ValueError):
            BUNDLE.activate(self.runtime, self.archive, self.digest, "v1.4.2", "v1.4.1")

    @unittest.skipUnless(os.name == "posix", "Linux runtime verification")
    def test_maintenance_runtime_verification_is_read_only_and_rejects_damage(self):
        self.assertEqual(
            BUNDLE.activate(
                self.runtime, self.archive, self.digest, "v1.4.2", "v1.4.1"
            ),
            0,
        )
        receipt = (self.runtime / ".deploy/bundle-attempt.json").read_bytes()
        BUNDLE.verify_runtime(self.runtime, "v1.4.2", self.digest)
        self.assertEqual(
            (self.runtime / ".deploy/bundle-attempt.json").read_bytes(), receipt
        )
        with self.assertRaises(ValueError):
            BUNDLE.verify_runtime(self.runtime, "v1.4.2", "f" * 64)
        with self.assertRaises(ValueError):
            BUNDLE.verify_runtime(self.runtime, "v1.4.1", self.digest)
        (self.runtime / "docker-compose.yml").write_text("damaged")
        with self.assertRaises(ValueError):
            BUNDLE.verify_runtime(self.runtime, "v1.4.2", self.digest)

    @unittest.skipUnless(
        os.name == "posix", "Linux activation is exercised in the container rehearsal"
    )
    def test_held_operation_or_deployment_lock_prevents_any_runtime_replacement(self):
        import fcntl

        original = (self.runtime / "docker-compose.yml").read_bytes()
        for name in ("operations.lock", "production-deploy.lock"):
            with (self.runtime / ".deploy" / name).open("a") as lock:
                fcntl.flock(lock, fcntl.LOCK_EX)
                with self.assertRaises(BlockingIOError):
                    BUNDLE.activate(self.runtime, self.archive, self.digest, "v1.4.2")
            self.assertEqual(
                (self.runtime / "docker-compose.yml").read_bytes(), original
            )
            self.assertFalse((self.runtime / ".deploy/current-bundle").exists())

    @unittest.skipUnless(
        os.name == "posix", "Linux activation is exercised in the container rehearsal"
    )
    def test_interrupted_initial_link_conversion_keeps_old_bytes_and_can_resume(self):
        original = {name: (self.runtime / name).read_bytes() for name in BUNDLE.FILES}
        switch = BUNDLE.switch_link

        def interrupted(path, target):
            if path == self.runtime / "deploy/production/deploy.sh":
                raise OSError("simulated interruption")
            return switch(path, target)

        with (
            patch.object(BUNDLE, "switch_link", interrupted),
            self.assertRaises(OSError),
        ):
            BUNDLE.activate(self.runtime, self.archive, self.digest, "v1.4.2")
        self.assertEqual(
            {name: (self.runtime / name).read_bytes() for name in BUNDLE.FILES},
            original,
        )
        self.assertEqual(
            BUNDLE.activate(self.runtime, self.archive, self.digest, "v1.4.2"), 0
        )

    @unittest.skipUnless(
        os.name == "posix", "Linux activation is exercised in the container rehearsal"
    )
    def test_preparation_failure_restores_bundle_but_recovery_marker_retains_candidate(
        self,
    ):
        original = (self.runtime / "docker-compose.yml").read_bytes()
        with patch.dict(os.environ, BUNDLE_TEST_FAIL="preparation"):
            self.assertEqual(
                BUNDLE.activate(self.runtime, self.archive, self.digest, "v1.4.2"), 42
            )
        self.assertEqual((self.runtime / "docker-compose.yml").read_bytes(), original)
        with patch.dict(os.environ, BUNDLE_TEST_FAIL="recovery"):
            self.assertEqual(
                BUNDLE.activate(self.runtime, self.archive, self.digest, "v1.4.2"), 42
            )
        self.assertEqual(
            (self.runtime / ".deploy/current-bundle").resolve().name, self.digest
        )
        self.assertTrue((self.runtime / ".deploy/recovery-required").exists())

    @unittest.skipUnless(os.name == "posix", "Linux recovery rehearsal")
    def test_interrupted_deployment_resumes_recorded_target_and_keeps_unknown_history(
        self,
    ):
        with (
            patch.object(
                BUNDLE, "run_deployment", side_effect=OSError("executor lost")
            ),
            self.assertRaises(OSError),
        ):
            BUNDLE.activate(self.runtime, self.archive, self.digest, "v1.4.2")
        state = self.runtime / ".deploy"
        self.assertEqual((state / "active-release").read_text(), "v1.4.1")
        with self.assertRaisesRegex(ValueError, "Reconcile"):
            BUNDLE.activate(self.runtime, self.archive, self.digest, "v1.4.2")
        self.assertEqual(BUNDLE.reconcile(self.runtime), 0)
        self.assertEqual((state / "active-release").read_text(), "v1.4.2")
        receipt = json.loads((state / "bundle-attempt.json").read_bytes())
        history = [
            json.loads(path.read_bytes())
            for path in (state / "bundle-history").iterdir()
        ]
        self.assertEqual(receipt["kind"], "reconcile")
        self.assertEqual(receipt["status"], "succeeded")
        self.assertTrue(any(row["status"] == "interrupted" for row in history))
        self.assertFalse((state / "recovery-required").exists())
        self.assertEqual(
            json.loads((state / "bundle-last-success.json").read_bytes()), receipt
        )

    @unittest.skipUnless(os.name == "posix", "Linux first-deployment recovery")
    def test_first_failed_and_interrupted_deployments_resume_without_active_release(self):
        state = self.runtime / ".deploy"
        (state / "active-release").unlink()
        with patch.dict(os.environ, BUNDLE_TEST_FAIL="recovery"):
            self.assertEqual(BUNDLE.activate(self.runtime, self.archive, self.digest, "v1.4.2"), 42)
        self.assertFalse((state / "active-release").exists())
        with self.assertRaisesRegex(ValueError, "Reconcile"):
            BUNDLE.activate(self.runtime, self.archive, self.digest, "v1.4.2")
        with (
            patch.object(BUNDLE, "run_deployment", side_effect=OSError("executor interrupted")),
            self.assertRaises(OSError),
        ):
            BUNDLE.reconcile(self.runtime)
        with patch.object(BUNDLE, "run_deployment", wraps=BUNDLE.run_deployment) as run:
            self.assertEqual(BUNDLE.reconcile(self.runtime), 0)
            self.assertEqual(run.call_args.kwargs["initial_bundle"], self.digest)
            self.assertIs(run.call_args.kwargs["recovering"], True)
        receipt = json.loads((state / "bundle-last-success.json").read_bytes())
        self.assertTrue(receipt["initial_recovery"])
        self.assertIsNone(receipt["previous_release"])
        self.assertEqual((state / "active-release").read_text(), "v1.4.2")

    @unittest.skipUnless(os.name == "posix", "Linux first-deployment boundaries")
    def test_first_recovery_rejects_absent_corrupt_or_mismatched_target_before_execution(self):
        state = self.runtime / ".deploy"
        (state / "active-release").unlink()
        with patch.dict(os.environ, BUNDLE_TEST_FAIL="recovery"):
            BUNDLE.activate(self.runtime, self.archive, self.digest, "v1.4.2")
        original = (state / "bundle-attempt.json").read_bytes()
        attempt = json.loads(original)
        for replacement in (
            {**attempt, "previous_release": "v1.4.1"},
            {key: value for key, value in attempt.items() if key != "previous_release"},
            {**attempt, "bundle": "f" * 64},
            {**attempt, "release": "v9.9.9"},
        ):
            with self.subTest(replacement=replacement), patch.object(BUNDLE, "run_deployment") as run:
                (state / "bundle-attempt.json").write_text(json.dumps(replacement))
                with self.assertRaises((ValueError, OSError)):
                    BUNDLE.reconcile(self.runtime)
                run.assert_not_called()
        (state / "bundle-attempt.json").write_bytes(original)
        target = state / "bundles" / self.digest / "docker-compose.yml"
        target.write_text("corrupted")
        with patch.object(BUNDLE, "run_deployment") as run:
            with self.assertRaises(ValueError):
                BUNDLE.reconcile(self.runtime)
            run.assert_not_called()

    @unittest.skipUnless(os.name == "posix", "Linux initial database admission")
    def test_initial_database_checkpoint_requires_matching_inherited_deployment(self):
        state = self.runtime / ".deploy"
        (state / "active-release").unlink()

        def initialize(root, descriptors, release, **_kwargs):
            with patch.dict(os.environ, VIDI_OPERATIONS_LOCK_FD=str(descriptors[0]), VIDI_DEPLOYMENT_LOCK_FD=str(descriptors[1])):
                with self.assertRaisesRegex(ValueError, "No retained"):
                    BUNDLE.initial_database(root, release, self.digest)
                BUNDLE.initial_database(root, release, self.digest, record=True)
                BUNDLE.initial_database(root, release, self.digest)
                with self.assertRaises(ValueError):
                    BUNDLE.initial_database(root, release, "f" * 64)
            return 42

        with patch.object(BUNDLE, "run_deployment", initialize):
            BUNDLE.activate(self.runtime, self.archive, self.digest, "v1.4.2")
        checkpoint = json.loads((state / "initial-deployment.json").read_bytes())
        self.assertEqual(checkpoint["bundle"], self.digest)
        self.assertTrue(checkpoint["empty_database_verified"])
        with self.assertRaisesRegex(ValueError, "deployment locks"):
            BUNDLE.initial_database(self.runtime, "v1.4.2", self.digest, record=True)

    @unittest.skipUnless(os.name == "posix", "Linux recovery rehearsal")
    def test_recovery_is_repeatable_after_preparation_failure_or_second_interruption(
        self,
    ):
        with (
            patch.object(
                BUNDLE, "run_deployment", side_effect=OSError("executor lost")
            ),
            self.assertRaises(OSError),
        ):
            BUNDLE.activate(self.runtime, self.archive, self.digest, "v1.4.2")
        with patch.dict(os.environ, BUNDLE_TEST_FAIL="preparation"):
            self.assertEqual(BUNDLE.reconcile(self.runtime), 42)
        state = self.runtime / ".deploy"
        self.assertEqual((state / "recovery-required").read_text().strip(), "v1.4.2")
        with (
            patch.object(BUNDLE, "run_deployment", side_effect=OSError("again")),
            self.assertRaises(OSError),
        ):
            BUNDLE.reconcile(self.runtime)
        self.assertEqual(BUNDLE.reconcile(self.runtime), 0)
        self.assertEqual((state / "active-release").read_text(), "v1.4.2")

    @unittest.skipUnless(os.name == "posix", "Linux recovery rehearsal")
    def test_recovery_rejects_damaged_bundle_and_changed_runtime_link_without_execution(
        self,
    ):
        BUNDLE.activate(self.runtime, self.archive, self.digest, "v1.4.2")
        source = self.runtime / "docker-compose.yml"
        original = source.read_bytes()
        source.write_text("tampered")
        with patch.object(BUNDLE, "run_deployment") as run:
            with self.assertRaises(ValueError):
                BUNDLE.reconcile(self.runtime)
            run.assert_not_called()
        source.write_bytes(original)
        source.unlink()
        source.write_bytes(original)
        with patch.object(BUNDLE, "run_deployment") as run:
            with self.assertRaisesRegex(ValueError, "Runtime files"):
                BUNDLE.reconcile(self.runtime)
            run.assert_not_called()

    @unittest.skipUnless(os.name == "posix", "Linux recovery rehearsal")
    def test_recovery_adopts_the_executors_real_operation_lock(self):
        import fcntl

        BUNDLE.activate(self.runtime, self.archive, self.digest, "v1.4.2")
        state = self.runtime / ".deploy"
        with (state / "operations.lock").open("a") as handle:
            fcntl.flock(handle, fcntl.LOCK_EX | fcntl.LOCK_NB)
            with patch.dict(os.environ, VIDI_OPERATIONS_LOCK_FD=str(handle.fileno())):
                self.assertEqual(BUNDLE.reconcile(self.runtime), 0)
        with (
            patch.dict(os.environ, VIDI_OPERATIONS_LOCK_FD="1"),
            self.assertRaises(ValueError),
        ):
            BUNDLE.reconcile(self.runtime)

    def test_history_retention_preserves_success_and_does_not_attach_stale_backups(
        self,
    ):
        state = self.runtime / ".deploy"
        success = {"started_at": 1.0, "status": "succeeded", "release": "v1.4.1"}
        BUNDLE.save_attempt(state, success)
        for started in range(2, BUNDLE.HISTORY_LIMIT + 5):
            BUNDLE.save_attempt(
                state, {"started_at": float(started), "status": "failed"}
            )
        self.assertEqual(
            len(list((state / "bundle-history").iterdir())), BUNDLE.HISTORY_LIMIT
        )
        self.assertEqual(
            json.loads((state / "bundle-last-success.json").read_bytes()), success
        )
        (state / "predeploy-backup.json").write_text(
            json.dumps({"completed_at": 1, "release": "v1.4.1"})
        )
        receipt = {"started_at": 200.0, "previous_release": "v1.4.1"}
        BUNDLE.finish_attempt(state, receipt, 42)
        self.assertNotIn("backup", receipt)
        receipt["started_at"] = 1.0
        BUNDLE.finish_attempt(state, receipt, 42)
        self.assertEqual(receipt["backup"]["release"], "v1.4.1")


if __name__ == "__main__":
    unittest.main()
