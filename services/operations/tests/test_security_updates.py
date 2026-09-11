import json
from contextlib import contextmanager
from types import SimpleNamespace

import pytest
from vidi_ops import security_updates
from vidi_ops.contracts import validate
from vidi_ops.store import Store


def report():
    return {
        "format": 1,
        "available": True,
        "observed_at": 1000.0,
        "distribution": "Ubuntu 24.04",
        "count": 1,
        "held_count": 2,
        "fingerprint": "a" * 64,
        "reboot_required": False,
        "index_freshness": "fresh",
        "index_refreshed_at": 999.0,
        "packages": [
            {
                "name": "libsecret-1-0",
                "installed": "1.0",
                "candidate": "1.1",
                "sha256": "b" * 64,
                "security": True,
            }
        ],
    }


def test_native_package_results_have_strict_positive_schema():
    value = report()
    assert security_updates.Report.validate_python(value).count == 1
    for changes in [
        {"count": 2},
        {"repository_url": "https://user:secret@example.test"},
        {"index_refreshed_at": None},
        {"index_refreshed_at": 1001.0},
    ]:
        with pytest.raises(ValueError):
            security_updates.Report.validate_python({**value, **changes})
    value["packages"][0]["candidate"] = "https://user:password@example.test"
    with pytest.raises(ValueError):
        security_updates.Report.validate_python(value)


def test_index_refresh_is_fixed_metadata_operation_under_shared_host_lock(tmp_path):
    locked = []

    @contextmanager
    def lock():
        locked.append(True)
        try:
            yield 10
        finally:
            locked.pop()

    def run(command, **options):
        assert command[0] == "/usr/bin/python3"
        assert command[-2:] == ["--state", str(tmp_path / "security-index.json")]
        assert options["stdout_only"] is True
        assert bool(locked) == (command[2] == "refresh")
        return 0, json.dumps(report())

    adapter = SimpleNamespace(
        state=tmp_path, runner=SimpleNamespace(run=run), lock=lock
    )
    assert security_updates.execute(adapter)["data"] == report()
    assert security_updates.execute(adapter, refresh=True)["data"] == report()
    for action in ["security_updates", "refresh_security_updates"]:
        assert validate(action, {}, "production") == {}
        with pytest.raises(ValueError):
            validate(action, {"package": "arbitrary"}, "production")
        with pytest.raises(ValueError):
            validate(action, {}, "verifier")


def test_package_projection_keeps_valid_names_and_rejects_private_fields_at_manager(
    tmp_path,
):
    store = Store(tmp_path / "ops.sqlite", clock=lambda: 1000.0)
    host = store.register_host("dev", "Production", "production")["id"]
    store.observe(host, "rev", {}, ["security_updates"])
    store.submit("dev", host, "security_updates", {}, "request-1", "rev")
    operation = store.claim(host)
    value = report()
    with pytest.raises(ValueError):
        store.complete(
            host,
            operation["id"],
            operation["receipt"],
            "succeeded",
            {"data": {**value, "private": "password"}},
        )
    store.complete(
        host,
        operation["id"],
        operation["receipt"],
        "succeeded",
        {"data": value, "output": "private repository information"},
    )
    result = store.operations()[0]["result"]
    assert result == {"exit_code": 0, "data": value}
    assert result["data"]["packages"][0]["name"] == "libsecret-1-0"


def test_native_failure_never_returns_raw_helper_output(tmp_path):
    adapter = SimpleNamespace(
        state=tmp_path,
        runner=SimpleNamespace(
            run=lambda *a, **kw: (1, "https://user:password@example.test")
        ),
    )
    with pytest.raises(ValueError, match="inspection is unavailable"):
        security_updates.execute(adapter)


def test_update_admission_requires_latest_fresh_review_and_public_checks(tmp_path):
    clock = [1000.0]
    store = Store(tmp_path / "store.sqlite", clock=lambda: clock[0])
    host = store.register_host("dev", "Production", "production")["id"]
    actions = ["security_updates", "refresh_security_updates", "apply_security_updates"]
    store.observe(
        host,
        "rev",
        {"host_maintenance": {"supported": True, "update_coordination": "ready"}},
        actions,
    )
    arguments = {"maintenance_id": "a" * 32, "package_fingerprint": "a" * 64}
    probes = [{"name": "Health", "url": "https://panel.example.test/healthz"}]

    def submit(args=arguments, checks=probes):
        return store.submit(
            "dev",
            host,
            "apply_security_updates",
            args,
            "install-1",
            "rev",
            public_checks=checks,
        )

    with pytest.raises(ValueError, match="Inspect security"):
        submit()
    store.submit("dev", host, "security_updates", {}, "inspect-1", "rev")
    inspection = store.claim(host)
    store.complete(
        host, inspection["id"], inspection["receipt"], "succeeded", {"data": report()}
    )
    with pytest.raises(ValueError, match="fresh package"):
        submit({**arguments, "package_fingerprint": "b" * 64})
    with pytest.raises(ValueError, match="public health"):
        submit(checks=[])
    clock[0] += 121
    store.observe(
        host,
        "rev",
        {"host_maintenance": {"supported": True, "update_coordination": "ready"}},
        actions,
    )
    with pytest.raises(ValueError, match="fresh package"):
        submit()
    store.submit("dev", host, "refresh_security_updates", {}, "inspect-2", "rev")
    inspection = store.claim(host)
    store.complete(host, inspection["id"], inspection["receipt"], "failed", {})
    with pytest.raises(ValueError, match="Inspect security"):
        submit()


def test_security_update_success_requires_installed_packages_and_confirmed_reboot(
    tmp_path,
):
    store = Store(tmp_path / "store.sqlite", clock=lambda: 1000.0)
    host = store.register_host("dev", "Production", "production")["id"]
    store.observe(
        host,
        "rev",
        {"host_maintenance": {"supported": True, "update_coordination": "ready"}},
        ["security_updates", "apply_security_updates"],
    )
    store.submit("dev", host, "security_updates", {}, "inspect-1", "rev")
    inspection = store.claim(host)
    store.complete(
        host, inspection["id"], inspection["receipt"], "succeeded", {"data": report()}
    )
    store.submit(
        "dev",
        host,
        "apply_security_updates",
        {"maintenance_id": "a" * 32, "package_fingerprint": "a" * 64},
        "install-1",
        "rev",
        public_checks=[{"name": "Health", "url": "https://panel.example.test/healthz"}],
    )
    operation = store.claim(host)
    data = {
        "id": "a" * 32,
        "release": "v1.4.2",
        "stage": "ready",
        "updated": 1000.0,
        "local_completed_at": 1000.0,
        "kind": "security_updates",
        "package_count": 1,
        "package_stage": "installed",
        "reboot_confirmed": True,
    }
    for invalid in [
        {"reboot_confirmed": False},
        {"package_stage": "prepared"},
        {"kind": "reboot"},
    ]:
        with pytest.raises(ValueError, match="matching local"):
            store.complete(
                host,
                operation["id"],
                operation["receipt"],
                "succeeded",
                {"data": {"maintenance": {**data, **invalid}}},
            )
    store.complete(
        host,
        operation["id"],
        operation["receipt"],
        "succeeded",
        {"data": {"maintenance": data}},
    )
    latest = next(row for row in store.operations() if row["id"] == operation["id"])
    assert latest["status"] == "running"
    assert latest["result"]["public_checks"]["status"] == "waiting"
