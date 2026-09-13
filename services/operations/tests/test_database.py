from contextlib import nullcontext

import pytest
from vidi_ops import database
from vidi_ops.contracts import canonical, validate
from vidi_ops.executor import Adapter


def snapshot():
    return "\n".join(
        canonical({"kind": kind, "data": data})
        for kind, data in [
            (
                "summary",
                {
                    "observed_at": 1000.0,
                    "server_started_us": "900000000",
                    "max_connections": 100,
                    "reserved": 3,
                    "connections": 3,
                    "recovering": False,
                    "database_bytes": 10000,
                    "blocked": 1,
                    "idle_transactions": 1,
                    "truncated": False,
                },
            ),
            (
                "session",
                {
                    "pid": 123,
                    "database_oid": 12,
                    "application": "vidi-core",
                    "state": "active",
                    "backend_start_us": "901000000",
                    "query_start_us": "990000000",
                    "xact_start_us": "980000000",
                    "state_change_us": "990000000",
                    "transaction_age_seconds": 20.0,
                    "query_age_seconds": 10.0,
                    "wait_type": "Timeout",
                    "blocking_count": 1,
                    "blockers": [],
                },
            ),
        ]
    )


class FixtureRunner:
    def __init__(self):
        self.calls = []
        self.response = (0, snapshot())

    def run(self, command, **kwargs):
        self.calls.append(command)
        return self.response


@pytest.mark.parametrize(
    "changes",
    [
        {"inspection_id": "../etc", "target": "a" * 64},
        {"inspection_id": "a" * 32, "target": "a" * 64, "pid": 123},
        {"inspection_id": "a" * 32, "target": True},
        {"inspection_id": "a" * 32, "target": "1); select pg_terminate_backend(1)"},
    ],
)
def test_target_admission_rejects_arbitrary_backend_selection(changes):
    for action in ("cancel_database_query", "terminate_database_session"):
        with pytest.raises(ValueError):
            validate(action, changes, "production")


def test_inspection_freshness_host_revision_and_protected_session(tmp_path):
    runner = FixtureRunner()
    compose = lambda *args: list(args)
    data = database.inspect(
        runner, compose, tmp_path, "host-revision", clock=lambda: 1000
    )
    target = {
        "inspection_id": data["inspection_id"],
        "target": data["sessions"][0]["target"],
    }
    assert data["sessions"][0]["can_cancel"]
    for revision, now, args in [
        ("host-revision", 1061, target),
        ("host-revision", 999, target),
        ("changed-revision", 1001, target),
        ("host-revision", 1001, {**target, "target": "b" * 64}),
        ("host-revision", 1001, {**target, "inspection_id": "b" * 32}),
    ]:
        with pytest.raises(ValueError, match="inspect again"):
            database.recover(
                runner,
                compose,
                tmp_path,
                revision,
                "cancel_database_query",
                args,
                clock=lambda now=now: now,
            )
    assert len(runner.calls) == 1
    runner.response = (0, "t\n")
    result = database.recover(
        runner,
        compose,
        tmp_path,
        "host-revision",
        "cancel_database_query",
        target,
        clock=lambda: 1010,
    )
    assert (
        result["data"]["outcome"] == "signal_sent"
        and result["data"]["refresh_required"]
    )
    assert not result["outcome_unknown"]
    runner.response = (124, "private raw error")
    result = database.recover(
        runner,
        compose,
        tmp_path,
        "host-revision",
        "cancel_database_query",
        target,
        clock=lambda: 1011,
    )
    assert result["outcome_unknown"] and "private" not in canonical(result)
    data["sessions"][0]["can_cancel"] = False
    (tmp_path / "database-inspection.json").write_text(canonical(data))
    with pytest.raises(ValueError, match="inspect again"):
        database.recover(
            runner,
            compose,
            tmp_path,
            "host-revision",
            "cancel_database_query",
            target,
            clock=lambda: 1012,
        )
    assert len(runner.calls) == 3


def test_malformed_or_oversized_database_observation_fails_closed(tmp_path):
    runner = FixtureRunner()
    for output in [
        snapshot() + "\n" + snapshot(),
        snapshot().replace('"pid":123', '"pid":-1'),
        snapshot().replace(
            '"application":"vidi-core"', '"application":"private-value"'
        ),
        "x" * 131073,
    ]:
        runner.response = (0, output)
        with pytest.raises(ValueError):
            database.inspect(runner, lambda *args: list(args), tmp_path, "revision")
    assert not (tmp_path / "database-inspection.json").exists()


def test_executor_database_mutation_stops_at_revision_and_deployment_gates(
    tmp_path, monkeypatch
):
    adapter = Adapter(tmp_path, "production", tmp_path / "state", FixtureRunner())
    monkeypatch.setattr(adapter, "capabilities", lambda: ["cancel_database_query"])
    monkeypatch.setattr(adapter, "revision", lambda: "current")
    monkeypatch.setattr(adapter, "lock", lambda: nullcontext(0))
    arguments = {"inspection_id": "a" * 32, "target": "b" * 64}
    with pytest.raises(ValueError, match="confirmation"):
        adapter.execute("cancel_database_query", arguments, "old")
    for state in (
        "running",
        "interrupted",
        "recovery_required",
        "inconsistent",
        "unavailable",
    ):
        monkeypatch.setattr(
            "vidi_ops.executor.read_releases",
            lambda root, state=state: {"state": state},
        )
        with pytest.raises(ValueError, match="Recover the deployment"):
            adapter.execute("cancel_database_query", arguments, "current")
    assert adapter.runner.calls == []


def test_new_inspection_cannot_hide_unrelated_unknown_operations(tmp_path):
    from vidi_ops.store import Store

    clock = [1000.0]
    store = Store(tmp_path / "ops.sqlite", clock=lambda: clock[0])
    host = store.register_host("dev", "Production", "production")
    store.observe(host["id"], "revision", {}, ["database", "cancel_database_query"])
    for action in ("cancel_database_query", "reconcile"):
        # Simulate durable records after an interrupted executor. Admission itself
        # forbids starting a second mutation until the first has been reconciled.
        with store.connect() as connection:
            connection.execute(
                "INSERT INTO operations(id,host,actor,action,arguments,fingerprint,request_key,expected_revision,status,created,expires,result) "
                "VALUES(?,?,?,?,?,?,?,?,?,?,?,?)",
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
                    '{"message":"original uncertainty"}',
                ),
            )
    store.submit("dev", host["id"], "database", {}, "inspect-again", None)
    claimed = store.claim(host["id"])
    assert claimed["action"] == "database"
    store.complete(
        host["id"],
        claimed["id"],
        claimed["receipt"],
        "succeeded",
        {"data": {**database.parse_snapshot(snapshot()), "host_revision": "revision"}},
    )
    states = {row["action"]: row for row in store.operations()}
    assert states["cancel_database_query"]["status"] == "resolved_unknown"
    assert (
        states["cancel_database_query"]["result"]["message"] == "original uncertainty"
    )
    assert states["reconcile"]["status"] == "unknown"
