"""Real signatures, existing credentials, and separate scoped ceremonies."""

import hashlib
import json
import secrets

import pytest
from alembic.migration import MigrationContext
from alembic.operations import Operations
from sqlalchemy import text

from app.config import settings
from app.core.security import verify_token
from app.models.audit_event import AuditEvent
from app.routers.passkey import _android_app_origins
from tests.test_passkey_postgres import (
    Authenticator,
    b64,
    headers,
    login,
    migration,
    passkey_db,
    register,
)

# Pytest discovers the imported fixture.
assert passkey_db


class AndroidAuthenticator(Authenticator):
    origin = None

    def client_data(self, challenge, ceremony):
        return json.dumps(
            {
                "type": ceremony,
                "challenge": challenge,
                "origin": self.origin or settings.RP_ORIGIN,
            }
        ).encode()


async def scoped_schema(db):
    async with db["engine"].begin() as conn:
        await conn.run_sync(lambda sync: AuditEvent.__table__.create(sync))
        await conn.execute(
            text(
                "CREATE TABLE devices(id uuid PRIMARY KEY, dev_portal_blocked boolean NOT NULL DEFAULT false, removed_at timestamptz)"
            )
        )

        def apply(sync):
            module = migration("62c0e91a4d73_developer_controls.py")
            module.op = Operations(MigrationContext.configure(sync))
            module.upgrade()

        await conn.run_sync(apply)


async def portal_begin(db):
    transaction = secrets.token_urlsafe(32)
    response = await db["client"].post(
        "/api/auth/passkey/internal/devportal/begin",
        headers={"X-Internal-Key": "internal-test"},
        json={"transaction_id": transaction},
    )
    assert response.status_code == 200, response.text
    begin = response.json()["data"]
    assert begin["options"]["userVerification"] == "required"
    assert begin["options"]["rpId"] == settings.RP_ID
    return {**begin, "session_key": transaction}


async def portal_complete(db, key, user, *, flags=None):
    begin = await portal_begin(db)
    assertion = key.assertion(begin, user, flags=flags)
    body = {
        "transaction_id": begin["session_key"],
        "credential": assertion["credential"],
    }
    response = await db["client"].post(
        "/api/auth/passkey/internal/devportal/complete",
        headers={"X-Internal-Key": "internal-test"},
        json=body,
    )
    return response, body


@pytest.mark.asyncio
async def test_android_existing_dev_credential_scope_uv_origin_replay(
    passkey_db, monkeypatch
):
    db = passkey_db
    monkeypatch.setattr(settings, "INTERNAL_API_KEY", "internal-test")
    monkeypatch.setattr(settings, "ANDROID_RELEASE_CERT_SHA256", "12:" * 31 + "12")
    key = AndroidAuthenticator()
    assert (await register(db, key, other=True)).status_code == 200
    # The exact same credential still signs in to the browser.
    assert (await login(db, key, db["other"])).status_code == 200
    key.origin = _android_app_origins()[0]
    response, body = await portal_complete(db, key, db["other"])
    assert response.status_code == 200, response.text
    assert response.json()["data"] == {"actor_id": str(db["other"])}
    assert "access_token" not in response.text
    replay = await db["client"].post(
        "/api/auth/passkey/internal/devportal/complete",
        headers={"X-Internal-Key": "internal-test"},
        json=body,
    )
    assert replay.status_code == 400
    # No general login or different namespace may consume this ceremony.
    reused = await db["client"].post(
        "/api/auth/passkey/auth/complete",
        json={"session_key": body["transaction_id"], "credential": body["credential"]},
    )
    assert reused.status_code == 400
    assert (await portal_complete(db, key, db["other"], flags=0x01))[
        0
    ].status_code == 401
    assert (await portal_complete(db, key, db["owner"]))[0].status_code == 401
    key.origin = "android:apk-key-hash:untrusted-debug-certificate"
    assert (await portal_complete(db, key, db["other"]))[0].status_code == 401
    key.origin = _android_app_origins()[0]
    async with db["factory"]() as session:
        await session.execute(
            text("UPDATE users SET is_active=false WHERE id=:id"), {"id": db["other"]}
        )
        await session.commit()
    assert (await portal_complete(db, key, db["other"]))[0].status_code == 401
    unauthorized = await db["client"].post(
        "/api/auth/passkey/internal/devportal/begin",
        json={"transaction_id": secrets.token_urlsafe(32)},
    )
    assert unauthorized.status_code == 403


