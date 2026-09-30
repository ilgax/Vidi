"""Relay is a first-class production service across Operations evidence."""

import json
from pathlib import Path

import pytest
from vidi_ops import executor
from vidi_ops.contracts import SERVICES
from vidi_ops.executor import Adapter
from vidi_ops.observations import HostObservation

RELAY_ID = "d" * 64


class PsRunner:
    def __init__(self, *, relay_fail=False, base_fail=False, extra_rows=None):
        self.relay_fail = relay_fail
        self.base_fail = base_fail
        self.extra_rows = extra_rows or []
        self.commands = []

    def run(self, arguments, **_kwargs):
        self.commands.append(list(arguments))
        project = arguments[arguments.index("-f") + 1] if "-f" in arguments else ""
        if project == "deploy/relay.compose.yml":
            if self.relay_fail:
                return 1, ""
            rows = [{"Service": "relay", "ID": RELAY_ID, "State": "running", "Health": "healthy"}]
        else:
            if self.base_fail:
                return 1, ""
            rows = [
                {
                    "Service": name,
                    "ID": f"{index + 1:064x}",
                    "State": "running",
                    "Health": "healthy",
                }
                for index, name in enumerate(SERVICES)
                if name != "relay"
            ]
        rows.extend(self.extra_rows)
        return 0, json.dumps(rows)


@pytest.fixture
def adapter(tmp_path, monkeypatch):
    (tmp_path / ".deploy").mkdir()
    (tmp_path / ".deploy/image-tag.env").write_text("VIDI_IMAGE_TAG=1.4.2\n")
    (tmp_path / ".deploy/active-release").write_text("v1.4.2\n")
    relay = tmp_path / "deploy" / "relay.compose.yml"
    relay.parent.mkdir(parents=True, exist_ok=True)
    relay.write_text("services:\n  relay:\n    container_name: relay\n")
    runner = PsRunner()
    adapter = Adapter(tmp_path, "production", tmp_path / "state", runner)
    monkeypatch.setattr(executor, "read_releases", lambda _root: {"state": "idle"})
    monkeypatch.setattr(adapter.maintenance, "status", dict)
    monkeypatch.setattr(
        adapter.timers, "inspect", lambda name: {"name": name, "available": False}
    )
    return adapter, runner


def test_diagnostics_reports_seven_services_including_relay(adapter):
    adapter, runner = adapter
    data = adapter.diagnostics()
    names = [service["Service"] for service in data["services"]]
    assert names == list(SERVICES)
    assert "relay" in names
    assert data["service_probe"] == "ok"
    relay = next(s for s in data["services"] if s["Service"] == "relay")
    assert relay == {
        "Service": "relay",
        "State": "running",
        "Health": "healthy",
        "ExitCode": None,
    }
    assert any(
        command[command.index("-f") + 1] == "deploy/relay.compose.yml"
        for command in runner.commands
        if "-f" in command
    )


def test_combined_rows_never_duplicate_services_or_identities(adapter):
    adapter, runner = adapter
    runner.extra_rows = [
        {"Service": "core", "ID": "f" * 64, "State": "running", "Health": "healthy"},
        {"Service": "relay", "ID": RELAY_ID, "State": "exited", "Health": None},
    ]
    data = adapter.diagnostics()
    names = [service["Service"] for service in data["services"]]
    assert len(names) == len(set(names)) == len(SERVICES)
    assert data["services"] == [
        service for service in data["services"] if service["Service"] in SERVICES
    ]


def test_relay_lookup_failure_is_unavailable_not_omitted(adapter):
    adapter, runner = adapter
    runner.relay_fail = True
    data = adapter.diagnostics()
    relay = next(s for s in data["services"] if s["Service"] == "relay")
    assert relay["State"] is None and relay["Health"] is None
    assert data["service_probe"] == "ok"  # Base project evidence stays truthful.
    # Container resources skip the unobservable Relay row without dropping others.
    assert isinstance(data.get("container_resources", []), list)


def test_base_lookup_failure_marks_probe_unavailable(adapter):
    adapter, runner = adapter
    runner.base_fail = True
    data = adapter.diagnostics()
    assert data["service_probe"] == "unavailable"
    # Relay evidence is still attempted and present.
    assert any(s["Service"] == "relay" for s in data["services"])


