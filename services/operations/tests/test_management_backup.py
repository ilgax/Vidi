import json
import os
import shutil
import sqlite3
import subprocess
import tarfile
import threading
from pathlib import Path

import pytest
from cryptography.fernet import Fernet, InvalidToken
from vidi_ops import management_backup as backup
from vidi_ops.auth import Auth
from vidi_ops.recovery_access import RecoveryAccess
from vidi_ops.store import Store
from vidi_ops.vault import Vault


@pytest.fixture
def state(tmp_path):
    store = Store(tmp_path / "operations.sqlite")
    auth = Auth(store, "https://ops.example.test", "ops.example.test")
    auth.bootstrap("dev", "private-fixture-password")
    vault = Vault(store)
    vault.put("outage_webhook", "private-webhook-canary", "test")
    config = tmp_path / "operations.env"
    config.write_text("OPS_ORIGIN=https://ops.example.test\n")
    return store, auth, vault, config


def test_online_snapshot_preserves_committed_wal_and_matching_encryption_key(
    state, tmp_path
):
    store, _, _, _ = state
    connection = sqlite3.connect(store.path)
    connection.execute("PRAGMA wal_autocheckpoint=0")
    connection.execute(
        "INSERT INTO audit(at,actor,action,target,details) VALUES(1,'test','wal-only','target','{}')"
    )
    connection.commit()
    assert Path(store.path + "-wal").exists()
    try:
        target = tmp_path / "snapshot.sqlite"
        key = Path(store.path).with_suffix(".key").read_bytes()
        backup.snapshot(Path(store.path), target, key)
        restored = Store(target)
        target.with_suffix(".key").write_bytes(key)
        assert Vault(restored).get("outage_webhook") == "private-webhook-canary"
        with restored.connect() as snapshot:
            assert (
                snapshot.execute(
                    "SELECT count(*) FROM audit WHERE action='wal-only'"
                ).fetchone()[0]
                == 1
            )
            assert snapshot.execute("PRAGMA quick_check").fetchone()[0] == "ok"
    finally:
        connection.close()


def test_mismatched_key_and_corrupt_database_do_not_create_backup(state, tmp_path):
    store, _, _, _ = state
    with pytest.raises(InvalidToken):
        backup.snapshot(
            Path(store.path), tmp_path / "bad-key.sqlite", Fernet.generate_key()
        )
    corrupt = tmp_path / "corrupt.sqlite"
    corrupt.write_bytes(b"private-corrupt-canary")
    with pytest.raises(sqlite3.DatabaseError):
        backup.snapshot(
            corrupt,
            tmp_path / "bad-database.sqlite",
            Path(store.path).with_suffix(".key").read_bytes(),
        )


@pytest.mark.skipif(os.name != "posix", reason="Linux file and lock protections")
def test_interrupted_cleanup_refuses_links_and_competing_backup(tmp_path):
    directory = tmp_path / "backups"
    directory.mkdir(mode=0o700)
    workspace = directory / ".snapshot-abcdefgh"
    workspace.mkdir(mode=0o700)
    outside = tmp_path / "retained"
    outside.write_text("must remain")
    (workspace / "operations.sqlite").symlink_to(outside)
    with pytest.raises(ValueError):
        backup.clean_interrupted_snapshots(directory)
    assert outside.read_text() == "must remain"
    (workspace / "operations.sqlite").unlink()
    (workspace / "archive.age").write_bytes(b"interrupted")
    with backup.backup_lock(directory):
        with pytest.raises(BlockingIOError), backup.backup_lock(directory):
            pytest.fail("Competing backup acquired the lock")
        backup.clean_interrupted_snapshots(directory)
    assert not workspace.exists()


