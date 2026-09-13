import shlex
import uuid
from pathlib import Path

import pytest
from fastapi.testclient import TestClient
from uvicorn.middleware.proxy_headers import ProxyHeadersMiddleware
from vidi_ops.recovery_access import RecoveryAccess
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


def test_log_search_requires_operator_auth_and_host_capability_but_no_step_up(client):
    store = client.app.state.auth.store
    host = store.register_host("fixture", "Production", "production")["id"]
    query = {"service": "core", "since": 100, "until": 200}
    body = {
        "host": host,
        "action": "search_logs",
        "arguments": query,
        "request_key": str(uuid.uuid4()),
    }
    assert client.post("/ops/api/operations", json=body).status_code == 403
    assert (
        client.post(
            "/ops/api/login",
            json={"name": "dev", "password": "correct-horse-battery-staple"},
        ).status_code
        == 200
    )
    store.observe(host, "rev", {}, ["logs"])
    assert client.post("/ops/api/operations", json=body).status_code == 409
    store.observe(host, "rev", {}, ["search_logs"])
    response = client.post("/ops/api/operations", json=body)
    assert response.status_code == 202
    operation = response.json()
    assert client.post("/ops/api/operations", json=body).json()["id"] == operation["id"]
    claimed = store.claim(host)
    redaction_canary = uuid.uuid4().hex
    store.complete(
        host,
        operation["id"],
        claimed["receipt"],
        "succeeded",
        {
            "exit_code": 0,
            "data": {
                "format": 1,
                "entries": [
                    {"message": f"password={redaction_canary}"},
                    {"message": "safe diagnostic"},
                ],
            },
        },
    )
    history = client.get("/ops/api/operations")
    assert redaction_canary not in history.text and "safe diagnostic" in history.text
    body["request_key"] = str(uuid.uuid4())
    body["arguments"] = {**query, "service": "vidi-backup-verify.timer"}
    assert client.post("/ops/api/operations", json=body).status_code == 400


def test_timer_repair_requires_elevation_and_preserves_review_on_replay(client):
    auth = client.app.state.auth
    with auth.store.connect() as connection:
        user = dict(connection.execute("SELECT * FROM operators").fetchone())
        connection.execute(
            "INSERT INTO passkeys VALUES('timer-key',?,'public',0,'test')",
            (user["id"],),
        )
        connection.execute(
            "INSERT INTO recovery_codes VALUES(?,'timer-batch','digest',1,1,0)",
            (user["id"],),
        )
    host = auth.store.register_host(user["id"], "Production", "production")["id"]
    auth.store.observe(host, "current", {}, ["repair_timer"])
    request = {
        "host": host,
        "action": "repair_timer",
        "expected_revision": "current",
        "request_key": str(uuid.uuid4()),
        "arguments": {"timer": "vidi-backup.timer", "timer_revision": "a" * 64},
    }
    client.cookies.set(COOKIE, auth.new_session(user, False), path="/ops/api")
    assert client.post("/ops/api/operations", json=request).status_code == 403
    client.cookies.set(COOKIE, auth.new_session(user, True), path="/ops/api")
    wrong_role = {
        **request,
        "arguments": {**request["arguments"], "timer": "vidi-backup-verify.timer"},
    }
    assert client.post("/ops/api/operations", json=wrong_role).status_code == 400
    response = client.post("/ops/api/operations", json=request)
    assert response.status_code == 202
    assert response.json()["arguments"] == request["arguments"]
    assert (
        client.post("/ops/api/operations", json=request).json()["id"]
        == response.json()["id"]
    )
    changed = {
        **request,
        "arguments": {**request["arguments"], "timer_revision": "b" * 64},
    }
    assert client.post("/ops/api/operations", json=changed).status_code == 409


