import json
import sqlite3

import httpx
import pytest
from vidi_ops.contracts import SERVICES, digest
from vidi_ops.monitor import Monitor
from vidi_ops.observations import clean_observation
from vidi_ops.store import Store
from vidi_ops.vault import Vault


@pytest.fixture
def delivery(tmp_path):
    clock, sent = [100000.0], []
    state = {"response": 204, "probe_status": 503, "on_send": None}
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
    vault.put("outage_webhook", "https://notify.example.test/events", "dev")

    def handler(request):
        if request.method == "POST":
            sent.append(json.loads(request.content))
            if state["on_send"]:
                state["on_send"]()
            return httpx.Response(state["response"])
        return httpx.Response(state["probe_status"])

    monitor = Monitor(
        store,
        vault,
        httpx.Client(transport=httpx.MockTransport(handler)),
        resolve=False,
    )
    yield clock, sent, state, store, vault, monitor
    monitor.close()


def test_new_executor_outage_notifies_after_an_existing_disk_warning(delivery):
    clock, sent, _, store, _, monitor = delivery
    host = store.register_host("dev", "Production", "production")

    def observe():
        store.observe(
            host["id"],
            "revision",
            clean_observation(
                {
                    "executor_version": "1",
                    "observed_at": clock[0],
                    "disk": {"total": 100, "free": 5, "used": 95},
                    "service_probe": "ok",
                    "services": [
                        {"Service": name, "State": "running", "Health": "healthy"}
                        for name in SERVICES
                    ],
                }
            ),
            [],
        )

    observe()
    monitor.once()
    clock[0] += 61
    observe()
    monitor.once()
    assert sent[0]["details"]["issues"] == ["disk_pressure"]
    clock[0] += 301  # Stop sending executor heartbeats.
    monitor.once()
    assert len(sent) == 1  # The new outage must also pass its debounce.
    clock[0] += 61
    monitor.once()
    assert [event["details"]["issues"] for event in sent] == [
        ["disk_pressure"],
        ["executor_heartbeat_missing"],
    ]
    clock[0] += 301
    monitor.once()
    assert len(sent) == 2


@pytest.mark.parametrize("replacement_status", [200, 503])
def test_replacement_probe_does_not_inherit_failure_or_recovery(
    delivery, replacement_status
):
    clock, sent, state, _, vault, monitor = delivery
    vault.put(
        "public_probes",
        json.dumps(
            [
                {"name": "Old application", "url": "https://old.example.test/health"},
            ]
        ),
        "dev",
    )
    monitor.once()
    clock[0] += 61
    monitor.once()
    assert len(sent) == 1
    vault.put(
        "public_probes",
        json.dumps(
            [
                {"name": "New application", "url": "https://new.example.test/health"},
            ]
        ),
        "dev",
    )
    state["probe_status"] = replacement_status
    monitor.once()
    assert len(sent) == 1
    clock[0] += 61
    monitor.once()
    if replacement_status == 503:
        assert [event["details"]["name"] for event in sent] == [
            "Old application",
            "New application",
        ]
    else:
        assert len(sent) == 1  # A different healthy endpoint is not a recovery.


def test_unchanged_issues_ignore_order_and_measurements_and_survive_restart(delivery):
    clock, sent, _, store, vault, monitor = delivery
    issues = ["disk_pressure", "timer_job_failed:vidi-backup.timer"]
    monitor.record("host:fixture", "attention", {"name": "Host", "issues": issues})
    clock[0] += 61
    monitor.notify()
    assert len(sent) == 1
    monitor.record(
        "host:fixture",
        "attention",
        {
            "name": "Renamed host",
            "issues": issues[::-1],
            "last_success_at": clock[0],
        },
    )
    restarted = Monitor(
        Store(store.path, clock=lambda: clock[0]), vault, monitor.client, resolve=False
    )
    clock[0] += 301
    restarted.notify()
    assert len(sent) == 1
    restarted.record("host:fixture", "healthy", {"name": "Host", "issues": []})
    clock[0] += 61
    restarted.notify()
    assert [event["status"] for event in sent] == ["attention", "healthy"]


