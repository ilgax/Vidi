import uuid
from datetime import UTC, datetime, timedelta
from types import SimpleNamespace
from unittest.mock import AsyncMock, MagicMock

import httpx
import pytest
from fastapi import FastAPI, HTTPException, Request
from fastapi.testclient import TestClient
from starlette.responses import JSONResponse

from app.core.device_privacy import DevicePrivacyMiddleware, panel_response, scrub
from app.core.permissions import get_current_user
from app.database import get_session
from app.routers.dev_blackbox import decode_cursor, encode_cursor, router, window
from tests.conftest import make_user


def mapping_result(rows):
    result = MagicMock()
    result.mappings.return_value.all.return_value = rows
    result.mappings.return_value.first.return_value = rows[0] if rows else None
    return result


@pytest.mark.parametrize(
    "role,impersonate,expected",
    [
        ("dev", False, 200),
        ("teacher", False, 403),
        ("student", False, 403),
        ("dev", True, 403),
        ("teacher", True, 403),
        (None, False, 401),
    ],
)
def test_every_blackbox_api_enforces_real_dev(role, impersonate, expected):
    app = FastAPI()
    app.include_router(router)
    session = AsyncMock()
    session.execute.return_value = mapping_result([])
    if role:

        async def user():
            return make_user(uuid.uuid4(), role)

        app.dependency_overrides[get_current_user] = user
    app.dependency_overrides[get_session] = lambda: session
    headers = {"X-Impersonate": str(uuid.uuid4())} if impersonate else {}
    with TestClient(app) as client:
        response = client.get("/api/dev/blackbox/devices", headers=headers)
        assert response.status_code == expected
        if expected != 200:
            for suffix in [
                "",
                "/timeline",
                "/chain",
                "/diagnostics/dns",
                "/incidents/" + str(uuid.uuid4()),
            ]:
                response = client.get(
                    "/api/dev/blackbox/devices/" + str(uuid.uuid4()) + suffix,
                    headers=headers,
                )
                assert response.status_code == expected
            session.execute.assert_not_awaited()


@pytest.mark.parametrize(
    "query", ["Hasan", "iPad", str(uuid.uuid4()), "00008120-00064D463C020032", "%_"]
)
def test_search_is_bound_and_escapes_wildcards(query):
    app = FastAPI()
    app.include_router(router)
    session = AsyncMock()
    session.execute.return_value = mapping_result([])
    app.dependency_overrides[get_current_user] = lambda: make_user(uuid.uuid4(), "dev")
    app.dependency_overrides[get_session] = lambda: session
    with TestClient(app) as client:
        assert (
            client.get("/api/dev/blackbox/devices", params={"q": query}).status_code
            == 200
        )
    statement, args = session.execute.await_args.args
    assert "LIMIT 31" in str(statement)
    assert "d.udid ILIKE :q" in str(statement)
    assert args["q"] == "%" + query.replace("%", r"\%").replace("_", r"\_") + "%"


def test_cursor_preserves_window_and_rejects_cross_device_and_malformed():
    device = uuid.uuid4()
    end = datetime.now(UTC)
    start = end - timedelta(days=1)
    row = {"occurred_at": end - timedelta(minutes=1), "key": "dns:30"}
    encoded = encode_cursor(row, device, start, end)
    assert decode_cursor(encoded, device) == (
        row["occurred_at"],
        row["key"],
        start,
        end,
    )
    for bad, owner in [(encoded, uuid.uuid4()), ("not-json", device), ("W10=", device)]:
        with pytest.raises(HTTPException) as error:
            decode_cursor(bad, owner)
        assert error.value.status_code == 422
    with pytest.raises(HTTPException):
        window(end - timedelta(days=31), end)
    with pytest.raises(HTTPException):
        window(
            end.replace(tzinfo=None), (end + timedelta(minutes=1)).replace(tzinfo=None)
        )


def test_private_fields_are_removed_recursively():
    assert scrub(
        {
            "udid": "private",
            "child": [{"command_uuid": "private", "ok": True}],
            "push_token": "secret",
        }
    ) == {"child": [{"ok": True}]}


async def test_teacher_projection_replaces_uuid_and_preserves_student(client):
    device, student = uuid.uuid4(), uuid.uuid4()
    projected = await panel_response(
        {"device_id": str(device), "student_id": str(student), "udid": "private"}
    )
    assert projected["device_id"].startswith("dvc_")
    assert str(device) not in str(projected)
    assert projected["student_id"] == str(student)


@pytest.mark.parametrize(
    "role,impersonated,private",
    [("dev", False, True), ("teacher", False, False), ("dev", True, False)],
)
async def test_http_projection_and_correlation_headers(
    client, role, impersonated, private
):
    app = FastAPI()
    app.add_middleware(DevicePrivacyMiddleware)
    device = uuid.uuid4()

    @app.get("/api/teacher/example")
    async def endpoint(request: Request):
        request.state.auth_user = SimpleNamespace(role=role)
        return JSONResponse(
            {"device_id": str(device), "udid": "private-udid"},
            headers={"X-Request-ID": "internal-correlation"},
        )

    async with httpx.AsyncClient(
        transport=httpx.ASGITransport(app=app), base_url="http://test"
    ) as test_client:
        response = await test_client.get(
            "/api/teacher/example",
            headers={"X-Impersonate": "teacher"} if impersonated else {},
        )
    assert ("x-request-id" in response.headers) is private
    assert ("udid" in response.json()) is private
    assert (response.json()["device_id"] == str(device)) is private
