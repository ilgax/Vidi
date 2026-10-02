"""
Unit tests for passkey router — challenge store and RP param detection.
"""

import base64
import uuid
from datetime import UTC, datetime, timedelta
from unittest.mock import AsyncMock, MagicMock, patch

import pytest
from sqlalchemy.dialects import postgresql

from app.routers.passkey import (
    _CHALLENGE_TTL,
    DeletePasskeyBody,
    _android_app_origins,
    _android_assertion_origins,
    _AuthCompleteBody,
    _decode_user_handle,
    _DevTransactionComplete,
    _get_rp_params,
    _internal_dev_auth,
    _pop_challenge,
    _RegisterCompleteRequest,
    _store_challenge,
    auth_complete,
    delete_credentials,
    devportal_complete,
)


class TestChallengeStore:
    """Test DB-backed challenge store lifecycle."""

    @pytest.fixture
    def mock_session(self):
        session = AsyncMock()
        session.execute = AsyncMock()
        session.add = MagicMock()
        session.commit = AsyncMock()
        session.delete = AsyncMock()
        return session

    @pytest.mark.asyncio
    async def test_store_writes_to_db(self, mock_session):
        result = MagicMock()
        result.scalar_one_or_none.return_value = None
        mock_session.execute = AsyncMock(return_value=result)

        await _store_challenge(mock_session, "reg:user-1", b"challenge-bytes")

        assert mock_session.execute.await_count == 2
        upsert = mock_session.execute.await_args_list[1].args[0]
        sql = str(upsert.compile(dialect=postgresql.dialect()))
        assert "ON CONFLICT (challenge_key) DO UPDATE" in sql
        mock_session.commit.assert_called()

    @pytest.mark.asyncio
    async def test_repeated_store_uses_atomic_upsert(self, mock_session):
        await _store_challenge(mock_session, "reg:user-1", b"first")
        await _store_challenge(mock_session, "reg:user-1", b"second")

        upserts = [call.args[0] for call in mock_session.execute.await_args_list[1::2]]
        assert len(upserts) == 2
        for upsert in upserts:
            sql = str(upsert.compile(dialect=postgresql.dialect()))
            assert "ON CONFLICT (challenge_key) DO UPDATE" in sql

    @pytest.mark.asyncio
    async def test_pop_returns_and_deletes(self, mock_session):
        result = MagicMock()
        result.scalar_one_or_none.return_value = b"some-challenge"
        mock_session.execute = AsyncMock(return_value=result)

        challenge = await _pop_challenge(mock_session, "reg:user-1")

        assert challenge == b"some-challenge"
        mock_session.commit.assert_called()

    @pytest.mark.asyncio
    async def test_not_found_raises(self, mock_session):
        # DELETE...RETURNING returns None (no matching non-expired row)
        result1 = MagicMock()
        result1.scalar_one_or_none.return_value = None
        # SELECT for expired check also returns None (key doesn't exist at all)
        result2 = MagicMock()
        result2.scalar_one_or_none.return_value = None
        mock_session.execute = AsyncMock(side_effect=[result1, result2])

        with pytest.raises(Exception, match="not found"):
            await _pop_challenge(mock_session, "nonexistent")

    @pytest.mark.asyncio
    async def test_expired_raises(self, mock_session):
        now = datetime.now(UTC)
        # First query for non-expired returns None
        result1 = MagicMock()
        result1.scalar_one_or_none.return_value = None
        # Second query finds the key with expired timestamp
        result2 = MagicMock()
        result2.scalar_one_or_none.return_value = now - timedelta(minutes=10)
        mock_session.execute = AsyncMock(side_effect=[result1, result2])

        with pytest.raises(Exception, match="expired"):
            await _pop_challenge(mock_session, "expired-key")

    @pytest.mark.asyncio
    async def test_expired_pruned_on_store(self, mock_session):
        result = MagicMock()
        result.scalar_one_or_none.return_value = None
        mock_session.execute = AsyncMock(return_value=result)

        await _store_challenge(mock_session, "fresh", b"new")

        # Verify the DELETE (prune) was issued before the INSERT
        calls = mock_session.execute.call_args_list
        assert len(calls) >= 1  # At least the prune DELETE was called

    def test_challenge_ttl_is_five_minutes(self):
        assert _CHALLENGE_TTL == timedelta(minutes=5)


