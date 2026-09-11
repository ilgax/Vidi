import pytest
from fastapi.testclient import TestClient
from vidi_ops.server import COOKIE, create_app
from vidi_ops.store import Store


@pytest.fixture
def client(tmp_path):
    app = create_app(Store(tmp_path / "ops.sqlite"), "https://ops.example.test")
    app.state.auth.bootstrap("dev", "correct-horse-battery-staple")
    with TestClient(
        app,
        base_url="https://ops.example.test",
        headers={"Origin": "https://ops.example.test"},
    ) as client:
        yield client


def test_recovery_auth_does_not_require_any_production_service(client):
    assert client.get("/ops/api/health").status_code == 200
    assert client.get("/ops/api/overview").status_code == 403
    assert (
        client.post(
            "/ops/api/login",
            json={"name": "dev", "password": "correct-horse-battery-staple"},
        ).status_code
        == 200
    )
    assert client.get("/ops/api/overview").json()["hosts"] == []
    assert (
        client.post(
            "/ops/api/host-registration", json={"name": "P", "role": "production"}
        ).status_code
        == 403
    )
    assert (
        client.post("/ops/api/passkeys/register/begin").json()["options"]["rp"]["id"]
        == "ops.example.test"
    )


def test_origin_protection_unknown_fields_and_host_auth(client):
    assert (
        client.post(
            "/ops/api/login",
            headers={"Origin": "https://evil.test"},
            json={"name": "dev", "password": "x"},
        ).status_code
        == 403
    )
    assert (
        client.post(
            "/ops/api/login", json={"name": "dev", "password": "x", "role": "dev"}
        ).status_code
        == 422
    )
    assert client.post("/ops/api/hosts/unknown/claim").status_code == 403
    assert client.post("/ops/api/login", content=b"x" * 200000).status_code == 413


def test_revoked_sessions_and_bootstrap_do_not_restore_old_password(client):
    auth = client.app.state.auth
    with auth.store.connect() as connection:
        user = dict(connection.execute("SELECT * FROM operators").fetchone())
    token = auth.new_session(user, True)
    client.cookies.set(COOKIE, token, path="/ops/api")
    assert (
        client.post(
            "/ops/api/password",
            json={
                "current": "correct-horse-battery-staple",
                "password": "new-correct-password-123",
            },
        ).status_code
        == 200
    )
    assert client.get("/ops/api/overview").status_code == 403
    with pytest.raises(ValueError):
        auth.bootstrap("dev", "correct-horse-battery-staple")
    assert (
        client.post(
            "/ops/api/login",
            json={"name": "dev", "password": "correct-horse-battery-staple"},
        ).status_code
        == 403
    )
    assert (
        client.post(
            "/ops/api/login",
            json={"name": "dev", "password": "new-correct-password-123"},
        ).status_code
        == 200
    )