@pytest.mark.asyncio
async def test_android_ceremony_names_active_developer_credentials(
    passkey_db, monkeypatch
):
    # Android only offers security-key credentials it is asked for by ID.
    db = passkey_db
    monkeypatch.setattr(settings, "INTERNAL_API_KEY", "internal-test")
    monkeypatch.setattr(settings, "ANDROID_RELEASE_CERT_SHA256", "12:" * 31 + "12")
    developer, teacher = AndroidAuthenticator(), AndroidAuthenticator()
    assert (await register(db, developer, other=True)).status_code == 200
    assert (await register(db, teacher)).status_code == 200
    assert (await portal_begin(db))["options"]["allowCredentials"] == [
        {"id": b64(developer.id), "type": "public-key", "transports": ["internal"]}
    ]
    developer.origin = _android_app_origins()[0]
    assert (await portal_complete(db, developer, db["other"]))[0].status_code == 200
    async with db["factory"]() as session:
        await session.execute(
            text("UPDATE users SET is_active=false WHERE id=:id"), {"id": db["other"]}
        )
        await session.commit()
    assert (await portal_begin(db))["options"]["allowCredentials"] == []


@pytest.mark.asyncio
async def test_teacher_passkey_cannot_satisfy_android_factor(passkey_db, monkeypatch):
    db = passkey_db
    monkeypatch.setattr(settings, "INTERNAL_API_KEY", "internal-test")
    monkeypatch.setattr(settings, "ANDROID_RELEASE_CERT_SHA256", "12:" * 31 + "12")
    key = AndroidAuthenticator()
    assert (await register(db, key)).status_code == 200
    key.origin = _android_app_origins()[0]
    assert (await portal_complete(db, key, db["owner"]))[0].status_code == 401


@pytest.mark.asyncio
async def test_remote_elevation_bound_to_developer_login_and_single_use_challenge(
    passkey_db,
):
    db = passkey_db
    await scoped_schema(db)
    key = Authenticator()
    assert (await register(db, key, other=True)).status_code == 200
    login_headers = headers(db, other=True)
    begin = await db["client"].post(
        "/api/auth/passkey/elevation/begin", headers=login_headers
    )
    assert begin.status_code == 200, begin.text
    body = key.assertion(begin.json()["data"], db["other"])
    response = await db["client"].post(
        "/api/auth/passkey/elevation/complete", headers=login_headers, json=body
    )
    assert response.status_code == 200, response.text
    token = response.json()["data"]["elevation"]
    assert verify_token(token) is None
    assert response.json()["data"]["purpose"] == "remote_dev_controls"
    async with db["factory"]() as session:
        row = (
            await session.execute(
                text(
                    "SELECT user_id,purpose,login_hash,auth_version,expires_at-now() AS remaining FROM dev_control_elevations WHERE token_hash=:hash"
                ),
                {"hash": hashlib.sha256(token.encode()).hexdigest()},
            )
        ).one()
        assert row.user_id == db["other"] and row.auth_version == 2
        assert row.purpose == "remote_dev_controls"
        assert (
            row.login_hash
            == hashlib.sha256(login_headers["Authorization"].encode()).hexdigest()
        )
        assert 0 < row.remaining.total_seconds() <= 300
    replay = await db["client"].post(
        "/api/auth/passkey/elevation/complete", headers=login_headers, json=body
    )
    assert replay.status_code == 400
    teacher = await db["client"].post(
        "/api/auth/passkey/elevation/begin", headers=headers(db)
    )
    assert teacher.status_code == 403
    impersonation = await db["client"].post(
        "/api/auth/passkey/elevation/begin",
        headers={**login_headers, "X-Impersonate": str(db["owner"])},
    )
    assert impersonation.status_code == 403
