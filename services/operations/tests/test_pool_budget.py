import importlib.util
import json
import sys
import time
from pathlib import Path
from types import SimpleNamespace

import pytest
from vidi_ops import pool_budget as budget
from vidi_ops.configuration import read_file
from vidi_ops.contracts import canonical, validate


def configuration(values=None):
    return {
        "services": {name: {"environment": dict(values or {})} for name in budget.POOLS}
    }


def test_budget_matches_the_existing_deployment_contract():
    path = Path(__file__).resolve().parents[2] / "admin/app/database_capacity.py"
    spec = importlib.util.spec_from_file_location("capacity_contract", path)
    capacity = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(capacity)
    assert capacity.POOL_SETTINGS == budget.POOLS
    assert capacity.OPERATIONAL_HEADROOM == budget.HEADROOM
    assert capacity.RELAY_CONNECTION_BUDGET == budget.RELAY_BUDGET
    for replicas in (1, 2, 3):
        config = configuration({"ADMIN_DB_MAX_OVERFLOW": "0", "CORE_DB_MAX_CONNS": "7"})
        config["services"]["admin"]["deploy"] = {"replicas": replicas}
        assert budget.configured_budget(config)["total"] == capacity.connection_budget(
            config
        )


@pytest.mark.parametrize(
    "change",
    [
        {"entrypoint": ["custom"]},
        {"command": ["custom"]},
        {"environment": {"WEB_CONCURRENCY": "2"}},
        {"environment": {"CORE_DB_MAX_CONNS": "0"}},
    ],
)
def test_unknown_or_unbounded_process_layout_fails_closed(change):
    config = configuration()
    config["services"]["core"].update(change)
    with pytest.raises(ValueError):
        budget.configured_budget(config)


@pytest.fixture
def host(tmp_path):
    state = tmp_path / "state"
    state.mkdir()
    environment = tmp_path / ".env"
    environment.write_text("PRIVATE_KEY=private-canary\n")

    class Runner:
        maximum = 100
        used = 12
        started = "1700000000000000"
        drift = False
        stopped = False
        configured_override = False
        fail_probe = False

        def __init__(self):
            self.effective = {
                key: str(value)
                for settings in budget.POOLS.values()
                for key, value in settings.items()
            }

        def run(self, command, **_kwargs):
            if command[0] == sys.executable:
                if self.fail_probe:
                    return 1, "private failure canary"
                file = Path(command[3]) if len(command) == 4 else environment
                entries = read_file(file.read_text())
                values = {
                    key: row["raw"]
                    for key, row in entries.items()
                    if row["status"] == "set"
                }
                if self.configured_override:
                    values["CORE_DB_MAX_CONNS"] = "9"
                return 0, canonical(
                    budget.configured_budget(
                        configuration(values), tolerate_invalid=len(command) != 4
                    )
                )
            if command[-1] == budget.LIVE_SQL:
                return 0, canonical(
                    {
                        "maximum": self.maximum,
                        "reserved": 3,
                        "used": self.used,
                        "started": self.started,
                        "recovering": False,
                    }
                )
            if command[0] == "ps":
                index = list(budget.POOLS).index(command[-1]) + 1
                return 0, ("f" if self.drift else str(index)) * 64
            if command[:2] == ["docker", "inspect"]:
                template = command[-2]
                values = [
                    {"kind": "value", "entry": key + "=" + value}
                    for key, value in self.effective.items()
                    if f'eq $key "{key}"' in template
                ]
                return 0, "\n".join(
                    canonical(row)
                    for row in [
                        {"kind": "state", "running": not self.stopped},
                        *(values if not self.stopped else []),
                    ]
                )
            pytest.fail(f"Unexpected fixture command {command[:2]}")

    runner = Runner()
    return SimpleNamespace(
        root=tmp_path,
        state=state,
        runner=runner,
        compose=lambda *args: list(args),
        revision=lambda: "r1",
    )


def test_review_contains_live_and_proposed_budget_without_secret_data(host):
    data = budget.inspect(host, {"CORE_DB_MAX_CONNS": "15"})
    # 37 application-pool connections + Relay's fixed 4-connection contract.
    assert data["configured"]["total"] == 41
    assert data["proposed"]["total"] == 44
    assert data["running"]["total"] == 41
    assert data["usable"] == 97 and data["headroom"] == 20 and data["safe"]
    assert len(data["changes"]) == 6
    assert "private" not in canonical(data)
    assert (host.root / ".env").read_text() == "PRIVATE_KEY=private-canary\n"
    assert not list(host.state.glob("pool-review-*"))


@pytest.mark.parametrize("maximum,used", [(45, 10), (100, 87)])
def test_unsafe_budget_or_live_pressure_blocks_application(host, maximum, used):
    host.runner.maximum, host.runner.used = maximum, used
    data = budget.inspect(host, {})
    assert not data["safe"]
    with pytest.raises(ValueError):
        budget.consume(host, data["inspection_id"])


