"""Tests for dev router endpoints — teacher management, metrics, user listing."""

import uuid
from unittest.mock import AsyncMock, MagicMock

from fastapi import status

from tests.conftest import MockScalarResult, make_user


def set_dev_auth_override(client, mock_session, dev_user):
    from app import main as app_module
    from app.core import permissions

    async def mock_get_current_user():
        return dev_user

    async def mock_require_teacher():
        return dev_user

    app_module.app.dependency_overrides[permissions.get_current_user] = (
        mock_get_current_user
    )
    app_module.app.dependency_overrides[permissions.require_teacher] = (
        mock_require_teacher
    )


class TestTeachers:
    def test_list_teachers(self, client, mock_session):
        dev = make_user(uuid.uuid4(), "dev", "admin")
        set_dev_auth_override(client, mock_session, dev)

        mock_result = MagicMock()
        mock_scalars = MagicMock()
        mock_scalars.all.return_value = [dev]
        mock_result.scalars.return_value = mock_scalars
        mock_session.execute = AsyncMock(return_value=mock_result)

        response = client.get("/api/dev/teachers")
        assert response.status_code == status.HTTP_200_OK

    def test_teacher_cannot_access_dev(self, client, mock_session, teacher_id):
        teacher = make_user(teacher_id, "teacher")
        from app import main as app_module
        from app.core import permissions

        async def mock_get_current_user():
            return teacher

        async def mock_require_teacher():
            return teacher

        app_module.app.dependency_overrides[permissions.get_current_user] = (
            mock_get_current_user
        )
        app_module.app.dependency_overrides[permissions.require_teacher] = (
            mock_require_teacher
        )

        response = client.get("/api/dev/teachers")
        assert response.status_code == status.HTTP_403_FORBIDDEN


class TestUsers:
    def test_list_users(self, client, mock_session):
        dev = make_user(uuid.uuid4(), "dev", "admin")
        set_dev_auth_override(client, mock_session, dev)

        mock_result = MagicMock()
        mock_scalars = MagicMock()
        mock_scalars.all.return_value = []
        mock_result.scalars.return_value = mock_scalars
        mock_session.execute = AsyncMock(return_value=mock_result)

        response = client.get("/api/dev/users")
        assert response.status_code == status.HTTP_200_OK


class TestGlobalErrorHandler:
    def test_rate_limit_returns_429(self, client, mock_session):
        """Test that rate-limited login endpoint rejects after exceeding limit."""
        mock_session.execute = AsyncMock(return_value=MockScalarResult(None))

        responses = []
        for _ in range(12):
            r = client.post(
                "/api/auth/login",
                data={"username": "test", "password": "wrong"},
            )
            responses.append(r.status_code)

        assert status.HTTP_429_TOO_MANY_REQUESTS in responses
