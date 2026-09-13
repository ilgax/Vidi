import json

import httpx
import pytest
from vidi_ops.contracts import SERVICES, canonical, redact, sanitize
from vidi_ops.monitor import Monitor, validate_probes
from vidi_ops.observations import clean_observation
from vidi_ops.store import Store
from vidi_ops.vault import Vault


def test_independent_outage_notifications_recover_without_repeating(tmp_path):
    clock = [100000.0]
    store = Store(tmp_path / "ops.sqlite", clock=lambda: clock[0])
    (tmp_path / "ops.backup.json").write_text(
        json.dumps(
            {
                "format": 1,
                "status": "succeeded",
                "attempted_at": clock[0],
                "last_success_at": clock[0],
            }
        )
    )
    vault = Vault(store)
    vault.put(
        "public_probes",
        json.dumps(
            [{"name": "Production", "url": "https://panel.example.test/api/health"}]
        ),
        "dev",
    )
    vault.put("outage_webhook", "https://notify.example.test/private-route", "dev")
    status, sent = [503], []

    def handler(request):
        if request.method == "POST":
            sent.append(json.loads(request.content))
            return httpx.Response(204)
        return httpx.Response(status[0])

    monitor = Monitor(
        store,
        vault,
        httpx.Client(transport=httpx.MockTransport(handler)),
        resolve=False,
    )
    monitor.once()
    assert monitor.status()[0]["status"] == "attention" and not sent
    clock[0] += 61
    monitor.once()
    assert len(sent) == 1
    for _ in range(3):
        clock[0] += 300
        monitor.once()
    assert len(sent) == 1
    status[0] = 200
    monitor.once()
    clock[0] += 301
    monitor.once()
    assert [event["status"] for event in sent] == ["attention", "healthy"]
    assert "private-route" not in canonical(vault.metadata())
    assert b"private-route" not in (tmp_path / "ops.sqlite").read_bytes()
    monitor.close()


def test_observation_schema_and_nested_redaction_do_not_leak_credentials():
    with pytest.raises(ValueError):
        clean_observation({"password": "private"})
    result = sanitize(
        {
            "data": {
                "nested": [
                    {"api_secret": "private"},
                    {"output": "Authorization: Bearer private"},
                ]
            }
        }
    )
    assert "private" not in canonical(result)
    result = redact(
        "-----BEGIN PRIVATE KEY-----\nYWJjZGVm\n-----END PRIVATE KEY-----\nworking"
    )
    assert "YWJjZGVm" not in result and "working" in result
    for probes in (
        [{"name": "P", "url": "http://localhost"}],
        [{"name": "P", "url": "https://example.test/health?token=private"}],
    ):
        with pytest.raises(ValueError):
            validate_probes(probes)


def test_management_backup_notifications_preserve_last_success_and_debounce(tmp_path):
    clock, sent = [200000.0], []
    store = Store(tmp_path / "ops.sqlite", clock=lambda: clock[0])
    vault = Vault(store)
    vault.put("outage_webhook", "https://notify.example.test/backup", "dev")

    def handler(request):
        sent.append(json.loads(request.content))
        return httpx.Response(204)

    monitor = Monitor(
        store,
        vault,
        httpx.Client(transport=httpx.MockTransport(handler)),
        resolve=False,
    )
    try:
        monitor.once()
        assert not sent
        clock[0] += 61
        monitor.once()
        assert sent[0]["details"]["issues"] == ["management_backup_unavailable"]
        for _ in range(2):
            clock[0] += 300
            monitor.once()
        assert len(sent) == 1
        (tmp_path / "ops.backup.json").write_text(
            json.dumps(
                {
                    "format": 1,
                    "status": "succeeded",
                    "attempted_at": clock[0],
                    "last_success_at": clock[0],
                    "private-field": "must-not-export",
                }
            )
        )
        monitor.once()
        clock[0] += 301
        monitor.once()
        assert [event["status"] for event in sent] == ["attention", "healthy"]
        assert sent[-1]["details"]["last_success_at"] == clock[0] - 301
        assert "must-not-export" not in json.dumps(sent)
    finally:
        monitor.close()


