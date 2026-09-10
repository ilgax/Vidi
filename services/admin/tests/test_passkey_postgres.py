"""Real PostgreSQL and cryptographic WebAuthn ceremonies (no verifier mocks).

VIDI_TEST_POSTGRES_URL enables these tests locally and in the existing Admin CI
job. Each test uses an isolated schema, including the additive migration.
"""

import asyncio
import base64
import hashlib
import importlib.util
import json
import os
import uuid
from datetime import UTC, datetime, timedelta
from pathlib import Path
from unittest.mock import MagicMock

import asyncpg
import cbor2
import httpx
import pytest
from alembic.migration import MigrationContext
from alembic.operations import Operations
from cryptography.hazmat.primitives import hashes
from cryptography.hazmat.primitives.asymmetric import ec
from fastapi import FastAPI
from sqlalchemy import select, text
from sqlalchemy.ext.asyncio import async_sessionmaker, create_async_engine

from app.config import settings
from app.core.limiter import limiter
from app.core.security import create_access_token, hash_password, verify_token
from app.database import Base, get_session
from app.models import PasskeyChallenge, PasskeyCredential, User
from app.routers.passkey import router

PASSWORD = "test-passkey-password"
PASSWORD_HASH = hash_password(PASSWORD)
METADATA_COLUMNS = {"name", "transports", "device_type", "backed_up", "last_used_at"}


def b64(value):
    return base64.urlsafe_b64encode(value).rstrip(b"=").decode()


def migration(filename):
    path = Path(__file__).resolve().parents[1] / "alembic/versions" / filename
    spec = importlib.util.spec_from_file_location("passkey_test_migration", path)
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module


class Authenticator:
    """Independent ES256 key, ID and counter, signing actual WebAuthn messages."""

    def __init__(self, flags=0x05):
        self.id = os.urandom(32)
        self.private_key = ec.generate_private_key(ec.SECP256R1())
        self.count = 0
        self.flags = flags
        pub = self.private_key.public_key().public_numbers()
        self.public_key = cbor2.dumps(
            {1: 2, 3: -7, -1: 1, -2: pub.x.to_bytes(32), -3: pub.y.to_bytes(32)}
        )

    def client_data(self, challenge, ceremony):
        return json.dumps(
            {"type": ceremony, "challenge": challenge, "origin": settings.RP_ORIGIN}
        ).encode()

    def registration(self, begin, **overrides):
        client_data = self.client_data(begin["options"]["challenge"], "webauthn.create")
        auth_data = (
            hashlib.sha256(settings.RP_ID.encode()).digest()
            + bytes([self.flags | 0x40])
            + self.count.to_bytes(4)
            + bytes(16)
            + len(self.id).to_bytes(2)
            + self.id
            + self.public_key
        )
        body = {
            "session_key": begin["session_key"],
            "credential": {
                "id": b64(self.id),
                "rawId": b64(self.id),
                "response": {
                    "clientDataJSON": b64(client_data),
                    "attestationObject": b64(
                        cbor2.dumps(
                            {"fmt": "none", "attStmt": {}, "authData": auth_data}
                        )
                    ),
                    "transports": ["internal"],
                },
            },
        }
        body.update(overrides)
        return body

    def assertion(self, begin, user_id, *, count=None, flags=None):
        self.count = self.count + 1 if count is None else count
        client_data = self.client_data(begin["options"]["challenge"], "webauthn.get")
        auth_data = (
            hashlib.sha256(settings.RP_ID.encode()).digest()
            + bytes([self.flags if flags is None else flags])
            + self.count.to_bytes(4)
        )
        signature = self.private_key.sign(
            auth_data + hashlib.sha256(client_data).digest(), ec.ECDSA(hashes.SHA256())
        )
        return {
            "session_key": begin["session_key"],
            "credential": {
                "id": b64(self.id),
                "rawId": b64(self.id),
                "response": {
                    "clientDataJSON": b64(client_data),
                    "authenticatorData": b64(auth_data),
                    "signature": b64(signature),
                    "userHandle": b64(str(user_id).encode()),
                },
            },
        }