@pytest.mark.parametrize("change", ["started", "drift", "used"])
def test_review_rechecks_database_identity_containers_and_pressure(host, change):
    data = budget.inspect(host, {})
    setattr(
        host.runner,
        change,
        {"started": "1700000000000001", "drift": True, "used": 90}[change],
    )
    with pytest.raises(ValueError, match="changed"):
        budget.consume(host, data["inspection_id"])
    assert not (host.state / "pool-budget-review.json").exists()


def test_consumed_review_cannot_be_replayed_and_normal_connection_fluctuations_are_allowed(
    host,
):
    data = budget.inspect(host, {"CORE_DB_MAX_CONNS": "15"})
    host.runner.used = 20
    assert budget.consume(host, data["inspection_id"])["CORE_DB_MAX_CONNS"] == "15"
    with pytest.raises(ValueError):
        budget.consume(host, data["inspection_id"])


def test_container_inspection_timeout_invalidates_review_until_a_fresh_inspection(host):
    data = budget.inspect(host, {})
    original = host.runner.run

    def timeout(command, **kwargs):
        if command[0] == "ps" and command[-1] == "core":
            return 124, ""
        return original(command, **kwargs)

    host.runner.run = timeout
    with pytest.raises(ValueError, match="changed"):
        budget.consume(host, data["inspection_id"])
    assert not (host.state / "pool-budget-review.json").exists()
    host.runner.run = original
    refreshed = budget.inspect(host, {})
    assert budget.consume(host, refreshed["inspection_id"]) == data["changes"]


def test_expired_or_failed_refresh_does_not_reuse_previous_review(host):
    data = budget.inspect(host, {})
    cache = host.state / "pool-budget-review.json"
    saved = json.loads(cache.read_text())
    saved["data"]["observed_at"] = time.time() - 61
    cache.write_text(canonical(saved))
    with pytest.raises(ValueError, match="expired"):
        budget.consume(host, data["inspection_id"])
    host.runner.fail_probe = True
    with pytest.raises(ValueError, match="unavailable"):
        budget.inspect(host, {})
    assert not cache.exists()


def test_compose_overrides_cannot_silently_replace_reviewed_changes(host):
    host.runner.configured_override = True
    with pytest.raises(ValueError, match="override"):
        budget.inspect(host, {"CORE_DB_MAX_CONNS": "15"})


def test_missing_running_values_remain_unverified_and_post_apply_mismatch_is_unknown(
    host,
):
    host.runner.effective = {}
    data = budget.inspect(host, {})
    assert data["running"]["total"] is None
    assert budget.verify_applied(host, data["changes"])["outcome_unknown"]
    host.runner.effective = dict(data["changes"])
    assert budget.verify_applied(host, data["changes"])["exit_code"] == 0


def test_request_contract_is_typed_and_production_only():
    assert validate("pool_budget", {}, "production") == {"changes": {}}
    for action, args, role in [
        ("pool_budget", {"changes": {"SECRET_KEY": "canary"}}, "production"),
        ("pool_budget", {}, "verifier"),
        ("apply_pool_budget", {"changes": {"CORE_DB_MAX_CONNS": "15"}}, "production"),
    ]:
        with pytest.raises(ValueError):
            validate(action, args, role)
    with pytest.raises(ValueError, match="reviewed pool-budget procedure"):
        validate(
            "apply_configuration",
            {"changes": {"CORE_DB_MAX_CONNS": "15"}},
            "production",
        )


def test_out_of_range_current_limit_is_visible_and_can_be_reduced(host):
    (host.root / ".env").write_text("NANOMDM_DB_MAX_CONNS=40\n")
    data = budget.inspect(host, {})
    assert not data["safe"] and not data["valid_settings"]
    assert data["configured"]["total"] == 73
    repaired = budget.inspect(host, {"NANOMDM_DB_MAX_CONNS": "8"})
    assert repaired["safe"] and repaired["proposed"]["total"] == 41


def test_raw_projection_overflow_and_failure_do_not_expose_values():
    for code in [
        "import sys; print('private-canary'); sys.exit(2)",
        "print('private-canary' * 10000)",
    ]:
        with pytest.raises(ValueError) as error:
            budget.bounded([sys.executable, "-c", code], limit=128)
        assert "private-canary" not in str(error.value)


@pytest.mark.parametrize("value", ["0", "private-invalid-pool-canary"])
def test_invalid_existing_pool_value_can_be_reviewed_without_exposing_it(host, value):
    (host.root / ".env").write_text("CORE_DB_MAX_CONNS=" + value + "\n")
    data = budget.inspect(host, {})
    assert data["configured"]["total"] is None
    row = next(
        row for row in data["configured"]["rows"] if row["key"] == "CORE_DB_MAX_CONNS"
    )
    assert row["value"] is None and row["source"] == "invalid"
    assert data["safe"] and data["proposed"]["total"] == 41
    assert "private-invalid-pool-canary" not in canonical(data)
    assert budget.consume(host, data["inspection_id"])["CORE_DB_MAX_CONNS"] == "12"