@pytest.mark.parametrize(
    ("state", "health", "issue"),
    [
        ("running", None, "service_observation_unavailable"),
        ("running", "", "service_observation_unavailable"),
        ("running", "starting", "service_observation_unavailable"),
        ("running", "unknown", "service_observation_unavailable"),
        (None, "healthy", "service_observation_unavailable"),
        ("", "healthy", "service_observation_unavailable"),
        ("running", "unhealthy", "service_failed"),
        ("exited", None, "service_failed"),
    ],
)
def test_host_needs_positive_service_health_before_reporting_recovery(
    tmp_path, state, health, issue
):
    clock = [100000.0]
    store = Store(tmp_path / "ops.sqlite", clock=lambda: clock[0])
    host = store.register_host("dev", "Production", "production")
    monitor = Monitor(store, Vault(store))
    observation = {
        "executor_version": "1",
        "observed_at": clock[0],
        "disk": {"total": 100, "free": 50, "used": 50},
        "service_probe": "ok",
        "services": [
            {"Service": name, "State": "running", "Health": "healthy"}
            for name in SERVICES
        ],
    }
    observation["services"][0].update(State=state, Health=health)
    store.observe(host["id"], "revision", clean_observation(observation), [])
    monitor.once()
    failed = monitor.status()[0]
    assert failed["status"] == "attention"
    assert failed["details"]["issues"] == [issue + ":" + SERVICES[0]]

    clock[0] += 31
    observation["observed_at"] = clock[0]
    observation["services"][0].update(State="running", Health="healthy")
    store.observe(host["id"], "revision", clean_observation(observation), [])
    monitor.once()
    assert monitor.status()[0]["status"] == "healthy"
    assert not monitor.status()[0]["details"]["issues"]
    monitor.close()


def test_timer_drift_and_failed_job_remain_attention_after_schedule_repair(tmp_path):
    store = Store(tmp_path / "ops.sqlite", clock=lambda: 100000.0)
    host = store.register_host("dev", "Production", "production")
    monitor = Monitor(store, Vault(store))
    timer = {
        "name": "vidi-backup.timer",
        "available": True,
        "status": "ActiveState=active\nUnitFileState=enabled",
        "ready": False,
        "revision": "a" * 64,
        "repairable": True,
        "service_state": "failed",
    }
    observation = {
        "executor_version": "1",
        "observed_at": 100000.0,
        "disk": {"total": 100, "free": 50, "used": 50},
        "service_probe": "ok",
        "services": [
            {"Service": name, "State": "running", "Health": "healthy"}
            for name in SERVICES
        ],
        "timers": [timer],
    }
    store.observe(host["id"], "revision", clean_observation(observation), [])
    assert store.hosts()[0]["observation"]["timers"][0]["revision"] == "a" * 64
    monitor.once()
    assert monitor.status()[0]["details"]["issues"] == [
        "timer_configuration_drift:vidi-backup.timer",
        "timer_job_failed:vidi-backup.timer",
    ]
    timer["ready"] = True
    store.observe(host["id"], "revision", clean_observation(observation), [])
    monitor.once()
    assert monitor.status()[0]["details"]["issues"] == [
        "timer_job_failed:vidi-backup.timer"
    ]
    timer["service_state"] = "inactive"
    store.observe(host["id"], "revision", clean_observation(observation), [])
    monitor.once()
    assert monitor.status()[0]["status"] == "healthy"
    monitor.close()


