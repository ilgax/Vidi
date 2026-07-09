"""Tests for teacher router endpoints — students, tokens, schedules, DNS."""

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

    def test_create_schedule_defaults_to_school_timezone(
        self, client, mock_session, teacher_id, student_id
    ):
        teacher = make_user(teacher_id, "teacher")
        student = make_user(student_id, "student", created_by=teacher_id)
        set_auth_override(client, mock_session, teacher)
        mock_session.execute = AsyncMock(return_value=MockScalarResult(student))

        async def refresh_schedule(schedule):
            schedule.id = uuid.uuid4()

        mock_session.refresh = AsyncMock(side_effect=refresh_schedule)

        response = client.post(
            "/api/teacher/schedules",
            json={
                "student_id": str(student_id),
                "days_of_week": [1, 2, 3, 4, 5],
                "start_time": "08:00",
                "end_time": "16:00",
            },
        )

        assert response.status_code == status.HTTP_201_CREATED
        schedule = mock_session.add.call_args.args[0]
        assert schedule.timezone == "Europe/Istanbul"

    def test_create_schedule_rejects_invalid_timezone(
        self, client, mock_session, teacher_id, student_id
    ):
        teacher = make_user(teacher_id, "teacher")
        set_auth_override(client, mock_session, teacher)

        response = client.post(
            "/api/teacher/schedules",
            json={
                "student_id": str(student_id),
                "days_of_week": [1],
                "start_time": "08:00",
                "end_time": "16:00",
                "timezone": "Not/AZone",
            },
        )

        assert response.status_code == 422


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
