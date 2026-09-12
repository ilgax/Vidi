import copy
from contextlib import nullcontext

import pytest
from vidi_ops.contracts import canonical, validate
from vidi_ops.database_policies import parse_snapshot
from vidi_ops.executor import Adapter
from vidi_ops.store import Store


def snapshot(now=1000.0):
    return {
        "format": 1,
        "available": True,
        "observed_at": now,
        "fingerprint": "a" * 32,
        "recovering": False,
        "table_supported": True,
        "compression_enabled": True,
        "compression_settings_match": True,
        "total_chunks": 3,
        "compressed_chunks": 1,
        "retention_eligible": 1,
        "compression_eligible": 1,
        "policies": [
            {
                "kind": kind,
                "days": days,
                "schedule_seconds": seconds,
                "current_days": float(days),
                "current_schedule_seconds": float(seconds),
                "job_id": job_id,
                "scheduled": True,
                "configuration_match": True,
                "job_supported": True,
                "job_state": "Scheduled",
                "last_run": "Failed",
                "last_started_at": 999.0,
                "last_success_at": 900.0,
                "next_start_at": 1001.0,
                "total_runs": 5,
                "total_failures": 2,
            }
            for kind, days, seconds, job_id in [
                ("compression", 7, 43200, 1000),
                ("retention", 30, 86400, 1001),
            ]
        ],
    }


@pytest.mark.parametrize(
    "args",
    [
        {"inspection_id": "a" * 32, "policy": "dns_logs;DROP TABLE users"},
        {"inspection_id": "../previous", "policy": "retention"},
        {"inspection_id": "a" * 32, "policy": "retention", "days": 1},
        {"inspection_id": "a" * 32, "policy": []},
    ],
)
def test_policy_admission_has_no_arbitrary_table_interval_or_query(args):
    with pytest.raises(ValueError):
        validate("repair_database_policy", args, "production")


def test_policy_repair_production_role_revision_and_deployment_locks(
    tmp_path, monkeypatch
):
    args = {"inspection_id": "a" * 32, "policy": "retention"}
    with pytest.raises(ValueError):
        validate("repair_database_policy", args, "verifier")
    adapter = Adapter(tmp_path, "production", tmp_path / "state")
    monkeypatch.setattr(adapter, "capabilities", lambda: ["repair_database_policy"])
    monkeypatch.setattr(adapter, "revision", lambda: "current")
    monkeypatch.setattr(adapter, "lock", lambda: nullcontext(0))
    with pytest.raises(ValueError, match="confirmation"):
        adapter.execute("repair_database_policy", args, "old")
    monkeypatch.setattr(
        "vidi_ops.executor.read_releases", lambda root: {"state": "recovery_required"}
    )
    with pytest.raises(ValueError, match="Recover the deployment"):
        adapter.execute("repair_database_policy", args, "current")


def test_policy_reports_reject_unbounded_or_unexpected_metadata():
    data = snapshot()
    parse_snapshot(canonical(data))
    for change in (
        lambda d: d.update(query="unexpected"),
        lambda d: d["policies"].pop(),
        lambda d: d["policies"][0].update(kind="custom"),
        lambda d: d["policies"][0].update(days=1),
        lambda d: d["policies"][0].update(last_run="private-error-message"),
    ):
        invalid = copy.deepcopy(data)
        change(invalid)
        with pytest.raises(ValueError):
            parse_snapshot(canonical(invalid))
    with pytest.raises(ValueError):
        parse_snapshot(" " * 16385)


def test_only_fresh_complete_policy_inspection_releases_unknown_policy_attempt(
    tmp_path,
):
    clock = [1000.0]
    store = Store(tmp_path / "store.sqlite", clock=lambda: clock[0])
    host = store.register_host("dev", "Production", "production")
    store.observe(host["id"], "revision", {}, ["database_policies"])
    for action in ("repair_database_policy", "reconcile"):
        with store.connect() as connection:
            connection.execute(
                "INSERT INTO operations(id,host,actor,action,arguments,fingerprint,request_key,expected_revision,status,created,expires,result) VALUES(?,?,?,?,?,?,?,?,?,?,?,?)",
                (
                    action,
                    host["id"],
                    "dev",
                    action,
                    "{}",
                    action,
                    action,
                    "revision",
                    "unknown",
                    999,
                    1300,
                    '{"message":"original outcome remains unknown"}',
                ),
            )

    def reviewed(now=1000.0, revision="revision"):
        data = snapshot(now)
        data.update(inspection_id="b" * 32, inspected_at=now, host_revision=revision)
        for policy in data["policies"]:
            policy.update(ready=True, can_repair=True)
        return data

    for data in (
        {"available": False},
        reviewed(800.0),
        reviewed(revision="old"),
        reviewed(),
    ):
        clock[0] += 1
        store.submit(
            "dev", host["id"], "database_policies", {}, "inspect-" + str(clock[0]), None
        )
        operation = store.claim(host["id"])
        store.complete(
            host["id"],
            operation["id"],
            operation["receipt"],
            "succeeded",
            {"data": data},
        )
        states = {row["action"]: row for row in store.operations()}
        assert states["reconcile"]["status"] == "unknown"
        fresh = (
            data.get("host_revision") == "revision"
            and data.get("observed_at") == 1000.0
        )
        assert states["repair_database_policy"]["status"] == (
            "resolved_unknown" if fresh else "unknown"
        )
        assert (
            states["repair_database_policy"]["result"]["message"]
            == "original outcome remains unknown"
        )
    # Application reconciliation says nothing about a database policy attempt.
    with store.connect() as connection:
        connection.execute(
            "UPDATE operations SET status='unknown' WHERE id='repair_database_policy'"
        )
    store.observe(host["id"], "revision", {}, ["database_policies", "reconcile"])
    store.submit("dev", host["id"], "reconcile", {}, "reconcile-fixture", "revision")
    operation = store.claim(host["id"])
    store.complete(host["id"], operation["id"], operation["receipt"], "succeeded", {})
    with store.connect() as connection:
        assert (
            connection.execute(
                "SELECT status FROM operations WHERE id='repair_database_policy'"
            ).fetchone()[0]
            == "unknown"
        )
