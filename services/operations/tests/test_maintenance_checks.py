import json

import pytest
from vidi_ops.contracts import SERVICES, canonical, digest
from vidi_ops.store import Store

IDENTITY = "a" * 32
PROBES = [{"name": "Application health", "url": "https://panel.example.test/healthz"}]
CAPABILITIES = [
    "restart_database",
    "reboot_host",
    "resume_host_maintenance",
    "host_maintenance",
    "reconcile",
    "security_updates",
    "apply_security_updates",
]


@pytest.fixture
def setup(tmp_path):
    clock = [100000.0]
    store = Store(tmp_path / "store.sqlite", clock=lambda: clock[0])
    host = store.register_host("dev", "Production", "production")["id"]
    store.observe(
        host,
        "rev",
        {"host_maintenance": {"supported": True, "update_coordination": "ready"}},
        CAPABILITIES,
    )
    return store, host, clock


def submit(setup, action="reboot_host", key="request-1", extra_arguments=None):
    store, host, _ = setup
    store.submit(
        "dev",
        host,
        action,
        {"maintenance_id": IDENTITY, **(extra_arguments or {})},
        key,
        "rev",
        public_checks=PROBES,
    )
    return store.claim(host)


@pytest.mark.parametrize("coordination", [None, "busy", "unavailable"])
def test_stale_capabilities_cannot_admit_uncoordinated_maintenance(setup, coordination):
    store, host, _ = setup
    store.observe(
        host,
        "rev",
        {"host_maintenance": {"supported": True, "update_coordination": coordination}},
        CAPABILITIES,
    )
    with pytest.raises(ValueError, match="update coordination"):
        submit(setup)
    assert store.claim(host) is None


def test_cleanup_attention_blocks_new_disruption_but_allows_recovery(setup):
    store, host, _ = setup
    store.observe(
        host,
        "rev",
        {
            "host_maintenance": {
                "supported": True,
                "update_coordination": "ready",
                "current": {
                    "id": IDENTITY,
                    "stage": "ready",
                    "package_cleanup": "unavailable",
                },
            }
        },
        CAPABILITIES,
    )
    with pytest.raises(ValueError, match="package cleanup"):
        submit(setup)
    assert store.claim(host) is None
    assert (
        submit(setup, "resume_host_maintenance", "recovery")["action"]
        == "resume_host_maintenance"
    )


def ready(
    setup, operation, *, rebooted=True, database_restart=False, security_updates=False
):
    store, host, _clock = setup
    result = {
        "exit_code": 0,
        "data": {
            "maintenance": {
                "id": IDENTITY,
                "release": "v1.4.2",
                "stage": "ready",
                "reboot_confirmed": rebooted,
                "kind": "database_restart"
                if database_restart
                else "security_updates"
                if security_updates
                else "reboot",
                "database_restart_confirmed": database_restart,
                "local_completed_at": 100005.0,
                "updated": 100005.0,
            }
        },
    }
    if security_updates:
        result["data"]["maintenance"].update(package_stage="installed", package_count=1)
    store.complete(host, operation["id"], operation["receipt"], "succeeded", result)
    return result


def probe(setup, *, healthy=True, changed=False):
    store, _, clock = setup
    with store.connect() as connection:
        connection.execute(
            "INSERT OR REPLACE INTO monitor_state(id,status,observed,changed,details) VALUES(?,?,?,?,?)",
            (
                "probe:0",
                "healthy" if healthy else "attention",
                clock[0],
                clock[0],
                canonical(
                    {"configuration": "different" if changed else digest(PROBES[0])}
                ),
            ),
        )


