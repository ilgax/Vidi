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


def test_logs_redact_credentials_and_enrollment_capabilities():
    result = redact(
        "password=hunter2\nAuthorization: Bearer abc\nGET /api/mdm/profile/abc-secret\nhealthy"
    )
    assert "hunter2" not in result and "abc" not in result
    assert "healthy" in result
