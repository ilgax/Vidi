"""Tests for auth router — login, me, account update, FCM token."""

from datetime import UTC, datetime
from unittest.mock import AsyncMock, patch

from fastapi import status

from tests.conftest import MockScalarResult, make_user


def set_current_user_override(client, user):
    from app import main as app_module
    from app.core import permissions

    async def mock_get_current_user():
        return user

    app_module.app.dependency_overrides[permissions.get_current_user] = (
        mock_get_current_user
    )


def test_long_password_round_trip_uses_bcrypt_sha256():
    from app.core.security import hash_password, verify_password

    password = "p" * 200
    hashed = hash_password(password)

    assert hashed.startswith("bcrypt-sha256$")
    assert verify_password(password, hashed)
    assert not verify_password(password + "x", hashed)


class TestLogin:
    def test_login_invalid_credentials(self, client, mock_session):
        mock_session.execute = AsyncMock(return_value=MockScalarResult(None))

        response = client.post(
            "/api/auth/login",
            data={"username": "nobody", "password": "wrong"},
        )

        assert response.status_code == status.HTTP_401_UNAUTHORIZED

    @patch("app.routers.auth.verify_password", return_value=True)
    @patch("app.routers.auth.create_access_token", return_value="test-jwt-token-123")
    def test_login_success(
        self, mock_create_token, mock_verify, client, mock_session, teacher_id
    ):
        from app.models.user import User

        user = User(
            id=teacher_id,
            name="teacher1",
            password_hash="hashed",
            role="teacher",
            is_active=True,
        )
        mock_session.execute = AsyncMock(return_value=MockScalarResult(user))

        response = client.post(
            "/api/auth/login",
            data={"username": "teacher1", "password": "correct"},
        )

        assert response.status_code == status.HTTP_200_OK
        data = response.json()
        assert "access_token" in data
        assert data["access_token"] == "test-jwt-token-123"

    def test_login_disabled_user(self, client, mock_session, teacher_id):
        mock_session.execute = AsyncMock(return_value=MockScalarResult(None))

        response = client.post(
            "/api/auth/login",
            data={"username": "disabled", "password": "pass"},
        )

        assert response.status_code == status.HTTP_401_UNAUTHORIZED

    def test_login_student_rejected(self, client, mock_session):
        mock_session.execute = AsyncMock(return_value=MockScalarResult(None))

        response = client.post(
            "/api/auth/login",
            data={"username": "student", "password": "pass"},
        )

        assert response.status_code == status.HTTP_401_UNAUTHORIZED


class TestMe:
    def test_me_requires_token(self, client):
        response = client.get("/api/auth/me")
        assert response.status_code == status.HTTP_401_UNAUTHORIZED


class TestAccountUpdate:
    def test_account_requires_auth(self, client):
        response = client.put(
            "/api/auth/account",
            json={"current_password": "old", "new_name": "New"},
        )
        assert response.status_code == status.HTTP_401_UNAUTHORIZED

    @patch("app.routers.auth.verify_password", return_value=True)
    @patch("app.routers.auth.create_access_token", return_value="fresh-token")
    @patch("app.routers.auth.commit_login_identity", new_callable=AsyncMock)
    def test_password_change_returns_fresh_token_for_current_session(
        self,
        commit_identity,
        create_token,
        verify_password,
        client,
        mock_session,
        teacher_id,
    ):
        user = make_user(
            teacher_id,
            "teacher",
            auth_version=4,
            created_at=datetime.now(UTC),
        )
        set_current_user_override(client, user)

        response = client.put(
            "/api/auth/account",
            json={"current_password": "old", "new_password": "new"},
        )

        assert response.status_code == status.HTTP_200_OK
        assert response.headers["x-new-token"] == "fresh-token"
        assert user.auth_version == 5
        commit_identity.assert_awaited_once_with(mock_session)
        create_token.assert_called_once_with(subject=str(user.id), auth_version=5)

    @patch("app.routers.auth.verify_password", return_value=False)
    @patch("app.routers.auth.commit_login_identity", new_callable=AsyncMock)
    def test_failed_password_change_does_not_rotate_session(
        self,
        commit_identity,
        verify_password,
        client,
        mock_session,
        teacher_id,
    ):
        user = make_user(teacher_id, "teacher", auth_version=7)
        set_current_user_override(client, user)

        response = client.put(
            "/api/auth/account",
            json={"current_password": "wrong", "new_password": "new"},
        )

        assert response.status_code == status.HTTP_422_UNPROCESSABLE_ENTITY
        assert user.auth_version == 7
        commit_identity.assert_not_awaited()

    def test_fcm_registration_and_exact_owner_unregistration(
        self, client, mock_session, teacher_id
    ):
        user = make_user(teacher_id, "teacher", fcm_token="browser-a")
        set_current_user_override(client, user)

        register = client.put(
            "/api/auth/fcm-token", json={"token": "browser-b"}
        )
        assert register.status_code == status.HTTP_200_OK
        assert mock_session.commit.await_count == 1

        unregister = client.request(
            "DELETE", "/api/auth/fcm-token", json={"token": "browser-b"}
        )
        assert unregister.status_code == status.HTTP_200_OK
        assert mock_session.commit.await_count == 2
        assert user.fcm_token is None
        statement = mock_session.execute.await_args_list[-1].args[0]
        assert "user_fcm_tokens" in str(statement)
        assert "user_id" in str(statement)


class TestFcmToken:
    def test_fcm_requires_auth(self, client):
        response = client.put(
            "/api/auth/fcm-token",
            json={"token": "fcm-token-123"},
        )
        assert response.status_code == status.HTTP_401_UNAUTHORIZED
