"""Designation/revocation exercise existing real registrations and migrations."""

import base64

import pytest
from alembic.migration import MigrationContext
from alembic.operations import Operations
from cryptography.hazmat.primitives import serialization
from sqlalchemy import text

from app.config import settings
from app.models.audit_event import AuditEvent
from tests.test_passkey_postgres import (
    Authenticator,
    headers,
    migration,
    passkey_db,
    register,
)

assert passkey_db


async def schema(db):
    async with db["engine"].begin() as connection:
        await connection.run_sync(lambda sync: AuditEvent.__table__.create(sync))

        def apply(sync):
            module = migration("73d1fa2b5e84_secure_lock_override.py")
            module.op = Operations(MigrationContext.configure(sync))
            module.upgrade()

        await connection.run_sync(apply)


async def designate(db, reference, other=True, **extra):
    return await db["client"].put(
        "/api/auth/passkey/secure-lock-credential",
        headers={**headers(db, other), **extra},
        json={"credential_id": reference},
    )


async def snapshot(db):
    response = await db["client"].post(
        "/api/auth/passkey/internal/devportal/local-verifier",
        headers={"X-Internal-Key": "internal-test"},
        json={},
    )
    assert response.status_code == 200, response.text
    return response.json()["data"]


@pytest.mark.asyncio
async def test_only_explicit_key_is_synchronized_and_delete_revokes(
    passkey_db, monkeypatch
):
    db = passkey_db
    await schema(db)
    monkeypatch.setattr(settings, "INTERNAL_API_KEY", "internal-test")
    monkeypatch.setattr(settings, "ANDROID_RELEASE_CERT_SHA256", "12" * 32)
    first, second = Authenticator(), Authenticator()
    for key in (first, second):
        assert (await register(db, key, other=True)).status_code == 200
    keys = (
        await db["client"].get(
            "/api/auth/passkey/credentials", headers=headers(db, True)
        )
    ).json()["data"]
    assert (await snapshot(db))["verifier"] is None
    current = await db["client"].get(
        "/api/auth/passkey/secure-lock-credential", headers=headers(db, True)
    )
    assert current.json()["data"]["credential_id"] is None
    assert (await designate(db, keys[0]["id"])).status_code == 200
    current = await db["client"].get(
        "/api/auth/passkey/secure-lock-credential", headers=headers(db, True)
    )
    assert current.json()["data"]["credential_id"] == keys[0]["id"]
    authorized = await snapshot(db)
    verifier = authorized["verifier"]
    assert verifier["credential_reference"] == keys[0]["id"]
    public = serialization.load_der_public_key(
        base64.urlsafe_b64decode(verifier["public_key_spki"] + "==")
    )
    assert public.public_numbers() == first.private_key.public_key().public_numbers()
    assert verifier["algorithm"] == -7
    assert verifier["rp_id"] == settings.RP_ID
    assert "name" not in verifier and "access_token" not in verifier
    # Rotation chooses exactly the other registered key without registration.
    assert (await designate(db, keys[1]["id"])).status_code == 200
    rotated = await snapshot(db)
    assert rotated["version"] > authorized["version"]
    assert rotated["verifier"]["credential_reference"] == keys[1]["id"]
    async with db["factory"]() as session:
        await session.execute(
            text("DELETE FROM passkey_credentials WHERE id=:id"), {"id": keys[1]["id"]}
        )
        await session.commit()
    revoked = await snapshot(db)
    assert revoked["version"] > rotated["version"]
    assert revoked["verifier"] is None
    # Other developer credentials remain registered but are not substituted.
    assert (
        len(
            (
                await db["client"].get(
                    "/api/auth/passkey/credentials", headers=headers(db, True)
                )
            ).json()["data"]
        )
        == 1
    )


@pytest.mark.asyncio
async def test_designation_requires_actual_developer_and_own_key(
    passkey_db, monkeypatch
):
    db = passkey_db
    await schema(db)
    monkeypatch.setattr(settings, "INTERNAL_API_KEY", "internal-test")
    monkeypatch.setattr(settings, "ANDROID_RELEASE_CERT_SHA256", "12" * 32)
    assert (await designate(db, str(db["legacy_id"]))).status_code == 404
    assert (await designate(db, str(db["legacy_id"]), other=False)).status_code == 403
    assert (
        await designate(db, None, **{"X-Impersonate": str(db["owner"])})
    ).status_code == 403
    assert (
        await db["client"].post(
            "/api/auth/passkey/internal/devportal/local-verifier", json={}
        )
    ).status_code == 403
    key = Authenticator()
    assert (await register(db, key, other=True)).status_code == 200
    reference = (
        await db["client"].get(
            "/api/auth/passkey/credentials", headers=headers(db, True)
        )
    ).json()["data"][0]["id"]
    assert (await designate(db, reference)).status_code == 200
    original = await snapshot(db)
    async with db["factory"]() as session:
        await session.execute(
            text("UPDATE users SET is_active=false WHERE id=:id"), {"id": db["other"]}
        )
        await session.commit()
    revoked = await snapshot(db)
    assert revoked["version"] > original["version"]
    assert revoked["verifier"] is None


@pytest.mark.asyncio
async def test_explicit_removal_and_unsupported_key_fail_closed(
    passkey_db, monkeypatch
):
    db = passkey_db
    await schema(db)
    monkeypatch.setattr(settings, "INTERNAL_API_KEY", "internal-test")
    monkeypatch.setattr(settings, "ANDROID_RELEASE_CERT_SHA256", "12" * 32)
    key = Authenticator()
    assert (await register(db, key, other=True)).status_code == 200
    reference = (
        await db["client"].get(
            "/api/auth/passkey/credentials", headers=headers(db, True)
        )
    ).json()["data"][0]["id"]
    assert (await designate(db, reference)).status_code == 200
    assert (await designate(db, None)).status_code == 200
    assert (await snapshot(db))["verifier"] is None
    async with db["factory"]() as session:
        await session.execute(
            text("UPDATE passkey_credentials SET public_key=:key WHERE id=:id"),
            {"key": b"malformed", "id": reference},
        )
        await session.commit()
    assert (await designate(db, reference)).status_code == 422
    assert (await snapshot(db))["verifier"] is None