def test_failed_delivery_retries_and_late_ack_only_covers_sent_issue(delivery):
    clock, sent, state, _, _, monitor = delivery
    monitor.record("host:fixture", "attention", {"issues": ["disk_pressure"]})
    clock[0] += 61
    state["response"] = 503
    monitor.notify()
    clock[0] += 61
    monitor.notify()
    assert len(sent) == 1
    clock[0] += 301
    state["response"] = 204
    state["on_send"] = lambda: monitor.record(
        "host:fixture", "attention", {"issues": ["executor_heartbeat_missing"]}
    )
    monitor.notify()
    assert len(sent) == 2
    state["on_send"] = None
    clock[0] += 301
    monitor.notify()
    assert len(sent) == 3
    assert sent[-1]["details"]["issues"] == ["executor_heartbeat_missing"]


def test_old_probe_ack_cannot_mark_its_replacement_as_notified(delivery):
    clock, sent, state, _, _, monitor = delivery
    monitor.record("probe:0", "attention", {"configuration": digest("old")})
    clock[0] += 61
    state["on_send"] = lambda: monitor.record(
        "probe:0", "healthy", {"configuration": digest("replacement")}
    )
    monitor.notify()
    assert monitor.status()[0]["notified_status"] is None
    state["on_send"] = None
    clock[0] += 301
    monitor.notify()
    assert len(sent) == 1


def test_existing_database_migration_preserves_history_and_reobserves_attention(
    tmp_path,
):
    path = tmp_path / "ops.sqlite"
    with sqlite3.connect(path) as connection:
        connection.execute(
            "CREATE TABLE monitor_state(id TEXT PRIMARY KEY,status TEXT NOT NULL,"
            "observed REAL NOT NULL,changed REAL NOT NULL,details TEXT NOT NULL,"
            "notified_status TEXT,notified REAL)"
        )
        connection.execute(
            "INSERT INTO monitor_state VALUES(?,?,?,?,?,?,?)",
            (
                "host:fixture",
                "attention",
                100000,
                100000,
                json.dumps({"issues": ["disk_pressure"]}),
                "attention",
                100061,
            ),
        )
    clock, sent = [100400.0], []
    store = Store(path, clock=lambda: clock[0])
    vault = Vault(store)
    vault.put("outage_webhook", "https://notify.example.test/events", "dev")

    def handler(request):
        sent.append(json.loads(request.content))
        return httpx.Response(204)

    with httpx.Client(transport=httpx.MockTransport(handler)) as client:
        monitor = Monitor(store, vault, client, resolve=False)
        original = monitor.status()[0]
        assert (
            original["notified_status"] == "attention"
            and original["notified"] == 100061
        )
        assert original["notified_fingerprint"] is None
        assert original["accepted_at"] is None
        assert original["notification_accepted"] is False
        monitor.notify()  # The old record cannot establish which issue was sent.
        assert len(sent) == 1
        clock[0] += 301
        Monitor(
            Store(path, clock=lambda: clock[0]), vault, client, resolve=False
        ).notify()
        assert len(sent) == 1


def test_failed_new_issue_preserves_acceptance_time_but_not_current_ack(delivery):
    clock, _, state, store, vault, monitor = delivery
    monitor.record("host:fixture", "attention", {"issues": ["disk_pressure"]})
    clock[0] += 61
    monitor.notify()
    accepted = monitor.status()[0]
    assert accepted["notification_accepted"] is True
    assert accepted["accepted_at"] == clock[0]
    clock[0] += 301
    monitor.record(
        "host:fixture", "attention", {"issues": ["executor_heartbeat_missing"]}
    )
    assert monitor.status()[0]["notification_accepted"] is False
    clock[0] += 61
    state["response"] = 503
    monitor.notify()
    failed = monitor.status()[0]
    assert failed["notified"] == clock[0]
    assert failed["accepted_at"] == accepted["accepted_at"]
    assert failed["notification_accepted"] is False
    restarted = Monitor(
        Store(store.path, clock=lambda: clock[0]), vault, monitor.client, resolve=False
    )
    assert restarted.status()[0]["notification_accepted"] is False
    clock[0] += 301
    state["response"] = 204
    restarted.notify()
    assert restarted.status()[0]["notification_accepted"] is True
    assert restarted.status()[0]["accepted_at"] == clock[0]