def test_maintenance_schedule_requires_elevation_codes_and_ready_executor_but_can_pause_offline(
    client,
):
    auth = client.app.state.auth
    with auth.store.connect() as connection:
        user = dict(connection.execute("SELECT * FROM operators").fetchone())
    host = auth.store.register_host(user["id"], "Ubuntu", "production")["id"]
    endpoint = f"/ops/api/maintenance-schedules/{host}"
    assert client.get(endpoint).status_code == 403
    client.cookies.set(COOKIE, auth.new_session(user, False), path="/ops/api")
    assert client.get(endpoint).json()["configuration"]["enabled"] is False
    policy = {
        "enabled": True,
        "timezone": "Europe/Istanbul",
        "weekdays": [6],
        "start": "03:00",
        "window_minutes": 60,
    }
    request = {
        "configuration": policy,
        "expected_revision": None,
        "request_key": str(uuid.uuid4()),
    }
    assert client.put(endpoint, json=request).status_code == 403
    client.cookies.set(COOKIE, auth.new_session(user, True), path="/ops/api")
    assert client.put(endpoint, json=request).status_code == 403
    with auth.store.connect() as connection:
        connection.execute(
            "INSERT INTO passkeys VALUES('schedule-key',?,'public',0,'test')",
            (user["id"],),
        )
        connection.execute(
            "INSERT INTO recovery_codes VALUES(?,'schedule-batch','digest',1,1,0)",
            (user["id"],),
        )
    auth.store.observe(
        host,
        "rev",
        {
            "observed_at": auth.store.clock(),
            "host_maintenance": {
                "scheduling_supported": True,
                "update_coordination": "ready",
                "supported": True,
            },
        },
        ["refresh_security_updates", "apply_security_updates", "reboot_host"],
    )
    assert (
        client.put(
            "/ops/api/monitoring",
            json={
                "probes": [
                    {
                        "name": "Application health",
                        "url": "https://panel.example.test/healthz",
                    }
                ]
            },
        ).status_code
        == 200
    )
    preview = client.post(endpoint + "/preview", json={"configuration": policy})
    assert preview.status_code == 200 and preview.json()["next_at"] > auth.store.clock()
    response = client.put(endpoint, json=request)
    assert response.status_code == 200
    value = response.json()
    assert value["configuration"] == policy and value["approved"] is True
    assert client.put(endpoint, json=request).json() == value
    with auth.store.connect() as connection:
        connection.execute("UPDATE hosts SET seen=NULL WHERE id=?", (host,))
    response = client.put(
        endpoint,
        json={
            "configuration": {**policy, "enabled": False},
            "expected_revision": value["revision"],
            "request_key": str(uuid.uuid4()),
        },
    )
    assert response.status_code == 200 and response.json()["next_at"] is None
    assert response.json()["configuration"]["enabled"] is False