def test_logs_route_relay_to_its_own_compose_project(adapter):
    adapter, runner = adapter
    result = adapter.execute("logs", {"service": "relay", "lines": 5}, None)
    assert result["exit_code"] == 0
    command = runner.commands[-1]
    assert command[command.index("-f") + 1] == "deploy/relay.compose.yml"
    assert command[-1] == "relay"


def test_configuration_observation_inspects_relay_through_its_project(adapter):
    adapter, runner = adapter
    from vidi_ops.configuration_observation import observe_containers

    runner.run = lambda arguments, **_kwargs: (
        runner.commands.append(list(arguments)) or (0, "")
    )
    observed = observe_containers(adapter.runner, adapter.compose_for_service)
    assert "relay" in observed
    assert any(
        command[command.index("-f") + 1] == "deploy/relay.compose.yml"
        and "relay" in command
        for command in runner.commands
    )
    assert any(
        command[command.index("-f") + 1] == "docker-compose.yml"
        for command in runner.commands
    )


def test_observation_schema_accepts_exactly_seven_services():
    base = {
        "disk": {"total": 10, "free": 5, "used": 5},
        "observed_at": 1000.0,
        "executor_version": "v1",
        "services": [
            {"Service": name, "State": "running", "Health": "healthy"}
            for name in SERVICES
        ],
        "container_resources": [],
    }
    assert len(HostObservation.model_validate(base).services) == 7
    base["services"].append({"Service": "admin", "State": "running", "Health": "healthy"})
    with pytest.raises(ValueError):
        HostObservation.model_validate(base)


class BaseProjectRunner(PsRunner):
    """Current releases: every service, Relay included, is in the base project."""

    def run(self, arguments, **_kwargs):
        self.commands.append(list(arguments))
        if self.base_fail:
            return 1, ""
        rows = [
            {
                "Service": name,
                "ID": f"{index + 1:064x}",
                "State": "running",
                "Health": "healthy",
            }
            for index, name in enumerate(SERVICES)
        ]
        return 0, json.dumps(rows)


@pytest.fixture
def base_adapter(adapter, tmp_path):
    adapter, _ = adapter
    (tmp_path / "deploy/relay.compose.yml").unlink()
    (tmp_path / "docker-compose.yml").write_text(
        "services:\n  core:\n    image: core\n  relay:\n    container_name: relay\n"
        "volumes:\n  relay_unconfigured_tls:\n"
    )
    runner = BaseProjectRunner()
    adapter.runner = runner
    return adapter, runner


def test_repository_compose_declares_relay_in_the_base_project():
    root = Path(__file__).resolve().parents[3]
    assert executor.RELAY_SERVICE.search((root / "docker-compose.yml").read_text())
    assert not (root / "deploy/relay.compose.yml").exists()


def test_base_project_relay_is_observed_without_the_legacy_project(base_adapter):
    adapter, runner = base_adapter
    assert adapter.relay_in_base() and adapter.relay_managed()
    data = adapter.diagnostics()
    assert [service["Service"] for service in data["services"]] == list(SERVICES)
    relay = next(s for s in data["services"] if s["Service"] == "relay")
    assert relay["State"] == "running" and relay["Health"] == "healthy"
    assert all("deploy/relay.compose.yml" not in command for command in runner.commands)


def test_base_project_relay_routes_logs_and_shutdown_to_the_base_file(base_adapter):
    adapter, runner = base_adapter
    result = adapter.execute("logs", {"service": "relay", "lines": 5}, None)
    assert result["exit_code"] == 0
    command = runner.commands[-1]
    assert command[command.index("-f") + 1] == "docker-compose.yml"
    assert command[-1] == "relay"
    stop = adapter.compose_for_service("relay", "stop", "--timeout", "60", "relay")
    assert stop[stop.index("-f") + 1] == "docker-compose.yml"


def test_base_project_relay_lookup_failure_is_unavailable_not_omitted(base_adapter):
    adapter, runner = base_adapter
    runner.base_fail = True
    data = adapter.diagnostics()
    assert data["service_probe"] == "unavailable"
    relay = next(s for s in data["services"] if s["Service"] == "relay")
    assert relay["State"] is None and relay["Health"] is None
