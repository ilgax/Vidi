"""Server settings edited in the dev dashboard, with .env fallback."""

import json
import time
from unittest.mock import AsyncMock

import pytest
from jose import jwt

from app.core import runtime_settings
from app.core.security import create_access_token
from app.models.system_setting import SystemSetting
from tests.conftest import make_user
from tests.test_teacher import set_auth_override
from tests.test_teacher_lifecycle_postgres import (
    lifecycle_db as lifecycle_db,  # noqa: PLC0414
)
from tests.test_teacher_lifecycle_postgres import seed


@pytest.fixture(autouse=True)
def empty_cache():
    runtime_settings.replace_cache({})
    yield
    runtime_settings.replace_cache({})


def test_dashboard_value_wins_and_removing_it_restores_env(monkeypatch):
    monkeypatch.setenv("DNS_RATE_LIMIT_RATE", "75")
    assert runtime_settings.get("DNS_RATE_LIMIT_RATE") == 75.0
    assert runtime_settings.source("DNS_RATE_LIMIT_RATE") == "env"

    runtime_settings.replace_cache({"DNS_RATE_LIMIT_RATE": 20})
    assert runtime_settings.get("DNS_RATE_LIMIT_RATE") == 20.0
    assert runtime_settings.source("DNS_RATE_LIMIT_RATE") == "dashboard"

    runtime_settings.replace_cache({})
    assert runtime_settings.get("DNS_RATE_LIMIT_RATE") == 75.0


def test_unset_keys_use_the_built_in_default(monkeypatch):
    monkeypatch.delenv("MAX_WS_CONNS_PER_TEACHER", raising=False)
    assert runtime_settings.get("MAX_WS_CONNS_PER_TEACHER") == 5
    assert runtime_settings.source("MAX_WS_CONNS_PER_TEACHER") == "default"


def test_invalid_stored_values_are_ignored():
    runtime_settings.replace_cache(
        {
            "MEDIA_CATEGORY_RPM": 0,
            "SCHOOL_TIMEZONE": "Mars/Base",
            "UNKNOWN": 1,
            "IOS_DNS_V2_ENABLED": True,
        }
    )
    assert runtime_settings.source("MEDIA_CATEGORY_RPM") != "dashboard"
    assert runtime_settings.source("SCHOOL_TIMEZONE") != "dashboard"
    assert runtime_settings.get("IOS_DNS_V2_ENABLED") is True


@pytest.mark.parametrize(
    ("key", "value", "expected"),
    [
        ("ANDROID_RELEASE_CERT_SHA256", "ab" * 32, ":".join(["AB"] * 32)),
        ("ANDROID_RELEASE_CERT_SHA256", "", ""),
        ("RUNNER_HEALTH_EXPECTED_HOSTS", " a , b ", "a,b"),
        ("OPS_PUBLIC_ORIGIN", "https://ops.example.com/", "https://ops.example.com"),
        ("MEDIA_CATEGORY_MODEL", "gemini-3.5-flash-lite", "gemini-3.5-flash-lite"),
        ("SENTRY_TRACES_SAMPLE_RATE", 0, 0.0),
    ],
)
def test_values_are_normalized(key, value, expected):
    assert runtime_settings.parse(key, value) == expected


@pytest.mark.parametrize(
    ("key", "value"),
    [
        ("ACCESS_TOKEN_EXPIRE_MINUTES", 60),
        ("ACCESS_TOKEN_EXPIRE_MINUTES", 10080.5),
        ("ACCESS_TOKEN_EXPIRE_MINUTES", True),
        ("DNS_UPSTREAM", "http://1.1.1.1/dns-query"),
        ("OPS_PUBLIC_ORIGIN", "https://ops.example.com/path"),
        ("ANDROID_PLAY_APP_SIGNING_CERT_SHA256", "31:E9"),
        ("RUNNER_HEALTH_EXPECTED_HOSTS", "a,a"),
        ("IOS_DNS_V2_ENABLED", "true"),
        ("RP_NAME", ""),
    ],
)
def test_invalid_values_are_rejected(key, value):
    with pytest.raises((TypeError, ValueError)):
        runtime_settings.parse(key, value)