@pytest.mark.skipif(
    os.name != "posix" or not shutil.which("age") or not shutil.which("age-keygen"),
    reason="Native age encryption acceptance",
)
def test_native_encrypted_archive_manual_restore_and_failed_encryption(state, tmp_path):
    store, auth, vault, config = state
    old_session = auth.login("dev", "private-fixture-password", "before-loss")
    user = auth.session(old_session)
    recovery_session = auth.new_session(user, verified=False, recovery=True)
    access = RecoveryAccess(auth)
    codes = access.generate(user)
    access.activate(user, codes["batch"], codes["codes"][0])
    auth.begin(user, "register")
    hosts, jobs = [], []
    for status in ("queued", "running"):
        host = store.register_host(user["id"], status, "production")
        store.observe(host["id"], "fixture", {}, ["diagnostics"])
        job = store.submit(
            user["id"], host["id"], "diagnostics", {}, "restore-" + status, None
        )
        if status == "running":
            assert store.claim(host["id"])["id"] == job["id"]
        hosts.append(host)
        jobs.append(job)
    with store.connect() as connection:
        connection.execute(
            "INSERT INTO maintenance_schedules VALUES(?,?,?,?,?,?,?,?,?)",
            (
                hosts[0]["id"],
                "fixture",
                user["id"],
                user["version"],
                "{}",
                store.clock(),
                store.clock(),
                "schedule-test",
                "fingerprint",
            ),
        )
        connection.execute(
            "INSERT INTO maintenance_runs VALUES(?,?,?,?,?,?,?,?,?,?)",
            (
                "run",
                hosts[0]["id"],
                "fixture",
                store.clock(),
                store.clock() + 600,
                "checking",
                "",
                jobs[0]["id"],
                None,
                store.clock(),
            ),
        )
    identity = tmp_path / "recovery.identity"
    subprocess.run(["age-keygen", "-o", str(identity)], check=True, capture_output=True)
    recipient = tmp_path / "recipient"
    recipient.write_bytes(subprocess.check_output(["age-keygen", "-y", str(identity)]))
    output = tmp_path / "backups"
    stop = threading.Event()

    def write_concurrently():
        while not stop.wait(0.01):
            vault.put("public_probes", "[]", "fixture")

    writer = threading.Thread(target=write_concurrently)
    writer.start()
    try:
        encrypted = backup.create_backup(Path(store.path), config, recipient, output)
    finally:
        stop.set()
        writer.join(timeout=10)
    assert not writer.is_alive()
    assert encrypted.stat().st_mode & 0o777 == 0o600
    assert b"private-" not in encrypted.read_bytes()
    archive = tmp_path / "manual-restore.tar.gz"
    with archive.open("wb") as destination:
        subprocess.run(
            ["age", "--decrypt", "--identity", str(identity), str(encrypted)],
            stdout=destination,
            stderr=subprocess.PIPE,
            check=True,
        )
    restored = tmp_path / "manual-restore"
    restored.mkdir(mode=0o700)
    with tarfile.open(archive) as contents:
        assert sorted(contents.getnames()) == [
            "operations.env",
            "operations.key",
            "operations.sqlite",
        ]
        for member in contents:
            assert member.isfile() and member.mode == 0o600
            (restored / member.name).write_bytes(contents.extractfile(member).read())
    # Exercise the documented manual restoration boundary, not an automated
    # restore API: copy the known files, quarantine sessions/jobs, then sign in.
    recovered = Store(restored / "operations.sqlite")
    with recovered.connect() as connection:
        connection.execute("DELETE FROM sessions")
        connection.execute("DELETE FROM recovery_sessions")
        connection.execute("DELETE FROM challenges")
        connection.execute("UPDATE recovery_codes SET active=0")
        connection.execute("UPDATE hosts SET active=0")
        connection.execute(
            "UPDATE operations SET status='unknown' WHERE status IN ('queued','running')"
        )
        connection.execute("DELETE FROM maintenance_schedules")
        connection.execute(
            "UPDATE maintenance_runs SET phase='attention',reason='manual_management_restore' WHERE phase NOT IN ('succeeded','skipped','attention')"
        )
    restored_auth = Auth(recovered, "https://ops.example.test", "ops.example.test")
    for stale in (old_session, recovery_session):
        with pytest.raises(PermissionError):
            restored_auth.session(stale)
    with pytest.raises(PermissionError):
        RecoveryAccess(restored_auth).login("dev", codes["codes"][1], "after-loss")
    for host in hosts:
        with pytest.raises(PermissionError):
            recovered.authenticate_host(host["id"], host["token"])
        # The internal journal can still report an unknown receipt for inspection;
        # authentication blocks the old executor before it can poll that journal.
        assert recovered.claim(host["id"])["status"] == "unknown"
    with recovered.connect() as connection:
        assert [
            row[0]
            for row in connection.execute("SELECT status FROM operations ORDER BY id")
        ] == ["unknown", "unknown"]
        assert not connection.execute("SELECT 1 FROM challenges").fetchone()
        assert not connection.execute("SELECT 1 FROM maintenance_schedules").fetchone()
        assert connection.execute(
            "SELECT phase,reason FROM maintenance_runs"
        ).fetchone()[:] == ("attention", "manual_management_restore")
    token = restored_auth.login("dev", "private-fixture-password", "local-rehearsal")
    assert restored_auth.session(token)["name"] == "dev"
    assert Vault(recovered).get("outage_webhook") == "private-webhook-canary"
    retained = sorted(output.iterdir())
    with pytest.raises(ValueError):
        backup.create_backup(
            Path(store.path), config, recipient, output, age="/bin/false"
        )
    assert sorted(output.iterdir()) == retained
    assert not list(output.glob(".snapshot-*"))
    health = backup.backup_health(store.path, store.clock())
    assert health["issues"] == ["management_backup_failed"]
    assert health["last_success_at"]


def test_retention_keeps_new_archive_even_when_names_and_clocks_sort_earlier(tmp_path):
    current = tmp_path / ("operations-20260101T000000Z-" + "0" * 32 + ".tar.gz.age")
    current.write_text("new completed backup")
    for number in range(1, 16):
        archive = tmp_path / (
            "operations-20260101T000000Z-" + f"{number:032x}" + ".tar.gz.age"
        )
        archive.write_text("previous backup")
        os.utime(archive, (100 + number, 100 + number))
    os.utime(current, (1, 1))
    unrelated = tmp_path / "keep-me.tar.gz.age"
    unrelated.write_text("unrelated")
    backup.retain_archives(tmp_path, current)
    assert current.read_text() == "new completed backup"
    assert unrelated.read_text() == "unrelated"
    assert len(list(tmp_path.iterdir())) == 15


def test_backup_monitor_rejects_missing_corrupt_future_and_stale_receipts(tmp_path):
    database = tmp_path / "operations.sqlite"
    receipt = database.with_suffix(".backup.json")
    assert backup.backup_health(database, 200000)["issues"] == [
        "management_backup_unavailable"
    ]
    for value in (
        [],
        {"private-canary": "private"},
        {
            "format": 1,
            "status": "succeeded",
            "attempted_at": 300000,
            "last_success_at": 300000,
        },
    ):
        receipt.write_text(json.dumps(value))
        health = backup.backup_health(database, 200000)
        assert health["issues"] == ["management_backup_unavailable"]
        assert "private" not in json.dumps(health)
    receipt.write_text(
        json.dumps(
            {
                "format": 1,
                "status": "succeeded",
                "attempted_at": 100,
                "last_success_at": 100,
            }
        )
    )
    assert backup.backup_health(database, 200000)["issues"] == [
        "management_backup_stale"
    ]
    assert backup.backup_health(database, 200)["issues"] == []