@pytest.fixture
async def passkey_db(monkeypatch):
    url = os.getenv("VIDI_TEST_POSTGRES_URL")
    if not url:
        pytest.skip("VIDI_TEST_POSTGRES_URL is required for passkey integration")
    schema = "passkeys_" + uuid.uuid4().hex
    connection = await asyncpg.connect(url)
    await connection.execute(f'CREATE SCHEMA "{schema}"')
    engine = create_async_engine(
        url.replace("postgres://", "postgresql://").replace(
            "postgresql://", "postgresql+asyncpg://"
        ),
        connect_args={"server_settings": {"search_path": schema}},
    )
    owner_id, other_id = uuid.uuid4(), uuid.uuid4()
    legacy = Authenticator()
    legacy.count = 7
    legacy_id = uuid.uuid4()
    created = datetime(2026, 1, 1, tzinfo=UTC)
    upgrade = migration("e3f4a5b6c7d8_passkey_management.py")
    try:
        async with engine.begin() as conn:

            def old_schema(sync):
                Base.metadata.create_all(
                    sync, tables=[User.__table__, PasskeyChallenge.__table__]
                )
                operations = Operations(MigrationContext.configure(sync))
                initial = migration("cac59d3a4b71_v1_initial.py")
                initial.op = MagicMock()
                initial.op.create_table.side_effect = lambda table, *args, **kw: (
                    operations.create_table(table, *args, **kw)
                    if table == "passkey_credentials"
                    else None
                )
                initial.upgrade()
                # The existing audit migration installed this cascade and index.
                operations.drop_constraint(
                    "passkey_credentials_user_id_fkey",
                    "passkey_credentials",
                    type_="foreignkey",
                )
                operations.create_foreign_key(
                    "passkey_credentials_user_id_fkey",
                    "passkey_credentials",
                    "users",
                    ["user_id"],
                    ["id"],
                    ondelete="CASCADE",
                )
                operations.create_index(
                    "ix_passkey_credentials_user_id", "passkey_credentials", ["user_id"]
                )

            await conn.run_sync(old_schema)
            await conn.execute(
                User.__table__.insert(),
                [
                    {
                        "id": owner_id,
                        "name": "owner",
                        "role": "teacher",
                        "password_hash": PASSWORD_HASH,
                        "auth_version": 4,
                    },
                    {
                        "id": other_id,
                        "name": "other",
                        "role": "dev",
                        "password_hash": PASSWORD_HASH,
                        "auth_version": 2,
                    },
                ],
            )
            await conn.execute(
                text("""INSERT INTO passkey_credentials
                (id,user_id,credential_id,public_key,sign_count,aaguid,created_at)
                VALUES (:id,:user_id,:credential_id,:public_key,7,'legacy-aaguid',:created)"""),
                {
                    "id": legacy_id,
                    "user_id": owner_id,
                    "credential_id": legacy.id,
                    "public_key": legacy.public_key,
                    "created": created,
                },
            )

            def migrate(sync):
                upgrade.op = Operations(MigrationContext.configure(sync))
                upgrade.upgrade()

            await conn.run_sync(migrate)
        factory = async_sessionmaker(engine, expire_on_commit=False)
        app = FastAPI()
        app.include_router(router)

        async def db_session():
            async with factory() as session:
                yield session

        app.dependency_overrides[get_session] = db_session
        monkeypatch.setattr(limiter, "enabled", False)
        transport = httpx.ASGITransport(app=app)
        async with httpx.AsyncClient(
            transport=transport, base_url="https://test"
        ) as client:
            yield {
                "client": client,
                "factory": factory,
                "engine": engine,
                "owner": owner_id,
                "other": other_id,
                "legacy": legacy,
                "legacy_id": legacy_id,
                "created": created,
                "migration": upgrade,
            }
    finally:
        await engine.dispose()
        await connection.execute(f'DROP SCHEMA "{schema}" CASCADE')
        await connection.close()


def headers(db, other=False):
    return {
        "Authorization": "Bearer "
        + create_access_token(
            str(db["other" if other else "owner"]), auth_version=2 if other else 4
        )
    }


async def begin_registration(db, other=False):
    response = await db["client"].post(
        "/api/auth/passkey/register/begin", headers=headers(db, other)
    )
    assert response.status_code == 200, response.text
    return response.json()["data"]


async def register(db, key, other=False, **extra):
    begin = await begin_registration(db, other)
    return await db["client"].post(
        "/api/auth/passkey/register/complete",
        headers=headers(db, other),
        json=key.registration(begin, **extra),
    )


async def login(db, key, user_id=None, **kwargs):
    begin = await db["client"].post("/api/auth/passkey/auth/begin")
    body = key.assertion(begin.json()["data"], user_id or db["owner"], **kwargs)
    return await db["client"].post("/api/auth/passkey/auth/complete", json=body)


async def listing(db, other=False):
    response = await db["client"].get(
        "/api/auth/passkey/credentials", headers=headers(db, other)
    )
    assert response.status_code == 200, response.text
    return response.json()["data"]


