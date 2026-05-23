"""Tests for teacher router endpoints — students, tokens, devices, blocks, schedules, DNS."""

import uuid
from unittest.mock import AsyncMock, MagicMock

from fastapi import status

from tests.conftest import MockScalarResult, make_user


def set_auth_override(client, mock_session, user):
    from app import main as app_module
    from app.core import permissions

    async def mock_get_current_user():
        return user

    async def mock_require_teacher():
        return user

    app_module.app.dependency_overrides[permissions.get_current_user] = (
        mock_get_current_user
    )
    app_module.app.dependency_overrides[permissions.require_teacher] = (
        mock_require_teacher
    )


class TestStudents:
    def test_list_students(self, client, mock_session, teacher_id):
        teacher = make_user(teacher_id, "teacher")
        set_auth_override(client, mock_session, teacher)

        mock_result = MagicMock()
        mock_scalars = MagicMock()
        mock_scalars.all.return_value = []
        mock_result.scalars.return_value = mock_scalars
        mock_session.execute = AsyncMock(return_value=mock_result)

        response = client.get("/api/teacher/students")
        assert response.status_code == status.HTTP_200_OK

    def test_delete_student(self, client, mock_session, teacher_id, student_id):
        teacher = make_user(teacher_id, "teacher")
        student = make_user(student_id, "student", created_by=teacher_id)
        set_auth_override(client, mock_session, teacher)

        mock_session.execute = AsyncMock(return_value=MockScalarResult(student))

        response = client.delete(f"/api/teacher/students/{student_id}")
        assert response.status_code == status.HTTP_200_OK

    def test_list_requires_auth(self, client):
        response = client.get("/api/teacher/students")
        assert response.status_code == status.HTTP_401_UNAUTHORIZED


class TestTokens:
    def test_list_tokens(self, client, mock_session, teacher_id):
        teacher = make_user(teacher_id, "teacher")
        set_auth_override(client, mock_session, teacher)

        mock_result = MagicMock()
        mock_scalars = MagicMock()
        mock_scalars.all.return_value = []
        mock_result.scalars.return_value = mock_scalars
        mock_session.execute = AsyncMock(return_value=mock_result)

        response = client.get("/api/teacher/tokens")
        assert response.status_code == status.HTTP_200_OK


class TestDevices:
    def test_list_devices(self, client, mock_session, teacher_id):
        teacher = make_user(teacher_id, "teacher")
        set_auth_override(client, mock_session, teacher)

        mock_result = MagicMock()
        mock_scalars = MagicMock()
        mock_scalars.all.return_value = []
        mock_result.scalars.return_value = mock_scalars
        mock_session.execute = AsyncMock(return_value=mock_result)

        response = client.get("/api/teacher/devices")
        assert response.status_code == status.HTTP_200_OK

    def test_get_device_requires_ownership(self, client, mock_session, teacher_id):
        teacher = make_user(teacher_id, "teacher")
        device_id = uuid.uuid4()
        set_auth_override(client, mock_session, teacher)
        mock_session.execute = AsyncMock(return_value=MockScalarResult(None))

        response = client.get(f"/api/teacher/devices/{device_id}")
        assert response.status_code == status.HTTP_404_NOT_FOUND


class TestAlerts:
    def test_list_alerts(self, client, mock_session, teacher_id):
        teacher = make_user(teacher_id, "teacher")
        set_auth_override(client, mock_session, teacher)

        mock_result = MagicMock()
        mock_scalars = MagicMock()
        mock_scalars.all.return_value = []
        mock_result.scalars.return_value = mock_scalars
        mock_session.execute = AsyncMock(return_value=mock_result)

        response = client.get("/api/teacher/alerts")
        assert response.status_code == status.HTTP_200_OK


class TestBlocks:
    def test_list_blocks(self, client, mock_session, teacher_id):
        teacher = make_user(teacher_id, "teacher")
        set_auth_override(client, mock_session, teacher)

        mock_result = MagicMock()
        mock_scalars = MagicMock()
        mock_scalars.all.return_value = []
        mock_result.scalars.return_value = mock_scalars
        mock_session.execute = AsyncMock(return_value=mock_result)

        response = client.get("/api/teacher/blocks")
        assert response.status_code == status.HTTP_200_OK


class TestSchedules:
    def test_list_schedules(self, client, mock_session, teacher_id):
        teacher = make_user(teacher_id, "teacher")
        set_auth_override(client, mock_session, teacher)

        mock_result = MagicMock()
        mock_scalars = MagicMock()
        mock_scalars.all.return_value = []
        mock_result.scalars.return_value = mock_scalars
        mock_session.execute = AsyncMock(return_value=mock_result)

        response = client.get("/api/teacher/schedules")
        assert response.status_code == status.HTTP_200_OK


class TestDNS:
    def test_list_dns_logs(self, client, mock_session, teacher_id):
        teacher = make_user(teacher_id, "teacher")
        set_auth_override(client, mock_session, teacher)

        mock_result = MagicMock()
        mock_scalars = MagicMock()
        mock_scalars.all.return_value = []
        mock_result.scalars.return_value = mock_scalars
        mock_session.execute = AsyncMock(return_value=mock_result)

        response = client.get("/api/teacher/dns-logs")
        assert response.status_code == status.HTTP_200_OK


class TestMaintenance:
    def test_get_maintenance(self, client, mock_session, teacher_id):
        from app.models.system_setting import SystemSetting

        teacher = make_user(teacher_id, "teacher")
        set_auth_override(client, mock_session, teacher)

        setting = SystemSetting(key="maintenance_mode", value="false")
        mock_session.execute = AsyncMock(return_value=MockScalarResult(setting))

        response = client.get("/api/teacher/maintenance")
        assert response.status_code == status.HTTP_200_OK

    def test_set_maintenance_on(self, client, mock_session, teacher_id):
        from app.models.system_setting import SystemSetting

        teacher = make_user(teacher_id, "teacher")
        set_auth_override(client, mock_session, teacher)

        setting = SystemSetting(key="maintenance_mode", value="false")
        mock_session.execute = AsyncMock(return_value=MockScalarResult(setting))

        response = client.post(
            "/api/teacher/maintenance",
            params={"is_on": True},
        )
        assert response.status_code == status.HTTP_200_OK
