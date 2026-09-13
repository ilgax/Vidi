import json
import uuid
from concurrent.futures import ThreadPoolExecutor
from datetime import datetime

import pytest
from vidi_ops.contracts import SERVICES, canonical, digest
from vidi_ops.scheduling import Policy, Scheduler, next_window
from vidi_ops.store import Conflict, Store

PROBES = [{"name": "Application health", "url": "https://panel.example.test/healthz"}]
CAPABILITIES = ["refresh_security_updates", "apply_security_updates", "reboot_host"]


def stamp(value):
    return datetime.fromisoformat(value).timestamp()


@pytest.mark.parametrize(
    "zone,start,after,expected",
    [
        (
            "Europe/Istanbul",
            "03:00",
            "2026-09-12T22:00:00+00:00",
            "2026-09-13T00:00:00+00:00",
        ),
        (
            "America/New_York",
            "02:30",
            "2026-03-08T00:00:00+00:00",
            "2026-03-15T06:30:00+00:00",
        ),
        (
            "America/New_York",
            "01:30",
            "2026-11-01T00:00:00+00:00",
            "2026-11-01T05:30:00+00:00",
        ),
        (
            "America/New_York",
            "01:30",
            "2026-11-01T05:30:00+00:00",
            "2026-11-08T06:30:00+00:00",
        ),
    ],
)
def test_next_window_is_timezone_aware_skips_missing_times_and_never_repeats_fold(
    zone, start, after, expected
):
    policy = Policy(timezone=zone, start=start)
    assert next_window(policy, stamp(after)) == stamp(expected)


@pytest.mark.parametrize(
    "invalid",
    [
        {"timezone": "../../etc/passwd"},
        {"timezone": "Missing/Zone"},
        {"weekdays": []},
        {"weekdays": [0, 0]},
        {"weekdays": [True]},
        {"start": "25:00"},
        {"window_minutes": 1440},
        {"enabled": "true"},
    ],
)
def test_invalid_schedule_never_coerces_or_expands_approval(invalid):
    with pytest.raises(ValueError):
        Policy.model_validate(invalid)


@pytest.fixture
def setup(tmp_path):
    clock = [stamp("2026-09-12T23:00:00+00:00")]
    store = Store(tmp_path / "ops.sqlite", clock=lambda: clock[0])
    with store.connect() as connection:
        connection.execute(
            "INSERT INTO operators(id,name,password) VALUES('dev','dev','unused')"
        )
        connection.execute("INSERT INTO passkeys VALUES('key','dev','public',0,'test')")
        connection.execute(
            "INSERT INTO recovery_codes VALUES('dev','batch','hash',?,1,0)", (clock[0],)
        )
    host = store.register_host("dev", "Production", "production")["id"]
    scheduler = Scheduler(store, lambda: PROBES)
    user = {"id": "dev", "version": 0}
    value = (store, scheduler, host, clock, user)
    observe(value)
    return value


def observe(setup, **extra):
    store, _scheduler, host, clock, *_ = setup
    store.observe(
        host,
        "revision",
        {
            "observed_at": clock[0],
            "host_maintenance": {
                "supported": True,
                "scheduling_supported": True,
                "update_coordination": "ready",
                **extra,
            },
        },
        CAPABILITIES,
    )


def configure(setup, **changes):
    _store, scheduler, host, _clock, user = setup
    current = scheduler.view(host)
    policy = {
        **current["configuration"],
        "enabled": True,
        "timezone": "Europe/Istanbul",
        **changes,
    }
    return scheduler.configure(
        user, host, policy, current["revision"], str(uuid.uuid4())
    )


def due(setup):
    _store, scheduler, host, clock, _ = setup
    value = configure(setup)
    clock[0] = value["next_at"] + 5
    observe(setup)
    scheduler.once()
    return scheduler.view(host)["runs"][0]