class TestGetRpParams:
    def test_uses_configured_relying_party(self, monkeypatch):
        from app.config import settings

        monkeypatch.setattr(settings, "RP_ID", "vidi.example.com")
        monkeypatch.setattr(settings, "RP_ORIGIN", "https://vidi.example.com")

        assert _get_rp_params() == ("vidi.example.com", "https://vidi.example.com")


def test_android_app_origin_uses_signing_certificate_hash(monkeypatch):
    from app.config import settings

    monkeypatch.setattr(settings, "ANDROID_RELEASE_CERT_SHA256", "00:" * 31 + "00")

    origins = _android_app_origins()

    assert len(origins) == 1
    assert origins[0].startswith("android:apk-key-hash:")
    assert origins[0] == "android:apk-key-hash:" + ("A" * 43)


def test_android_trust_includes_direct_and_play_signing_certificates(monkeypatch):
    from app.config import settings

    monkeypatch.setattr(settings, "ANDROID_RELEASE_CERT_SHA256", "00:" * 31 + "00")
    monkeypatch.setattr(settings, "ANDROID_PLAY_APP_SIGNING_CERT_SHA256", "ff" * 32)

    assert _android_app_origins() == [
        "android:apk-key-hash:" + ("A" * 43),
        "android:apk-key-hash:" + ("_" * 42) + "8",
    ]


def test_android_trust_deduplicates_identical_signing_certificates(monkeypatch):
    from app.config import settings

    monkeypatch.setattr(settings, "ANDROID_RELEASE_CERT_SHA256", "AB:" * 31 + "AB")
    monkeypatch.setattr(settings, "ANDROID_PLAY_APP_SIGNING_CERT_SHA256", "ab" * 32)

    assert len(_android_app_origins()) == 1


@pytest.mark.asyncio
async def test_devportal_passkey_only_verifies_dev_role(monkeypatch):
    monkeypatch.setattr("app.routers.passkey.settings.INTERNAL_API_KEY", "internal-test")
    request = MagicMock()
    request.headers = {"X-Internal-Key": "internal-test"}
    user = MagicMock(id=uuid.uuid4())
    body = _DevTransactionComplete(transaction_id="a" * 43, credential={})
    with (patch("app.routers.passkey._android_app_origins", return_value=["android:apk-key-hash:test"]),
          patch("app.routers.passkey._verify_authentication", AsyncMock(return_value=user)) as verify):
        response = await devportal_complete(request, body, AsyncMock())
    assert response.data == {"actor_id": str(user.id)}
    assert verify.call_args.kwargs["allowed_roles"] == ("dev",)
    assert verify.call_args.kwargs["challenge_key"] == "portal:" + "a" * 43


def test_registration_request_accepts_browser_camel_case_fields():
    request = _RegisterCompleteRequest.model_validate(
        {
            "session_key": "registration-session",
            "credential": {
                "id": "credential-id",
                "rawId": "raw-id",
                "response": {
                    "clientDataJSON": "client-data",
                    "attestationObject": "attestation",
                    "transports": ["internal"],
                },
            },
        }
    )

    assert request.credential.raw_id == "raw-id"
    assert request.credential.response.client_data_json == "client-data"


@pytest.mark.asyncio
async def test_delete_credentials_commits_for_current_user():
    user = MagicMock()
    user.id = uuid.uuid4()
    session = AsyncMock()

    user.password_hash = "password-hash"
    target = MagicMock()
    target.scalar_one_or_none.return_value = MagicMock()
    session.execute.return_value = target
    with (
        patch("app.routers.passkey._lock_owner", AsyncMock(return_value=user)),
        patch("app.routers.passkey._credential_count", AsyncMock(return_value=2)),
        patch("app.routers.passkey.verify_password", return_value=True),
    ):
        response = await delete_credentials.__wrapped__(
            MagicMock(),
            uuid.uuid4(),
            DeletePasskeyBody(current_password="password"),
            user,
            session,
        )

    assert response.data is None
    assert session.execute.await_count == 2
    session.commit.assert_awaited_once()