def observed(
    setup,
    *,
    state="running",
    health="healthy",
    database_restart=False,
    security_updates=False,
):
    store, host, clock = setup
    store.observe(
        host,
        "rev",
        {
            "observed_at": clock[0],
            "release": "v1.4.2",
            "releases": {"state": "idle"},
            "service_probe": "ok",
            "services": [
                {"Service": name, "State": state, "Health": health} for name in SERVICES
            ],
            "host_maintenance": {
                "current": {
                    "id": IDENTITY,
                    "stage": "ready",
                    "local_completed_at": 100005.0,
                    "kind": "database_restart"
                    if database_restart
                    else "security_updates"
                    if security_updates
                    else "reboot",
                    "database_restart_confirmed": database_restart,
                    **(
                        {"package_stage": "installed", "package_count": 1}
                        if security_updates
                        else {}
                    ),
                }
            },
        },
        CAPABILITIES,
    )


def test_reboot_needs_new_independent_public_and_host_evidence(setup):
    store, host, clock = setup
    operation = submit(setup)
    clock[0] += 10
    observed(setup)
    probe(setup)
    result = ready(setup, operation)
    assert store.operations()[0]["status"] == "running"
    assert store.operations()[0]["result"]["public_checks"]["status"] == "waiting"
    # An old green result is not proof of a reboot, even when the host says ready.
    clock[0] += 10
    observed(setup)
    ready(setup, operation)
    assert store.operations()[0]["status"] == "running"
    probe(setup, changed=True)
    ready(setup, operation)
    assert store.operations()[0]["status"] == "running"
    probe(setup, healthy=False)
    ready(setup, operation)
    assert store.operations()[0]["status"] == "running"
    probe(setup)
    ready(setup, operation)
    row = store.operations()[0]
    assert (
        row["status"] == "succeeded"
        and row["result"]["public_checks"]["status"] == "passed"
    )
    store.complete(host, operation["id"], operation["receipt"], "running", {})
    assert store.operations()[0] == row
    assert "public_checks" not in result  # The host cannot manufacture this field.


@pytest.mark.parametrize(
    "state,health", [("stopped", "healthy"), ("running", "unhealthy"), ("running", "")]
)
def test_container_running_is_not_healthy_return_to_service(setup, state, health):
    store, _, clock = setup
    operation = submit(setup)
    clock[0] += 10
    ready(setup, operation)
    clock[0] += 10
    observed(setup, state=state, health=health)
    probe(setup)
    ready(setup, operation)
    assert store.operations()[0]["status"] == "running"
    assert (
        store.operations()[0]["result"]["public_checks"]["local_services_healthy"]
        is False
    )


def test_missing_public_checks_time_out_without_claiming_success(setup):
    store, _, clock = setup
    operation = submit(setup)
    clock[0] += 10
    ready(setup, operation)
    clock[0] += 601
    observed(setup)
    ready(setup, operation)
    row = store.operations()[0]
    assert (
        row["status"] == "failed"
        and row["result"]["public_checks"]["status"] == "unverified"
    )
    assert row["result"]["data"]["maintenance"]["stage"] == "ready"
    probe(setup)
    ready(setup, operation)
    assert store.operations()[0] == row


def test_reboot_requires_probes_and_complete_matching_local_receipt(setup):
    store, host, clock = setup
    with pytest.raises(ValueError, match="public health checks"):
        store.submit(
            "dev", host, "reboot_host", {"maintenance_id": IDENTITY}, "no-checks", "rev"
        )
    with pytest.raises(ValueError, match="matching"):
        submit(setup, "resume_host_maintenance")
    operation = submit(setup)
    clock[0] += 10
    for result in ({}, {"data": None}, {"data": {"maintenance": {}}}):
        with pytest.raises(ValueError):
            store.complete(
                host, operation["id"], operation["receipt"], "succeeded", result
            )
    with pytest.raises(ValueError, match="matching local recovery"):
        ready(setup, operation, rebooted=False)
    assert store.operations()[0]["result"] == {}