def inspected(setup, *, count=1, reboot=False, age=0):
    store, _scheduler, host, clock, _ = setup
    operation = store.claim(host)
    assert operation["action"] == "refresh_security_updates"
    observed = clock[0] - age
    result = {
        "format": 1,
        "available": True,
        "observed_at": observed,
        "distribution": "Ubuntu 24.04",
        "packages": [
            {
                "name": "libc6",
                "installed": "1.0",
                "candidate": "1.1",
                "sha256": "a" * 64,
                "security": True,
            }
        ]
        if count
        else [],
        "count": count,
        "held_count": 0,
        "fingerprint": "b" * 64,
        "reboot_required": reboot,
        "index_freshness": "fresh",
        "index_refreshed_at": observed - 60,
    }
    store.complete(
        host, operation["id"], operation["receipt"], "succeeded", {"data": result}
    )
    return operation


def test_enabling_during_window_waits_until_next_occurrence(setup):
    _store, _scheduler, _host, clock, _ = setup
    clock[0] = stamp("2026-09-13T00:05:00+00:00")
    observe(setup)
    assert configure(setup)["next_at"] == stamp("2026-09-20T00:00:00+00:00")


def test_lost_configuration_response_replays_and_concurrent_edits_conflict(setup):
    _store, scheduler, host, _clock, user = setup
    key = str(uuid.uuid4())
    policy = Policy(enabled=True).model_dump()
    value = scheduler.configure(user, host, policy, None, key)
    assert scheduler.configure(user, host, policy, None, key) == value
    with pytest.raises(Conflict):
        scheduler.configure(user, host, {**policy, "enabled": False}, None, key)
    with pytest.raises(Conflict):
        scheduler.configure(user, host, policy, None, str(uuid.uuid4()))


def test_window_refreshes_exact_plan_once_and_enqueues_bounded_maintenance(setup):
    store, scheduler, host, clock, _ = setup
    run = due(setup)
    assert run["phase"] == "checking"
    inspection = inspected(setup)
    scheduler.once()
    result = scheduler.view(host)["runs"][0]
    assert result["phase"] == "maintaining"
    operation = store.claim(host)
    arguments = json.loads(operation["arguments"])
    assert operation["action"] == "apply_security_updates"
    assert arguments == {
        "maintenance_id": run["id"].replace("-", ""),
        "package_fingerprint": "b" * 64,
        "window": {"opens": run["opens"], "closes": run["closes"]},
    }
    for _ in range(3):
        scheduler.once()
    assert len(store.operations()) == 2
    assert result["inspection"] == inspection["id"]
    assert store.claim(host)["id"] == operation["id"]
    clock[0] += 86400
    scheduler.once()
    assert scheduler.view(host)["runs"][0]["phase"] == "maintaining"


@pytest.mark.parametrize("reboot", [False, True])
def test_empty_plan_only_reboots_when_native_evidence_requires_it(setup, reboot):
    store, scheduler, host, _clock, _ = setup
    due(setup)
    inspected(setup, count=0, reboot=reboot)
    scheduler.once()
    run = scheduler.view(host)["runs"][0]
    if reboot:
        operation = store.claim(host)
        assert operation["action"] == "reboot_host"
        assert "window" in json.loads(operation["arguments"])
    else:
        assert run["phase"] == "succeeded" and run["reason"] == "no_updates"
        assert store.claim(host) is None


@pytest.mark.parametrize(
    "when", ["inspection_queued", "maintenance_queued", "maintenance_running"]
)
def test_pausing_cancels_only_unclaimed_work(setup, when):
    store, scheduler, host, _clock, _ = setup
    due(setup)
    if when != "inspection_queued":
        inspected(setup)
        scheduler.once()
    operation = store.claim(host) if when == "maintenance_running" else None
    configure(setup, enabled=False)
    scheduler.once()
    if operation:
        assert store.claim(host)["id"] == operation["id"]
        assert scheduler.view(host)["runs"][0]["phase"] == "maintaining"
    else:
        assert store.claim(host) is None
        assert scheduler.view(host)["runs"][0]["phase"] == "skipped"


