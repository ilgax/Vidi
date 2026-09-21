import copy
import json
import os
import subprocess
import time
import uuid
from concurrent.futures import ThreadPoolExecutor

import httpx
import pytest
from fastapi.testclient import TestClient
from vidi_ops.contracts import SERVICES, TIMERS, canonical
from vidi_ops.executor import Executor
from vidi_ops.health_projection import (
    host_checks,
    project_health,
    publish_projection,
    validate_projection,
)
from vidi_ops.server import create_app
from vidi_ops.store import Store


def observation(now):
    return {
        "executor_version": "fixture",
        "observed_at": now,
        "disk": {"total": 1000, "free": 500, "used": 500},
        "inodes": {"total": 1000, "free": 500},
        "memory": {
            "MemTotal": 1000,
            "MemAvailable": 500,
            "SwapTotal": 0,
            "SwapFree": 0,
        },
        "cpu": {
            "cores": 2,
            "interval_seconds": 30.0,
            "busy_percent": 25.0,
            "iowait_percent": 0.0,
            "steal_percent": 0.0,
        },
        "service_probe": "ok",
        "services": [
            {"Service": name, "State": "running", "Health": "healthy"}
            for name in SERVICES
        ],
        "timers": [
            {
                "name": name,
                "available": True,
                "ready": True,
                "service_state": "inactive",
            }
            for name in TIMERS
        ],
    }


def fixture(tmp_path):
    clock = [100000.0]
    store = Store(tmp_path / "operations.sqlite", clock=lambda: clock[0])
    host = store.register_host("fixture", "Production", "production")
    store.observe(host["id"], "revision", observation(clock[0]), [])
    return store, clock, host


def test_projection_separates_liveness_from_measurements_and_never_exports_labels(
    tmp_path,
):
    store, clock, host = fixture(tmp_path)
    report = project_health(store)
    assert len(report["hosts"][0]["checks"]) == 17
    assert {check["status"] for check in report["hosts"][0]["checks"]} == {"healthy"}
    canary = uuid.uuid4().hex
    with store.connect() as connection:
        connection.execute("UPDATE hosts SET name=? WHERE id=?", (canary, host["id"]))
    clock[0] += 121
    with store.connect() as connection:
        connection.execute("UPDATE hosts SET seen=? WHERE id=?", (clock[0], host["id"]))
    checks = {
        (c["kind"], c["key"]): c for c in project_health(store)["hosts"][0]["checks"]
    }
    assert checks["worker", "heartbeat"]["status"] == "healthy"
    assert checks["worker", "observations"]["status"] == "failure"
    assert checks["capacity", "disk"]["status"] == "unavailable"
    assert checks["capacity", "disk"]["observed_at"] == 100000.0
    assert canary not in canonical(project_health(store))
    clock[0] += 91
    assert host_checks(store.hosts()[0], clock[0])[0]["status"] == "failure"


def test_pressure_service_timer_and_invalid_clock_evidence(tmp_path):
    store, clock, host = fixture(tmp_path)
    sample = observation(clock[0])
    sample["disk"] = {"total": 1000, "free": 10, "used": 990}
    sample["memory"]["MemAvailable"] = 50
    sample["services"][0]["Health"] = "unhealthy"
    sample["timers"][0]["service_state"] = "failed"
    store.observe(host["id"], "revision", sample, [])
    checks = project_health(store)["hosts"][0]["checks"]
    assert {(c["kind"], c["key"]) for c in checks if c["status"] == "failure"} == {
        ("capacity", "disk"),
        ("capacity", "memory"),
        ("service", "admin"),
        ("timer", "vidi-backup.timer"),
    }
    clock[0] -= 1
    checks = project_health(store)["hosts"][0]["checks"]
    assert {c["status"] for c in checks} == {"unavailable"}


def test_projection_is_complete_bounded_and_has_no_arbitrary_fields(tmp_path):
    store, _, _ = fixture(tmp_path)
    report = project_health(store)
    for change in (
        lambda r: r.update(token="unexpected"),
        lambda r: r["hosts"][0].update(name="unexpected"),
        lambda r: r["hosts"][0].update(id=123),
        lambda r: r["hosts"][0].update(id=[]),
        lambda r: r["hosts"][0].update(id={}),
        lambda r: r["hosts"][0].update(id=None),
        lambda r: r["hosts"][0].update(id=str(uuid.UUID(int=0))),
        lambda r: r.update(generated_at=10**1000),
        lambda r: r["hosts"][0]["checks"].pop(),
        lambda r: r["hosts"].append(r["hosts"][0]),
        lambda r: r["hosts"][0]["checks"][0].update(key="unexpected"),
        lambda r: r["hosts"][0]["checks"][0].update(percent=float("nan")),
        lambda r: r["hosts"][0]["checks"][2].update(percent=10**1000),
    ):
        invalid = copy.deepcopy(report)
        change(invalid)
        with pytest.raises(ValueError):
            validate_projection(invalid)


def test_host_transport_authentication_scope_and_retirement(tmp_path):
    store, clock, production = fixture(tmp_path)
    verifier = store.register_host("fixture", "Verifier", "verifier")
    store.observe(verifier["id"], "revision", observation(clock[0]), [])
    with TestClient(
        create_app(store, "https://ops.example.test"),
        base_url="https://ops.example.test",
    ) as client:
        path = f"/ops/api/hosts/{production['id']}/claim"
        assert client.post(path).status_code == 403
        response = client.post(
            path, headers={"Authorization": "Bearer " + production["token"]}
        )
        assert response.status_code == 200
        assert len(response.json()["health_projection"]["hosts"]) == 2
        response = client.post(
            f"/ops/api/hosts/{verifier['id']}/claim",
            headers={"Authorization": "Bearer " + verifier["token"]},
        )
        assert "health_projection" not in response.json()
        with store.connect() as connection:
            connection.execute(
                "UPDATE hosts SET active=0 WHERE id=?", (verifier["id"],)
            )
        response = client.post(
            path, headers={"Authorization": "Bearer " + production["token"]}
        )
        assert [
            host["id"] for host in response.json()["health_projection"]["hosts"]
        ] == [production["id"]]