@pytest.mark.parametrize(
    "action", ["reboot_host", "restart_database", "apply_security_updates"]
)
@pytest.mark.parametrize("windowed", [False, True])
def test_maintenance_recovery_resolves_only_its_own_uncertain_receipt(
    setup, action, windowed
):
    store, host, clock = setup
    extra = (
        {"window": {"opens": clock[0], "closes": clock[0] + 3600}} if windowed else {}
    )
    if action == "apply_security_updates":
        store.submit("dev", host, "security_updates", {}, "inspect-packages", None)
        inspection = store.claim(host)
        store.complete(
            host,
            inspection["id"],
            inspection["receipt"],
            "succeeded",
            {
                "exit_code": 0,
                "data": {
                    "format": 1,
                    "available": True,
                    "observed_at": clock[0],
                    "distribution": "Ubuntu 24.04",
                    "count": 1,
                    "held_count": 0,
                    "fingerprint": "b" * 64,
                    "reboot_required": True,
                    "index_freshness": "fresh",
                    "index_refreshed_at": clock[0],
                    "packages": [
                        {
                            "name": "package",
                            "installed": "1",
                            "candidate": "2",
                            "sha256": "c" * 64,
                            "security": True,
                        }
                    ],
                },
            },
        )
        extra["package_fingerprint"] = "b" * 64
    initial = submit(setup, action, extra_arguments=extra)
    store.complete(
        host,
        initial["id"],
        initial["receipt"],
        "unknown",
        {"message": "Executor interrupted"},
    )
    clock[0] += 130
    assert (
        next(row for row in store.operations() if row["id"] == initial["id"])["status"]
        == "unknown"
    )
    store.observe(
        host,
        "rev",
        {
            "host_maintenance": {
                "current": {"id": IDENTITY, "stage": "recovery_required"},
                "update_coordination": "ready",
            }
        },
        CAPABILITIES,
    )
    with pytest.raises(ValueError, match="current maintenance"):
        # Admission still rejects a new reboot after the old request is terminal.
        with store.connect() as connection:
            connection.execute(
                "UPDATE operations SET status='failed' WHERE id=?", (initial["id"],)
            )
        submit(setup, key="new-reboot")
    with store.connect() as connection:
        connection.execute(
            "UPDATE operations SET status='unknown' WHERE id=?", (initial["id"],)
        )
    recovery = submit(setup, "resume_host_maintenance", "recover-request")
    recovered_kind = {
        "database_restart": action == "restart_database",
        "security_updates": action == "apply_security_updates",
    }
    ready(setup, recovery, rebooted=False, **recovered_kind)
    clock[0] += 10
    observed(setup, **recovered_kind)
    probe(setup)
    ready(setup, recovery, rebooted=False, **recovered_kind)
    rows = {row["id"]: row for row in store.operations()}
    assert rows[recovery["id"]]["status"] == "succeeded"
    assert rows[initial["id"]]["status"] == "resolved_unknown"
    assert rows[initial["id"]]["result"]["recovery_operation"] == recovery["id"]
    # No unknown receipt remains to block the next explicitly reviewed action.
    store.observe(
        host,
        "rev",
        {"host_maintenance": {"update_coordination": "ready"}},
        CAPABILITIES,
    )
    assert submit(setup, key="after-recovery")["action"] == "reboot_host"


def test_maintenance_recovery_does_not_resolve_a_different_maintenance_id(setup):
    store, host, clock = setup
    initial = submit(setup, extra_arguments={"maintenance_id": "d" * 32})
    store.complete(host, initial["id"], initial["receipt"], "unknown", {})
    clock[0] += 10
    store.observe(
        host,
        "rev",
        {
            "host_maintenance": {
                "current": {"id": IDENTITY, "stage": "recovery_required"},
                "update_coordination": "ready",
            }
        },
        CAPABILITIES,
    )
    recovery = submit(setup, "resume_host_maintenance", "different-recovery")
    ready(setup, recovery, rebooted=False)
    clock[0] += 10
    observed(setup)
    probe(setup)
    ready(setup, recovery, rebooted=False)
    rows = {row["id"]: row for row in store.operations()}
    assert rows[recovery["id"]]["status"] == "succeeded"
    assert rows[initial["id"]]["status"] == "unknown"
    assert "recovery_operation" not in rows[initial["id"]]["result"]