async def remove(db, credential_id, password=PASSWORD, other=False):
    return await db["client"].request(
        "DELETE",
        f"/api/auth/passkey/credentials/{credential_id}",
        headers=headers(db, other),
        json={"current_password": password},
    )


async def test_migration_preserves_existing_credential_and_login(passkey_db):
    db = passkey_db
    async with db["factory"]() as session:
        key = await session.get(PasskeyCredential, db["legacy_id"])
        assert key.user_id == db["owner"]
        assert key.credential_id == db["legacy"].id
        assert key.public_key == db["legacy"].public_key
        assert key.sign_count == 7 and key.aaguid == "legacy-aaguid"
        assert key.created_at == db["created"]
        assert key.name == "Passkey" and key.transports == []
        assert (
            key.last_used_at is None
            and key.device_type is None
            and key.backed_up is None
        )
    response = await login(db, db["legacy"])
    assert response.status_code == 200, response.text
    token = verify_token(response.json()["access_token"])
    assert token["sub"] == str(db["owner"]) and token["ver"] == 4
    # Downgrade/upgrade preserves credentials and the updated counter as well.
    async with db["engine"].begin() as conn:

        def cycle(sync):
            db["migration"].op = Operations(MigrationContext.configure(sync))
            db["migration"].downgrade()
            db["migration"].upgrade()

        await conn.run_sync(cycle)
    assert (await login(db, db["legacy"])).status_code == 200


@pytest.mark.parametrize("remove_first", [True, False])
async def test_two_new_keys_independent_login_state_rename_and_removal(
    passkey_db, remove_first
):
    db = passkey_db
    a, b = Authenticator(), Authenticator(flags=0x1D)
    assert (await register(db, a, name="  Work laptop  ")).status_code == 200
    assert (await register(db, b)).status_code == 200
    entries = await listing(db)
    assert len(entries) == 3
    assert entries[1]["name"] == "Work laptop" and entries[2]["name"] == "Passkey"
    assert set(entries[0]) == {
        "id",
        "name",
        "created_at",
        "last_used_at",
        "transports",
        "device_type",
    }
    assert (await login(db, a, count=42)).status_code == 200
    after_a = await listing(db)
    assert after_a[1]["last_used_at"] is not None
    assert after_a[0]["last_used_at"] is None and after_a[2]["last_used_at"] is None
    assert (await login(db, b, count=1)).status_code == 200
    assert (await listing(db))[1]["last_used_at"] == after_a[1]["last_used_at"]
    async with db["factory"]() as session:
        rows = (await session.scalars(select(PasskeyCredential))).all()
        by_id = {row.credential_id: row for row in rows}
        assert by_id[a.id].sign_count == 42 and by_id[b.id].sign_count == 1
        assert by_id[b.id].backed_up is True and by_id[a.id].backed_up is False
    response = await db["client"].patch(
        f"/api/auth/passkey/credentials/{entries[1]['id']}",
        headers=headers(db),
        json={"name": "My laptop"},
    )
    assert (
        response.status_code == 200 and response.json()["data"]["name"] == "My laptop"
    )
    deleted, survivor = (a, b) if remove_first else (b, a)
    target = entries[1 if remove_first else 2]["id"]
    assert (await remove(db, target)).status_code == 200
    assert len(await listing(db)) == 2
    assert (await login(db, survivor)).status_code == 200
    assert (await login(db, deleted)).status_code == 401
    assert (await login(db, db["legacy"])).status_code == 200


async def test_exclude_duplicate_and_cross_account_reassignment(passkey_db):
    db = passkey_db
    options = (await begin_registration(db))["options"]
    assert [item["id"] for item in options["excludeCredentials"]] == [
        b64(db["legacy"].id)
    ]
    assert (await register(db, db["legacy"])).status_code == 409
    assert (await register(db, db["legacy"], other=True)).status_code == 409
    assert len(await listing(db)) == 1 and await listing(db, other=True) == []
    assert (await login(db, db["legacy"], user_id=db["other"])).status_code == 401
    assert (await login(db, db["legacy"])).status_code == 200


async def test_limit_serializes_concurrent_registrations(passkey_db):
    db = passkey_db
    for _ in range(8):
        assert (await register(db, Authenticator())).status_code == 200
    begins = await asyncio.gather(begin_registration(db), begin_registration(db))
    responses = await asyncio.gather(
        *[
            db["client"].post(
                "/api/auth/passkey/register/complete",
                headers=headers(db),
                json=Authenticator().registration(begin),
            )
            for begin in begins
        ]
    )
    assert sorted(response.status_code for response in responses) == [200, 409]
    assert len(await listing(db)) == 10
    assert (
        await db["client"].post("/api/auth/passkey/register/begin", headers=headers(db))
    ).status_code == 409
    assert (await login(db, db["legacy"])).status_code == 200