@pytest.mark.skipif(os.name != "posix", reason="Native Linux projection permissions")
def test_atomic_projection_does_not_regress_or_follow_symlinks(tmp_path):
    store, clock, _ = fixture(tmp_path)
    first = project_health(store)
    clock[0] += 1
    last = project_health(store)
    with ThreadPoolExecutor(max_workers=4) as workers:
        list(
            workers.map(
                lambda report: publish_projection(tmp_path, report), [last, first] * 8
            )
        )
    target = tmp_path / ".operations-health/current.json"
    assert json.loads(target.read_text())["generated_at"] == last["generated_at"]
    assert target.stat().st_mode & 0o777 == 0o644
    future = copy.deepcopy(last)
    future["generated_at"] = time.time() + 3600
    target.write_text(canonical(future))
    publish_projection(tmp_path, last)
    assert json.loads(target.read_text())["generated_at"] == last["generated_at"]
    target.unlink()
    outside = tmp_path / "preserved"
    outside.write_text("unchanged")
    target.symlink_to(outside)
    with pytest.raises(ValueError):
        publish_projection(tmp_path, last)
    assert outside.read_text() == "unchanged"


@pytest.mark.skipif(os.name != "posix", reason="Native Linux executor umask")
def test_executor_umask_keeps_public_projection_readable(tmp_path):
    store, _, _ = fixture(tmp_path)
    previous = os.umask(0o077)
    try:
        publish_projection(tmp_path, project_health(store))
    finally:
        os.umask(previous)
    directory = tmp_path / ".operations-health"
    assert directory.stat().st_mode & 0o777 == 0o755
    assert (directory / "current.json").stat().st_mode & 0o777 == 0o644
    if os.getuid() == 0:
        result = subprocess.run(
            [
                "/usr/bin/python3",
                "-c",
                "import json; print(json.load(open('current.json'))['format'])",
            ],
            cwd=directory,
            user=65534,
            group=65534,
            capture_output=True,
            text=True,
            check=False,
        )
        assert result.returncode == 0, result.stderr
        assert result.stdout.strip() == "1"


def test_projection_failure_does_not_block_executor_protocol(tmp_path):
    class Adapter:
        state = root = tmp_path
        role = "production"

    store, _, _ = fixture(tmp_path)
    invalid = project_health(store)
    invalid["hosts"][0]["id"] = []
    executor = Executor(
        Adapter(),
        "https://ops.example.test",
        str(uuid.uuid4()),
        "a" * 48,
        httpx.MockTransport(
            lambda request: httpx.Response(
                200, json={"operation": None, "health_projection": invalid}
            )
        ),
    )
    assert executor.post("claim")["operation"] is None
    executor.client.close()


@pytest.mark.skipif(os.name != "posix", reason="Native Linux executor publication")
def test_authenticated_observation_response_reaches_the_native_report(tmp_path):
    store, clock, host = fixture(tmp_path)
    state = tmp_path / "executor-state"
    state.mkdir()

    class Adapter:
        root = tmp_path
        role = "production"

        def diagnostics(self):
            return observation(clock[0])

        def revision(self):
            return "revision"

        def capabilities(self):
            return []

    adapter = Adapter()
    adapter.state = state
    with TestClient(
        create_app(store, "https://ops.example.test"),
        base_url="https://ops.example.test",
    ) as client:

        def request(request):
            response = client.request(
                request.method,
                request.url.path,
                headers=dict(request.headers),
                content=request.content,
            )
            return httpx.Response(response.status_code, json=response.json())

        executor = Executor(
            adapter,
            "https://ops.example.test",
            host["id"],
            host["token"],
            httpx.MockTransport(request),
        )
        try:
            executor.once()
            report = json.loads(
                (tmp_path / ".operations-health/current.json").read_text()
            )
            assert report["hosts"][0]["id"] == host["id"]
            assert {check["status"] for check in report["hosts"][0]["checks"]} == {
                "healthy"
            }
            assert host["token"] not in canonical(report)
        finally:
            executor.client.close()


def test_relay_service_health_projects_failure_and_recovers(tmp_path):
    store, clock, host = fixture(tmp_path)
    sample = observation(clock[0])
    next(
        row for row in sample["services"] if row["Service"] == "relay"
    )["Health"] = "unhealthy"
    store.observe(host["id"], "revision", sample, [])
    checks = {
        (c["kind"], c["key"]): c for c in project_health(store)["hosts"][0]["checks"]
    }
    assert checks["service", "relay"]["status"] == "failure"
    assert checks["service", "core"]["status"] == "healthy"
    # Stable recovery flows through the same generic service signal.
    store.observe(host["id"], "revision", observation(clock[0]), [])
    checks = {
        (c["kind"], c["key"]): c for c in project_health(store)["hosts"][0]["checks"]
    }
    assert checks["service", "relay"]["status"] == "healthy"


def test_relay_absent_from_service_evidence_is_unavailable(tmp_path):
    store, clock, host = fixture(tmp_path)
    sample = observation(clock[0])
    sample["services"] = [
        row for row in sample["services"] if row["Service"] != "relay"
    ]
    store.observe(host["id"], "revision", sample, [])
    checks = {
        (c["kind"], c["key"]): c for c in project_health(store)["hosts"][0]["checks"]
    }
    assert checks["service", "relay"]["status"] == "unavailable"
    assert checks["service", "core"]["status"] == "healthy"
