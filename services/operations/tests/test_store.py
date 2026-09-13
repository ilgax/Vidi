from concurrent.futures import ThreadPoolExecutor

import pytest
from vidi_ops.contracts import redact, validate
from vidi_ops.store import Conflict, Store


@pytest.fixture
def setup(tmp_path):
    clock = [100000.0]
    store = Store(tmp_path / "ops.sqlite", clock=lambda: clock[0])
    host = store.register_host("dev", "Production", "production")
    store.observe(host["id"], "revision-1", {}, ["diagnostics", "reconcile"])
    return store, host, clock


def test_concurrent_requests_and_receipt_replay(setup):
    store, host, _ = setup

    def submit():
        return store.submit(
            "dev", host["id"], "diagnostics", {}, "same-request", "revision-1"
        )

    with ThreadPoolExecutor(max_workers=4) as pool:
        operations = list(pool.map(lambda _: submit(), range(4)))
    assert len({operation["id"] for operation in operations}) == 1
    claimed = store.claim(host["id"])
    assert store.claim(host["id"])["receipt"] == claimed["receipt"]
    with pytest.raises(PermissionError):
        store.complete(host["id"], claimed["id"], "wrong", "succeeded", {})
    store.complete(
        host["id"], claimed["id"], claimed["receipt"], "succeeded", {"exit_code": 0}
    )
    store.complete(host["id"], claimed["id"], claimed["receipt"], "running", {})
    assert store.operations()[0]["status"] == "succeeded"
    assert "receipt" not in store.operations()[0]
    assert store.claim(host["id"]) is None


def test_admission_rejects_stale_changed_and_conflicting_requests(setup):
    store, host, clock = setup
    with pytest.raises(Conflict, match="Host state changed"):
        store.submit("dev", host["id"], "reconcile", {}, "request-1", "old-revision")
    store.submit("dev", host["id"], "reconcile", {}, "request-1", "revision-1")
    with pytest.raises(Conflict, match="Idempotency"):
        store.submit("dev", host["id"], "diagnostics", {}, "request-1", "revision-1")
    with pytest.raises(Conflict, match="unfinished"):
        store.submit("dev", host["id"], "diagnostics", {}, "request-2", "revision-1")
    clock[0] += 100
    assert not store.hosts()[0]["online"]
    with pytest.raises(Conflict, match="stale"):
        store.submit("dev", host["id"], "diagnostics", {}, "request-3", "revision-1")


def test_expired_request_never_runs_and_running_request_never_expires_into_retry(setup):
    store, host, clock = setup
    store.submit("dev", host["id"], "diagnostics", {}, "request-1", None)
    clock[0] += 301
    assert store.claim(host["id"]) is None
    assert store.operations()[0]["status"] == "failed"
    store.observe(host["id"], "revision-1", {}, ["diagnostics"])
    store.submit("dev", host["id"], "diagnostics", {}, "request-2", None)
    claimed = store.claim(host["id"])
    clock[0] += 301
    assert store.operations()[0]["status"] == "unknown"
    assert store.claim(host["id"])["id"] == claimed["id"]
    with pytest.raises(Conflict):
        store.cancel("dev", claimed["id"])


def test_host_identity_and_local_allowlist(setup):
    store, host, _ = setup
    assert store.authenticate_host(host["id"], host["token"])["name"] == "Production"
    with pytest.raises(PermissionError):
        store.authenticate_host(host["id"], "other-host-token")
    for action, arguments in [
        ("shell", {}),
        ("logs", {"service": "../../etc/shadow"}),
        ("logs", {"service": "core", "lines": True}),
        ("backup", {"command": "rm"}),
    ]:
        with pytest.raises(ValueError):
            validate(action, arguments, "production")
    with pytest.raises(ValueError):
        validate("runner_maintenance", {}, "production")


def test_excluded_controls_cannot_be_admitted_from_stale_clients(setup):
    store, host, _ = setup
    with pytest.raises(ValueError, match="role"):
        store.register_host("dev", "Runner", "runner")
    for action, arguments in [
        ("sync_certificates", {}),
        ("renew_certificates", {}),
        ("runner_maintenance", {}),
        ("repair_timer", {"timer": "vidi-runner-maintenance.timer"}),
    ]:
        with pytest.raises(ValueError):
            store.submit("dev", host["id"], action, arguments, action, "revision-1")
    assert store.operations() == []


def test_retiring_controls_cancels_only_unclaimed_operations(setup):
    store, host, clock = setup
    with store.connect() as connection:
        for status in ("queued", "running", "unknown"):
            connection.execute(
                "INSERT INTO operations(id,actor,host,action,arguments,fingerprint,request_key,status,created,expires,heartbeat,result) "
                "VALUES(?,?,?,?,?,?,?,?,?,?,?,?)",
                (
                    status,
                    "dev",
                    host["id"],
                    "renew_certificates",
                    "{}",
                    status,
                    status,
                    status,
                    clock[0],
                    clock[0] + 300,
                    clock[0],
                    "{}",
                ),
            )
    store.maintain()
    outcomes = {row["id"]: row["status"] for row in store.operations()}
    assert outcomes == {
        "queued": "cancelled",
        "running": "running",
        "unknown": "unknown",
    }


def test_logs_redact_credentials_and_enrollment_capabilities():
    result = redact(
        "password=hunter2\nAuthorization: Bearer abc\nGET /api/mdm/profile/abc-secret\nhealthy"
    )
    assert "hunter2" not in result and "abc" not in result
    assert "healthy" in result


def test_withdrawal_tombstone_prevents_a_late_submit_and_preserves_host_receipts(setup):
    store, host, _ = setup
    args = ("dev", host["id"], "reconcile", {}, "withdraw-first", "revision-1")
    cancelled = store.withdraw(*args)
    assert cancelled["status"] == "cancelled"
    assert store.submit(*args)["id"] == cancelled["id"]
    assert store.claim(host["id"]) is None
    assert store.request_operation("other-operator", "withdraw-first") is None
    with pytest.raises(Conflict):
        store.withdraw(
            "dev", host["id"], "diagnostics", {}, "withdraw-first", "revision-1"
        )
    pending = ("dev", host["id"], "reconcile", {}, "submit-first", "revision-1")
    queued = store.submit(*pending)
    claimed = store.claim(host["id"])
    assert store.withdraw(*pending)["status"] == "running"
    store.complete(host["id"], queued["id"], claimed["receipt"], "unknown", {})
    assert store.withdraw(*pending)["status"] == "unknown"
    with store.connect() as connection:
        connection.execute("UPDATE hosts SET active=0 WHERE id=?", (host["id"],))
    with pytest.raises(PermissionError):
        store.authenticate_host(host["id"], host["token"])
    assert store.submit(*pending)["id"] == queued["id"]
    assert store.request_operation("dev", "submit-first")["status"] == "unknown"


def test_concurrent_withdraw_and_submit_cannot_reopen_admission(setup):
    store, host, _ = setup
    args = ("dev", host["id"], "diagnostics", {}, "racing-request", "revision-1")
    with ThreadPoolExecutor(max_workers=2) as pool:
        futures = [pool.submit(store.submit, *args), pool.submit(store.withdraw, *args)]
        results = [future.result() for future in futures]
    assert len({result["id"] for result in results}) == 1
    assert store.request_operation("dev", "racing-request")["status"] == "cancelled"
    assert store.claim(host["id"]) is None