def test_session_length_reads_the_dashboard_value():
    runtime_settings.replace_cache({"ACCESS_TOKEN_EXPIRE_MINUTES": 20160})
    claims = jwt.get_unverified_claims(create_access_token("x"))
    assert abs(claims["exp"] - time.time() - 20160 * 60) < 5


@pytest.mark.parametrize("role", ["teacher", "student"])
def test_only_developers_can_change_server_settings(client, mock_session, teacher_id, role):
    set_auth_override(client, mock_session, make_user(teacher_id, role))
    response = client.put(
        "/api/dev/server-settings", json={"changes": {"MAX_WS_CONNS_PER_TEACHER": 7}}
    )
    assert response.status_code == 403
    mock_session.execute.assert_not_awaited()


def test_invalid_change_is_never_saved(client, mock_session, teacher_id):
    set_auth_override(client, mock_session, make_user(teacher_id, "dev"))
    response = client.put(
        "/api/dev/server-settings",
        json={"changes": {"MAX_WS_CONNS_PER_TEACHER": 500, "NOPE": 1}},
    )
    assert response.status_code == 422
    mock_session.execute.assert_not_awaited()


def test_save_merges_into_the_stored_row_and_is_audited(client, mock_session, teacher_id):
    set_auth_override(client, mock_session, make_user(teacher_id, "dev"))
    stored = SystemSetting(
        key="runtime_settings",
        value={"MEDIA_CATEGORY_RPM": 12, "DNS_UPSTREAM": "https://9.9.9.9/dns-query"},
    )
    mock_session.scalar = AsyncMock(return_value=stored)

    response = client.put(
        "/api/dev/server-settings",
        json={"changes": {"MEDIA_CATEGORY_RPM": 15, "DNS_UPSTREAM": None}},
    )

    assert response.status_code == 200
    saved = mock_session.execute.await_args.args[0].compile().params
    assert saved["value"] == {"MEDIA_CATEGORY_RPM": 15}
    rows = {row["key"]: row for row in response.json()["data"]["settings"]}
    assert rows["MEDIA_CATEGORY_RPM"]["value"] == 15
    assert rows["MEDIA_CATEGORY_RPM"]["source"] == "dashboard"
    assert rows["DNS_UPSTREAM"]["source"] != "dashboard"
    events = [
        call.args[0]
        for call in mock_session.add.call_args_list
        if getattr(call.args[0], "action", None) == "server_settings.updated"
    ]
    assert json.loads(events[0].details)["changes"] == {
        "MEDIA_CATEGORY_RPM": {"from": 12, "to": 15},
        "DNS_UPSTREAM": {"from": "https://9.9.9.9/dns-query", "to": None},
    }


async def test_saved_settings_round_trip_through_postgres(lifecycle_db):
    from sqlalchemy import text

    from app.routers.dev import ServerSettingsUpdate, save_server_settings

    session, _, _ = lifecycle_db
    dev, *_ = await seed(session)
    await save_server_settings(
        ServerSettingsUpdate(changes={"DNS_RATE_LIMIT_RATE": 25, "SCHOOL_TIMEZONE": "Asia/Tokyo"}),
        dev,
        session,
    )
    response = await save_server_settings(
        ServerSettingsUpdate(changes={"SCHOOL_TIMEZONE": None, "MEDIA_CATEGORY_RPM": 4}),
        dev,
        session,
    )
    stored = await session.scalar(
        text("SELECT value FROM system_settings WHERE key = 'runtime_settings'")
    )
    # Core and DNS read this JSON object directly.
    assert stored == {"DNS_RATE_LIMIT_RATE": 25.0, "MEDIA_CATEGORY_RPM": 4}
    assert await runtime_settings.load(session) == stored
    rows = {row["key"]: row for row in response.data["settings"]}
    assert rows["SCHOOL_TIMEZONE"]["source"] != "dashboard"
    assert rows["MEDIA_CATEGORY_RPM"]["value"] == 4