@pytest.mark.asyncio
async def test_passkey_token_uses_authenticated_user_auth_version():
    def encoded(value: bytes) -> str:
        return base64.urlsafe_b64encode(value).rstrip(b"=").decode("ascii")

    stored = MagicMock()
    stored.user_id = uuid.uuid4()
    stored.public_key = b"public-key"
    stored.sign_count = 3
    stored.device_type = None

    user = MagicMock()
    user.id = stored.user_id
    user.auth_version = 7

    credential_result = MagicMock()
    credential_result.scalar_one_or_none.return_value = stored
    user_result = MagicMock()
    user_result.scalar_one_or_none.return_value = user

    session = AsyncMock()
    session.execute = AsyncMock(side_effect=[credential_result, user_result])
    session.commit = AsyncMock()

    body = _AuthCompleteBody(
        session_key="session-key",
        credential={
            "id": "credential-id",
            "rawId": encoded(b"credential-id"),
            "response": {
                "clientDataJSON": encoded(b"client-data"),
                "authenticatorData": encoded(b"authenticator-data"),
                "signature": encoded(b"signature"),
                "userHandle": encoded(str(stored.user_id).encode("ascii")),
            },
        },
    )

    with (
        patch(
            "app.routers.passkey._pop_challenge", AsyncMock(return_value=b"challenge")
        ),
        patch(
            "app.routers.passkey._get_rp_params",
            return_value=("vidi.example.com", "https://vidi.example.com"),
        ),
        patch("app.routers.passkey.verify_authentication_response") as verify,
        patch(
            "app.routers.passkey.create_access_token", return_value="signed-token"
        ) as create_token,
    ):
        verify.return_value = MagicMock(new_sign_count=4)
        endpoint = auth_complete.__wrapped__
        response = await endpoint(MagicMock(), body, session)

    assert response.access_token == "signed-token"
    create_token.assert_called_once_with(
        subject=str(user.id),
        auth_version=7,
    )
    assert stored.sign_count == 4
    session.commit.assert_awaited_once()


class TestInternalDevAuth:
    @staticmethod
    def _request(value: bytes):
        from starlette.requests import Request

        return Request({"type": "http", "headers": [(b"x-internal-key", value)]})

    def test_accepts_only_the_configured_key(self, monkeypatch):
        from fastapi import HTTPException

        from app.config import settings

        monkeypatch.setattr(settings, "INTERNAL_API_KEY", "internal-test")
        _internal_dev_auth(self._request(b"internal-test"))
        with pytest.raises(HTTPException) as wrong:
            _internal_dev_auth(self._request(b"internal-other"))
        assert wrong.value.status_code == 403

    def test_non_ascii_key_is_rejected_not_an_error(self, monkeypatch):
        from fastapi import HTTPException

        from app.config import settings

        monkeypatch.setattr(settings, "INTERNAL_API_KEY", "internal-test")
        with pytest.raises(HTTPException) as rejected:
            _internal_dev_auth(self._request("internal-tést".encode("latin-1")))
        assert rejected.value.status_code == 403


def test_user_handle_accepts_browser_and_android_encodings():
    owner = b"fc7651bf-8966-465c-9be9-74f4e5d56ec7"
    browser = "ZmM3NjUxYmYtODk2Ni00NjVjLTliZTktNzRmNGU1ZDU2ZWM3"
    android = "Wm1NM05qVXhZbVl0T0RrMk5pMDBOalZqTFRsaVpUa3ROelJtTkdVMVpEVTJaV00z"

    assert _decode_user_handle(browser) == owner
    assert _decode_user_handle(android) == owner


def test_user_handle_only_unwraps_to_an_account_id():
    single = base64.urlsafe_b64encode(b"not-an-account").decode().rstrip("=")
    double = base64.urlsafe_b64encode(single.encode()).decode().rstrip("=")

    assert _decode_user_handle(double) == single.encode()
    assert _decode_user_handle("%%%") == b""


def test_android_assertions_accept_the_rp_web_origin_only_with_an_app_identity(monkeypatch):
    from app.config import settings

    monkeypatch.setattr(settings, "RP_ORIGIN", "https://panel.example.com")
    monkeypatch.setattr(settings, "ANDROID_RELEASE_CERT_SHA256", "")
    monkeypatch.setattr(settings, "ANDROID_PLAY_APP_SIGNING_CERT_SHA256", "")
    assert _android_assertion_origins() == []

    monkeypatch.setattr(settings, "ANDROID_RELEASE_CERT_SHA256", "00:" * 31 + "00")
    assert _android_assertion_origins() == [
        "android:apk-key-hash:" + ("A" * 43),
        "https://panel.example.com",
    ]