async def test_duplicate_race_across_accounts(passkey_db):
    db = passkey_db
    key = Authenticator()
    begins = await asyncio.gather(
        begin_registration(db), begin_registration(db, other=True)
    )
    responses = await asyncio.gather(
        *[
            db["client"].post(
                "/api/auth/passkey/register/complete",
                headers=headers(db, other=bool(index)),
                json=key.registration(begin),
            )
            for index, begin in enumerate(begins)
        ]
    )
    assert sorted(response.status_code for response in responses) == [200, 409]
    winner = db["owner"] if responses[0].status_code == 200 else db["other"]
    assert (await login(db, key, user_id=winner)).status_code == 200


async def test_final_removal_requires_verified_usable_password_login(passkey_db):
    db = passkey_db
    assert (await remove(db, db["legacy_id"], "wrong-password")).status_code == 422
    async with db["factory"]() as session:
        owner = await session.get(User, db["owner"])
        owner.name = None
        await session.commit()
    assert (await remove(db, db["legacy_id"])).status_code == 409
    assert (await login(db, db["legacy"])).status_code == 200
    async with db["factory"]() as session:
        owner = await session.get(User, db["owner"])
        owner.name = "owner"
        owner.password_hash = "!disabled"
        await session.commit()
    assert (await remove(db, db["legacy_id"])).status_code == 422
    async with db["factory"]() as session:
        owner = await session.get(User, db["owner"])
        owner.password_hash = PASSWORD_HASH
        await session.commit()
    assert (await remove(db, db["legacy_id"])).status_code == 200
    assert await listing(db) == []


async def test_management_ownership_bulk_removal_and_impersonation(passkey_db):
    db = passkey_db
    target = str(db["legacy_id"])
    assert (await remove(db, target, other=True)).status_code == 404
    assert (
        await db["client"].patch(
            f"/api/auth/passkey/credentials/{target}",
            headers=headers(db, True),
            json={"name": "stolen"},
        )
    ).status_code == 404
    assert (
        await db["client"].request(
            "DELETE",
            "/api/auth/passkey/credentials",
            headers=headers(db),
            json={"current_password": PASSWORD},
        )
    ).status_code == 405
    assert (
        await db["client"].request(
            "DELETE", f"/api/auth/passkey/credentials/{target}", headers=headers(db)
        )
    ).status_code == 422
    for method, path, body in [
        ("GET", "/credentials", None),
        ("POST", "/register/begin", None),
        ("POST", "/register/complete", {}),
        ("PATCH", f"/credentials/{target}", {"name": "x"}),
        ("DELETE", f"/credentials/{target}", {"current_password": PASSWORD}),
    ]:
        assert (
            await db["client"].request(method, "/api/auth/passkey" + path, json=body)
        ).status_code == 401
    # Simulate get_current_user returning an impersonated target. The normal
    # dependency would also write an audit record, outside this isolated schema.
    from fastapi import Request

    from app.core.permissions import get_current_user

    async def impersonated(request: Request):
        request.state.auth_user = User(id=db["other"], role="dev")
        return User(id=db["owner"], role="teacher")

    db["client"]._transport.app.dependency_overrides[get_current_user] = impersonated
    assert (
        await db["client"].post(
            "/api/auth/passkey/register/begin", headers=headers(db, True)
        )
    ).status_code == 403


async def test_challenge_binding_expiry_reuse_and_failed_verification(passkey_db):
    db = passkey_db
    key = Authenticator()
    begin = await begin_registration(db)
    body = key.registration(begin, user_id=str(db["other"]))
    assert (
        await db["client"].post(
            "/api/auth/passkey/register/complete", headers=headers(db, True), json=body
        )
    ).status_code == 400
    assert (
        await db["client"].post(
            "/api/auth/passkey/register/complete", headers=headers(db), json=body
        )
    ).status_code == 200
    assert (
        await db["client"].post(
            "/api/auth/passkey/register/complete", headers=headers(db), json=body
        )
    ).status_code == 400
    assert await listing(db, True) == []  # user-supplied user_id ignored
    begin = await begin_registration(db)
    auth_body = key.assertion(begin, db["owner"])
    assert (
        await db["client"].post("/api/auth/passkey/auth/complete", json=auth_body)
    ).status_code == 400
    async with db["factory"]() as session:
        challenge = await session.scalar(
            select(PasskeyChallenge).where(
                PasskeyChallenge.challenge_key.endswith(begin["session_key"])
            )
        )
        challenge.expires_at = datetime.now(UTC) - timedelta(seconds=1)
        await session.commit()
    assert (
        await db["client"].post(
            "/api/auth/passkey/register/complete",
            headers=headers(db),
            json=Authenticator().registration(begin),
        )
    ).status_code == 400
    # A failed signature still consumes the challenge, even though DB state rolls back.
    begin = (await db["client"].post("/api/auth/passkey/auth/begin")).json()["data"]
    body = key.assertion(begin, db["owner"])
    valid_signature = body["credential"]["response"]["signature"]
    body["credential"]["response"]["signature"] = b64(b"invalid")
    assert (
        await db["client"].post("/api/auth/passkey/auth/complete", json=body)
    ).status_code == 401
    body["credential"]["response"]["signature"] = valid_signature
    assert (
        await db["client"].post("/api/auth/passkey/auth/complete", json=body)
    ).status_code == 400


