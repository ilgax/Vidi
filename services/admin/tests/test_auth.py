"""Tests for auth router — login, me, account update, FCM token."""

from unittest.mock import AsyncMock, patch

from fastapi import status

from tests.conftest import MockScalarResult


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


class TestFcmToken:
    def test_fcm_requires_auth(self, client):
        response = client.put(
            "/api/auth/fcm-token",
            json={"token": "fcm-token-123"},
        )
        assert response.status_code == status.HTTP_401_UNAUTHORIZED