def test_offline_recovery_setup_gates_mutations_and_codes_never_appear_in_exports(
    client,
):
    auth = client.app.state.auth
    with auth.store.connect() as connection:
        user = dict(connection.execute("SELECT * FROM operators").fetchone())
    client.cookies.set(COOKIE, auth.new_session(user, True), path="/ops/api")
    host = auth.store.register_host(user["id"], "Test host", "production")
    auth.store.observe(host["id"], "current", {}, ["reconcile"])
    request = {
        "host": host["id"],
        "action": "reconcile",
        "request_key": "recovery-test",
        "expected_revision": "current",
    }
    assert client.post("/ops/api/operations", json=request).status_code == 403
    response = client.post("/ops/api/recovery-codes")
    assert (
        response.status_code == 200 and response.headers["Cache-Control"] == "no-store"
    )
    draft = response.json()
    assert (
        client.post(
            "/ops/api/recovery-codes/activate",
            json={"batch": draft["batch"], "code": draft["codes"][0]},
        ).json()["remaining"]
        == 7
    )
    assert client.post("/ops/api/operations", json=request).status_code == 202
    for endpoint in (
        "/ops/api/me",
        "/ops/api/overview",
        "/ops/api/audit",
        "/ops/api/diagnostic-bundle",
    ):
        output = client.get(endpoint).text
        assert all(code not in output for code in draft["codes"])
    assert (
        client.post(
            "/ops/api/recovery/sign-in", json={"name": "dev", "code": draft["codes"][1]}
        ).status_code
        == 200
    )
    assert client.get("/ops/api/me").json()["recovery_session"] is True
    assert client.post("/ops/api/recovery-codes").status_code == 403
    assert (
        client.post(
            "/ops/api/operations", json={**request, "request_key": "recovery-blocked"}
        ).status_code
        == 403
    )
    assert (
        client.post(
            "/ops/api/recovery/password", json={"password": "replacement-long-password"}
        ).status_code
        == 200
    )
    assert (
        client.post(
            "/ops/api/login",
            json={"name": "dev", "password": "replacement-long-password"},
        ).status_code
        == 200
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


def proxied_auth_client(app, peer):
    unit = (
        Path(__file__).resolve().parents[3] / "deploy/systemd/vidi-operations.service"
    )
    command = shlex.split(
        next(
            line
            for line in unit.read_text().splitlines()
            if line.startswith("ExecStart=")
        )
    )
    assert command[command.index("--host") + 1] == "127.0.0.1"
    application = app
    if "--proxy-headers" in command:
        application = ProxyHeadersMiddleware(
            app,
            trusted_hosts=command[command.index("--forwarded-allow-ips") + 1],
        )
    return TestClient(
        application,
        base_url="https://ops.example.test",
        client=(peer, 44000),
        headers={"Origin": "https://ops.example.test"},
    )


def recovery_login_body(auth):
    with auth.store.connect() as connection:
        user = dict(connection.execute("SELECT * FROM operators").fetchone())
    recovery = RecoveryAccess(auth)
    draft = recovery.generate(user)
    recovery.activate(user, draft["batch"], draft["codes"][0])
    return {"name": "dev", "code": draft["codes"][1]}


@pytest.mark.parametrize("recovery_login", [False, True])
def test_trusted_proxy_preserves_separate_remote_login_limits(client, recovery_login):
    endpoint = "/ops/api/recovery/sign-in" if recovery_login else "/ops/api/login"
    valid = (
        recovery_login_body(client.app.state.auth)
        if recovery_login
        else {"name": "dev", "password": "correct-horse-battery-staple"}
    )
    proxy = proxied_auth_client(client.app, "127.0.0.1")
    for index in range(10):
        response = proxy.post(
            endpoint,
            headers={"X-Forwarded-For": "198.51.100.1"},
            json={**valid, "name": f"nonexistent-{index}"},
        )
        assert response.status_code == 403
    assert (
        proxy.post(
            endpoint, headers={"X-Forwarded-For": "198.51.100.1"}, json=valid
        ).json()["detail"]
        == "Too many attempts; try again later"
    )
    assert (
        proxy.post(
            endpoint, headers={"X-Forwarded-For": "203.0.113.2"}, json=valid
        ).status_code
        == 200
    )


@pytest.mark.parametrize("recovery_login", [False, True])
def test_untrusted_forwarded_headers_cannot_evade_login_limits(client, recovery_login):
    endpoint = "/ops/api/recovery/sign-in" if recovery_login else "/ops/api/login"
    valid = (
        recovery_login_body(client.app.state.auth)
        if recovery_login
        else {"name": "dev", "password": "correct-horse-battery-staple"}
    )
    direct = proxied_auth_client(client.app, "198.51.100.1")
    for index in range(10):
        response = direct.post(
            endpoint,
            headers={"X-Forwarded-For": f"203.0.113.{index + 1}"},
            json={**valid, "name": f"nonexistent-{index}"},
        )
        assert response.status_code == 403
    response = direct.post(
        endpoint, headers={"X-Forwarded-For": "203.0.113.100"}, json=valid
    )
    assert response.status_code == 403
    assert response.json()["detail"] == "Too many attempts; try again later"