async def test_counter_replay_uv_backup_state_and_malformed_input(passkey_db):
    db = passkey_db
    key = db["legacy"]
    assert (await login(db, key, count=8)).status_code == 200
    assert (await login(db, key, count=8)).status_code == 401
    assert (await login(db, key, flags=0x01)).status_code == 401  # no UV
    assert (await login(db, key, flags=0x1D)).status_code == 401  # changed BE
    assert (await register(db, Authenticator(flags=0x01))).status_code == 400
    begin = (await db["client"].post("/api/auth/passkey/auth/begin")).json()["data"]
    body = key.assertion(begin, db["owner"])
    body["credential"]["rawId"] = "a"
    assert (
        await db["client"].post("/api/auth/passkey/auth/complete", json=body)
    ).status_code == 400
    assert (await login(db, key)).status_code == 200


async def test_concurrent_assertions_and_challenge_replay(passkey_db):
    db = passkey_db
    key = db["legacy"]
    begins = [
        (await db["client"].post("/api/auth/passkey/auth/begin")).json()["data"]
        for _ in range(2)
    ]
    bodies = [key.assertion(begin, db["owner"], count=8) for begin in begins]
    responses = await asyncio.gather(
        *[
            db["client"].post("/api/auth/passkey/auth/complete", json=body)
            for body in bodies
        ]
    )
    assert sorted(response.status_code for response in responses) == [200, 401]
    begin = (await db["client"].post("/api/auth/passkey/auth/begin")).json()["data"]
    body = key.assertion(begin, db["owner"])
    responses = await asyncio.gather(
        *[
            db["client"].post("/api/auth/passkey/auth/complete", json=body)
            for _ in range(2)
        ]
    )
    assert sorted(response.status_code for response in responses) == [200, 400]


async def test_zero_counters_synced_backup_and_account_cascade(passkey_db):
    db = passkey_db
    key = Authenticator(flags=0x0D)
    assert (await register(db, key, other=True)).status_code == 200
    for flags in (0x0D, 0x1D):
        assert (
            await login(db, key, user_id=db["other"], count=0, flags=flags)
        ).status_code == 200
    async with db["factory"]() as session:
        stored = await session.scalar(
            select(PasskeyCredential).where(PasskeyCredential.user_id == db["other"])
        )
        assert stored.backed_up is True
        await session.delete(await session.get(User, db["other"]))
        await session.commit()
    assert (await login(db, key, user_id=db["other"])).status_code == 401
    assert (await login(db, db["legacy"])).status_code == 200


@pytest.mark.parametrize("change", ["inactive", "student", "revoked"])
async def test_role_session_and_registration_revocation(passkey_db, change):
    db = passkey_db
    begin = await begin_registration(db)
    async with db["factory"]() as session:
        user = await session.get(User, db["owner"])
        if change == "inactive":
            user.is_active = False
        elif change == "student":
            user.role = "student"
        else:
            user.auth_version += 1
        await session.commit()
    response = await db["client"].post(
        "/api/auth/passkey/register/complete",
        headers=headers(db),
        json=Authenticator().registration(begin),
    )
    assert response.status_code == (403 if change == "student" else 401)
    if change != "revoked":
        assert (await login(db, db["legacy"])).status_code == 401


@pytest.mark.parametrize("name", ["", "   ", "x" * 101])
async def test_rename_rejects_invalid_names(passkey_db, name):
    db = passkey_db
    response = await db["client"].patch(
        f"/api/auth/passkey/credentials/{db['legacy_id']}",
        headers=headers(db),
        json={"name": name},
    )
    assert response.status_code == 422
    assert (await listing(db))[0]["name"] == "Passkey"