@pytest.mark.parametrize("change", ["version", "codes", "passkeys", "disabled"])
def test_revoked_approval_is_rechecked_atomically_at_claim(setup, change):
    store, scheduler, host, _clock, _ = setup
    due(setup)
    with store.connect() as connection:
        if change == "version":
            connection.execute("UPDATE operators SET version=version+1")
        elif change == "codes":
            connection.execute("UPDATE recovery_codes SET used=1")
        elif change == "passkeys":
            connection.execute("DELETE FROM passkeys")
        else:
            connection.execute("UPDATE operators SET active=0")
    assert store.claim(host) is None
    scheduler.once()
    assert scheduler.view(host)["runs"][0]["phase"] == "skipped"


def test_manager_outage_skips_missed_window_without_late_installation(setup):
    store, scheduler, host, clock, _ = setup
    value = configure(setup)
    clock[0] = value["next_at"] + 7200
    observe(setup)
    scheduler.once()
    run = scheduler.view(host)["runs"][0]
    assert run["phase"] == "skipped" and run["reason"] == "missed_window"
    assert not store.operations()
    assert scheduler.view(host)["next_at"] > clock[0]


def test_clock_reversal_and_concurrent_ticks_do_not_duplicate_window(setup):
    store, scheduler, host, clock, _ = setup
    value = configure(setup)
    clock[0] = value["next_at"] + 5
    observe(setup)
    with ThreadPoolExecutor(max_workers=4) as pool:
        list(pool.map(lambda _: scheduler.once(), range(4)))
    assert len(scheduler.view(host)["runs"]) == 1 and len(store.operations()) == 1
    clock[0] -= 20
    assert store.claim(host) is None
    clock[0] += 30
    scheduler.once()
    assert len(scheduler.view(host)["runs"]) == 1 and len(store.operations()) == 1


def test_stale_inspection_does_not_admit_disruption(setup):
    store, scheduler, host, _clock, _ = setup
    due(setup)
    inspected(setup, age=130)
    scheduler.once()
    assert scheduler.view(host)["runs"][0]["reason"] == "inspection_stale"
    assert store.claim(host) is None


@pytest.mark.parametrize("public_healthy", [False, True])
def test_scheduled_completion_waits_for_independent_recovery_evidence(
    setup, public_healthy
):
    store, scheduler, host, clock, _ = setup
    run = due(setup)
    inspected(setup, count=0, reboot=True)
    scheduler.once()
    operation = store.claim(host)
    clock[0] += 10
    current = {
        "id": run["id"].replace("-", ""),
        "release": "v1.4.2",
        "stage": "ready",
        "reboot_confirmed": True,
        "local_completed_at": clock[0],
        "updated": clock[0],
    }
    result = {"exit_code": 0, "data": {"maintenance": current}}
    store.complete(host, operation["id"], operation["receipt"], "succeeded", result)
    scheduler.once()
    assert scheduler.view(host)["runs"][0]["phase"] == "maintaining"
    clock[0] += 5 if public_healthy else 601
    store.observe(
        host,
        "revision",
        {
            "observed_at": clock[0],
            "release": "v1.4.2",
            "releases": {"state": "idle"},
            "service_probe": "ok",
            "host_maintenance": {"current": current},
            "services": [
                {"Service": name, "State": "running", "Health": "healthy"}
                for name in SERVICES
            ],
        },
        CAPABILITIES,
    )
    if public_healthy:
        with store.connect() as connection:
            connection.execute(
                "INSERT INTO monitor_state(id,status,observed,changed,details) VALUES(?,?,?,?,?)",
                (
                    "probe:0",
                    "healthy",
                    clock[0],
                    clock[0],
                    canonical({"configuration": digest(PROBES[0])}),
                ),
            )
    store.complete(host, operation["id"], operation["receipt"], "succeeded", result)
    scheduler.once()
    final = scheduler.view(host)["runs"][0]
    assert final["phase"] == ("succeeded" if public_healthy else "attention")
    assert final["reason"] == ("completed" if public_healthy else "maintenance_failed")