def test_samples_retain_hourly_minimum_and_purge_detailed_history(tmp_path):
    clock = [100000.0]
    store = Store(tmp_path / "ops.sqlite", clock=lambda: clock[0])
    host = store.register_host("dev", "P", "production")
    store.observe(
        host["id"],
        "1",
        {"observed_at": clock[0], "disk": {"total": 100, "free": 50, "used": 50}},
        [],
    )
    clock[0] += 31
    store.observe(
        host["id"],
        "2",
        {"observed_at": clock[0], "disk": {"total": 100, "free": 10, "used": 90}},
        [],
    )
    assert store.samples(host["id"], True)[0]["disk"]["free"] == 10
    assert len(store.samples(host["id"])) == 2
    clock[0] += 86401
    store.maintain()
    assert not store.samples(host["id"])
    assert store.samples(host["id"], True)


def test_resource_history_uses_measurement_time_and_does_not_refresh_old_samples(
    tmp_path,
):
    clock = [100800.0]
    store = Store(tmp_path / "ops.sqlite", clock=lambda: clock[0])
    host = store.register_host("dev", "Production", "production")
    observed = clock[0] - 31
    observation = {
        "observed_at": observed,
        "disk": {"total": 100, "free": 50, "used": 50},
    }
    store.observe(host["id"], "revision", observation, [])
    original = store.samples(host["id"])
    assert original == [{"at": int(observed // 30) * 30, **observation}]
    assert store.samples(host["id"], True)[0]["at"] == int(observed // 3600) * 3600

    # A delayed retry and an older measurement in the same bucket cannot replace it.
    clock[0] += 30
    store.observe(host["id"], "revision", observation, [])
    store.observe(
        host["id"], "revision", {**observation, "observed_at": observed - 1}, []
    )
    assert store.samples(host["id"]) == original

    for timestamp in (observed - 121, clock[0] + 1, None, True):
        store.observe(
            host["id"], "revision", {**observation, "observed_at": timestamp}, []
        )
    assert store.samples(host["id"]) == original
    assert len(store.samples(host["id"], True)) == 1
    assert store.hosts()[0][
        "online"
    ]  # The heartbeat is independent of resource freshness.


def test_unknown_receipt_is_not_reported_as_failure_after_recovery(tmp_path):
    store = Store(tmp_path / "ops.sqlite")
    host = store.register_host("dev", "P", "production")
    store.observe(host["id"], "revision", {}, ["reconcile"])
    first = store.submit(
        "dev", host["id"], "reconcile", {}, "request-first", "revision"
    )
    claimed = store.claim(host["id"])
    store.complete(
        host["id"],
        first["id"],
        claimed["receipt"],
        "unknown",
        {"message": "Lost receipt"},
    )
    second = store.submit(
        "dev", host["id"], "reconcile", {}, "request-second", "revision"
    )
    claimed_second = store.claim(host["id"])
    assert claimed_second["id"] == second["id"]
    store.complete(
        host["id"],
        second["id"],
        claimed_second["receipt"],
        "succeeded",
        {"exit_code": 0},
    )
    original = next(op for op in store.operations() if op["id"] == first["id"])
    assert original["status"] == "resolved_unknown"
    assert original["result"]["message"] == "Lost receipt"
    assert original["result"]["recovery_operation"] == second["id"]
    store.complete(host["id"], first["id"], claimed["receipt"], "running", {})
    assert store.claim(host["id"]) is None


@pytest.mark.parametrize(
    "invalid",
    [
        {"disk": {"total": 10, "free": 10, "used": 5}},
        {"memory": {"MemTotal": 10, "MemAvailable": 11, "SwapTotal": 0, "SwapFree": 0}},
        {"inodes": {"total": 10, "free": 11}},
        {"load": [-1.0, 0.0, 0.0]},
        {"services": [{"Service": "admin", "State": "running"}] * 6},
    ],
)
def test_invalid_resource_data_cannot_be_reported_as_healthy(invalid):
    with pytest.raises(ValueError):
        clean_observation(
            {
                "executor_version": "1",
                "observed_at": 1000000.0,
                "disk": {"total": 100, "free": 10, "used": 90},
                **invalid,
            }
        )
