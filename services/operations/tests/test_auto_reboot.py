import json

import httpx
from vidi_ops.auto_reboot import API_URL, CONTROL_URL, COOLDOWN, DAILY_LIMIT, TRIP
from vidi_ops.monitor import Monitor
from vidi_ops.store import Store
from vidi_ops.vault import Vault


def setup(tmp_path, *, vm="online", control=200, enabled=True):
    clock = [100000.0]
    store = Store(tmp_path / "ops.sqlite", clock=lambda: clock[0])
    vault = Vault(store)
    vault.put(
        "public_probes",
        json.dumps([{"name": "Panel", "url": "https://panel.example.test/api/health"}]),
        "dev",
    )
    vault.put(
        "racknerd_api",
        json.dumps(
            {"key": "secret-key-1", "hash": "secret-hash-1", "enabled": enabled}
        ),
        "dev",
    )
    host = store.register_host("dev", "Production", "production")
    store.observe(host["id"], "revision", {"observed_at": clock[0]}, [])
    state = {"probe": 200, "vm": vm, "control": control, "actions": []}

    def handler(request):
        url = str(request.url)
        if url == API_URL:
            form = dict(x.split("=") for x in request.content.decode().split("&"))
            assert form["key"] == "secret-key-1" and form["rdtype"] == "json"
            state["actions"].append(form["action"])
            if form["action"] == "status":
                return httpx.Response(
                    200, json={"status": "success", "vmstat": state["vm"]}
                )
            return httpx.Response(
                200, json={"status": "success", "statusmsg": "rebooted"}
            )
        if url == CONTROL_URL:
            return httpx.Response(state["control"])
        return httpx.Response(state["probe"])

    monitor = Monitor(
        store,
        vault,
        httpx.Client(transport=httpx.MockTransport(handler)),
        resolve=False,
    )
    return clock, store, host, monitor, state


def go_down(clock, monitor, state):
    state["probe"] = 503
    clock[0] += 100  # executor heartbeat now missing (> 90 s)
    monitor.once()


def reboot_state(monitor):
    return next(i for i in monitor.status() if i["id"] == "system:auto-reboot")


def test_reboots_only_after_sustained_outage_and_respects_cooldown(tmp_path):
    clock, _store, _host, monitor, state = setup(tmp_path)
    monitor.once()
    assert state["actions"] == []
    go_down(clock, monitor, state)
    clock[0] += TRIP - 200
    monitor.once()
    assert state["actions"] == [], "must not reboot before the trip window"
    clock[0] += 200
    monitor.once()
    assert state["actions"] == ["status", "reboot"]
    item = reboot_state(monitor)
    assert item["status"] == "attention" and item["details"]["issues"] == [
        "auto_reboot_triggered"
    ]
    assert b"secret-key-1" not in (tmp_path / "ops.sqlite").read_bytes()
    clock[0] += COOLDOWN - 60
    monitor.once()
    assert state["actions"] == ["status", "reboot"], "cooldown spaces reboots"
    clock[0] += 60
    monitor.once()
    assert state["actions"].count("reboot") == 2
    monitor.close()


def test_daily_limit(tmp_path):
    clock, _store, _host, monitor, state = setup(tmp_path)
    go_down(clock, monitor, state)
    clock[0] += TRIP
    for _ in range(DAILY_LIMIT + 2):
        monitor.once()
        clock[0] += COOLDOWN
    assert state["actions"].count("reboot") == DAILY_LIMIT
    assert (
        "auto_reboot_blocked:daily_limit_reached"
        in reboot_state(monitor)["details"]["issues"]
    )
    monitor.close()


def test_recovered_host_is_not_rebooted(tmp_path):
    clock, store, host, monitor, state = setup(tmp_path)
    state["probe"] = 503
    clock[0] += TRIP + 100
    # Executor still reporting: probes alone are never enough.
    store.observe(host["id"], "revision", {"observed_at": clock[0]}, [])
    monitor.once()
    clock[0] += 60
    monitor.once()
    assert "reboot" not in state["actions"]
    monitor.close()


def test_guards_block_reboot(tmp_path):
    for kwargs, result in (
        ({"vm": "offline"}, "vm_not_online"),
        ({"control": 503}, "management_uplink_unavailable"),
    ):
        path = tmp_path / result
        path.mkdir()
        clock, _store, _host, monitor, state = setup(path, **kwargs)
        go_down(clock, monitor, state)
        clock[0] += TRIP
        monitor.once()
        assert "reboot" not in state["actions"]
        assert reboot_state(monitor)["details"]["last_result"] == result
        monitor.close()


def test_disabled_does_nothing_and_clears_state(tmp_path):
    clock, _store, _host, monitor, state = setup(tmp_path, enabled=False)
    go_down(clock, monitor, state)
    clock[0] += TRIP * 3
    monitor.once()
    assert state["actions"] == []
    assert all(i["id"] != "system:auto-reboot" for i in monitor.status())
    monitor.close()
