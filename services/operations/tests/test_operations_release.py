import json
import time

import pytest
from fastapi.testclient import TestClient
from vidi_ops import operations_release, server
from vidi_ops.observations import clean_observation
from vidi_ops.store import Store

IDENTITY = {"release": "v1.4.5", "commit": "a" * 40}


def observation(identity=None):
    value = {
        "executor_version": "1",
        "observed_at": time.time(),
        "disk": {"total": 1, "free": 1, "used": 0},
    }
    if identity is not None:
        value["operations_release"] = identity
    return value


def test_new_manager_accepts_legacy_and_new_executor_and_scopes_identity(
    tmp_path, monkeypatch
):
    monkeypatch.setattr(server, "IDENTITY", IDENTITY)
    store = Store(tmp_path / "store.sqlite")
    registered = store.register_host("fixture", "Production", "production")
    other = store.register_host("fixture", "Other", "production")
    app = server.create_app(store, "https://ops.example.test")
    with TestClient(app, base_url="https://ops.example.test") as client:
        endpoint = f"/ops/api/hosts/{registered['id']}/operations-release"
        assert client.get(endpoint).status_code == 403
        headers = {"Authorization": "Bearer " + registered["token"]}
        for identity in (None, {"release": "v1.4.4", "commit": "b" * 40}, IDENTITY):
            result = client.post(
                f"/ops/api/hosts/{registered['id']}/observation",
                headers=headers,
                json={
                    "revision": "fixture",
                    "capabilities": [],
                    "observation": observation(identity),
                },
            )
            assert result.status_code == 200, result.text
            report = client.get(endpoint, headers=headers)
            assert report.status_code == 200
            assert report.json()["manager"] == IDENTITY
            assert report.json()["executor"] == identity
            assert report.json()["online"] is True
            assert registered["token"] not in report.text
            assert "/opt/" not in report.text and "/etc/" not in report.text
        assert (
            client.get(
                f"/ops/api/hosts/{other['id']}/operations-release", headers=headers
            ).status_code
            == 403
        )
        public = client.get("/ops/api/health")
        assert public.json() == {"status": "ok", "production_dependency": False}
        assert registered["token"] not in public.text
        assert "commit" not in public.text and "release" not in public.text


@pytest.mark.parametrize(
    "value",
    [
        {**IDENTITY, "token": "secret-canary"},
        {**IDENTITY, "release": "/etc/secret"},
        {**IDENTITY, "commit": "secret-canary"},
        {**IDENTITY, "release": "x" * 1000},
    ],
)
def test_identity_schema_rejects_unbounded_or_sensitive_fields(value):
    with pytest.raises(ValueError):
        clean_observation(observation(value))
    with pytest.raises(ValueError):
        operations_release.clean_identity(value)


def test_version_reads_loaded_release_and_fails_closed(tmp_path, monkeypatch):
    module = (
        tmp_path / "releases/v1.4.5/services/operations/vidi_ops/operations_release.py"
    )
    module.parent.mkdir(parents=True)
    module.touch()
    marker = module.parents[3] / "operations-release.json"
    marker.write_text(json.dumps(IDENTITY))
    monkeypatch.setattr(operations_release, "__file__", str(module))
    assert operations_release.installed() == IDENTITY
    marker.write_text(json.dumps({**IDENTITY, "token": "secret"}))
    assert operations_release.installed() is None
    marker.write_text("s" * 257)
    assert operations_release.installed() is None
    marker.unlink()
    assert operations_release.installed() is None


def test_convergence_requires_both_identities_and_fresh_registered_production_host():
    now = time.time()
    value = {
        "manager": IDENTITY,
        "executor": IDENTITY,
        "host_id": "host",
        "role": "production",
        "active": True,
        "online": True,
        "observed_at": now,
    }
    assert operations_release.converged(value, IDENTITY, "host", now - 1)
    for key, invalid in (
        ("manager", None),
        ("executor", {"release": "v1.4.4", "commit": "b" * 40}),
        ("host_id", "other"),
        ("role", "manager"),
        ("active", False),
        ("online", False),
        ("observed_at", now - 91),
        ("observed_at", now + 300),
    ):
        assert not operations_release.converged(
            {**value, key: invalid}, IDENTITY, "host", now - 1
        )
