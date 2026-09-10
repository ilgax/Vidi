import io
import json

import pytest

from app import database_capacity as capacity


def config():
    return {"services": {name: {"environment": {}} for name in capacity.POOL_SETTINGS}}


def test_default_budget_fits_repaired_server_but_rejects_original_limit():
    budget = capacity.connection_budget(config())
    assert budget == 37
    capacity.verify_capacity(budget, 100, 3, 46)
    with pytest.raises(capacity.CapacityError, match="live limit 25"):
        capacity.verify_capacity(budget, 25, 3, 20)


def test_overrides_replicas_and_reserved_slots_are_counted():
    cfg = config()
    cfg["services"]["admin"]["deploy"] = {"replicas": 3}
    cfg["services"]["mdm"]["environment"]["NANOMDM_DB_MAX_CONNS"] = "40"
    budget = capacity.connection_budget(cfg)
    assert budget == 89
    with pytest.raises(capacity.CapacityError):
        capacity.verify_capacity(budget, 100, 3, 20)
    with pytest.raises(capacity.CapacityError):
        capacity.verify_capacity(37, 60, 4, 20)


@pytest.mark.parametrize("value", ["", "0", "-1", "many", "2147483648"])
def test_invalid_or_unlimited_pool_is_rejected(value):
    cfg = config()
    cfg["services"]["core"]["environment"]["CORE_DB_MAX_CONNS"] = value
    with pytest.raises(capacity.CapacityError):
        capacity.connection_budget(cfg)


def test_zero_overflow_is_allowed_but_extra_workers_are_rejected():
    cfg = config()
    cfg["services"]["admin"]["environment"]["ADMIN_DB_MAX_OVERFLOW"] = "0"
    assert capacity.connection_budget(cfg) == 32
    cfg["services"]["admin"]["environment"]["WEB_CONCURRENCY"] = "4"
    with pytest.raises(capacity.CapacityError, match="multiple workers"):
        capacity.connection_budget(cfg)


def test_pressure_blocks_cutover_even_when_configured_budget_fits():
    with pytest.raises(
        capacity.CapacityError, match="already under connection pressure"
    ):
        capacity.verify_capacity(37, 100, 3, 87)


@pytest.mark.parametrize(
    "error", [ValueError("secret-password"), RuntimeError("secret-password")]
)
def test_driver_and_settings_errors_never_print_secrets(monkeypatch, capsys, error):
    async def fail(_):
        raise error

    monkeypatch.setattr(capacity, "check", fail)
    monkeypatch.setattr("sys.stdin", io.StringIO(json.dumps(config())))
    assert capacity.main() == 1
    assert "secret-password" not in capsys.readouterr().err