def test_late_heartbeat_preserves_waiting_for_public_checks(setup):
    store, host, clock = setup
    operation = submit(setup)
    clock[0] += 10
    result = ready(setup, operation)
    before = store.operations()[0]["result"]
    store.complete(
        host,
        operation["id"],
        operation["receipt"],
        "running",
        {"message": "Host operation running"},
    )
    assert store.operations()[0]["result"] == before
    result["data"]["maintenance"]["local_completed_at"] += 1
    with pytest.raises(ValueError, match="changed"):
        store.complete(host, operation["id"], operation["receipt"], "succeeded", result)
    with store.connect() as connection:
        pinned = json.loads(
            connection.execute("SELECT probes FROM maintenance_checks").fetchone()[0]
        )
    assert pinned == [{"key": "probe:0", "configuration": digest(PROBES[0])}]


def test_database_restart_requires_its_process_and_fresh_public_evidence(setup):
    store, _host, clock = setup
    operation = submit(setup, "restart_database")
    with pytest.raises(ValueError, match="matching local recovery"):
        ready(setup, operation)
    ready(setup, operation, rebooted=False, database_restart=True)
    assert store.operations()[0]["status"] == "running"
    clock[0] += 10
    probe(setup)
    observed(setup)  # A healthy old reboot receipt is not database restart evidence.
    ready(setup, operation, rebooted=False, database_restart=True)
    assert store.operations()[0]["status"] == "running"
    observed(setup, database_restart=True)
    ready(setup, operation, rebooted=False, database_restart=True)
    assert store.operations()[0]["status"] == "succeeded"
    assert store.operations()[0]["result"]["public_checks"]["status"] == "passed"


def test_reconcile_does_not_resolve_uncertain_database_restart(setup):
    store, host, clock = setup
    operation = submit(setup, "restart_database")
    clock[0] += 130
    assert store.operations()[0]["status"] == "unknown"
    store.observe(host, "rev", {}, CAPABILITIES)
    store.submit("dev", host, "reconcile", {}, "reconcile-request", "rev")
    recovery = store.claim(host)
    store.complete(
        host, recovery["id"], recovery["receipt"], "succeeded", {"exit_code": 0}
    )
    rows = {row["id"]: row for row in store.operations()}
    assert rows[operation["id"]]["status"] == "unknown"


def test_relay_must_return_running_and_healthy_for_recovery(setup):
    store, _, clock = setup
    operation = submit(setup)
    clock[0] += 10
    ready(setup, operation)
    clock[0] += 10
    host = store.hosts()[0]["id"]

    def observe_relay(state, health):
        store.observe(
            host,
            "rev",
            {
                "observed_at": clock[0],
                "release": "v1.4.2",
                "releases": {"state": "idle"},
                "service_probe": "ok",
                "services": [
                    {"Service": name, "State": "running", "Health": "healthy"}
                    for name in SERVICES
                    if name != "relay"
                ]
                + [{"Service": "relay", "State": state, "Health": health}],
                "host_maintenance": {
                    "current": {
                        "id": IDENTITY,
                        "stage": "ready",
                        "local_completed_at": 100005.0,
                        "kind": "reboot",
                        "database_restart_confirmed": False,
                    }
                },
            },
            CAPABILITIES,
        )

    probe(setup)
    observe_relay("running", "unhealthy")
    ready(setup, operation)
    assert store.operations()[0]["status"] == "running"
    assert (
        store.operations()[0]["result"]["public_checks"]["local_services_healthy"]
        is False
    )
    observe_relay("exited", "healthy")
    ready(setup, operation)
    assert store.operations()[0]["status"] == "running"
    observe_relay("running", "healthy")
    ready(setup, operation)
    assert store.operations()[0]["status"] == "succeeded"
