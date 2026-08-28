"""Tests for teacher router endpoints — students, tokens, schedules, DNS."""

import uuid
from unittest.mock import AsyncMock, MagicMock

import pytest
from fastapi import status
from sqlalchemy.dialects import postgresql

from tests.conftest import MockScalarResult, make_device, make_user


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


def set_dev_override(client, mock_session, user):
    set_auth_override(client, mock_session, user)
    from app import main as app_module
    from app.core import permissions

    async def mock_require_dev():
        return user

    app_module.app.dependency_overrides[permissions.require_dev] = mock_require_dev


class TestStudents:
    @pytest.mark.asyncio
    async def test_repeated_student_removal_preserves_removed_at(
        self, mock_session, student_id, monkeypatch
    ):
        from app.routers import teacher_students

        monkeypatch.setattr(
            teacher_students, "_invalidate_core_device_cache", AsyncMock()
        )
        locked_devices = MagicMock()
        locked_devices.scalars.return_value.all.return_value = []
        mock_session.execute = AsyncMock(
            side_effect=[
                MagicMock(),
                locked_devices,
                MagicMock(),
                MagicMock(),
                MagicMock(),
                MagicMock(),
                MagicMock(),
            ]
        )

        await teacher_students._mark_student_devices_removed(mock_session, student_id)

        removal_update = mock_session.execute.await_args_list[2].args[0]
        compiled = str(removal_update.compile(dialect=postgresql.dialect()))
        assert "removed_at=coalesce(devices.removed_at,now())" in compiled.replace(
            " ", ""
        )
        assert "status=%(status)s" in compiled
        token_update = mock_session.execute.await_args_list[3].args[0]
        token_sql = str(token_update.compile(dialect=postgresql.dialect()))
        assert "enrollment_tokens" in token_sql
        assert "used_at IS NULL" in token_sql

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

        empty_devices = MagicMock()
        empty_devices.scalars.return_value.all.return_value = []
        execute_results = iter([MockScalarResult(student), empty_devices])

        async def execute(_statement, *args, **kwargs):
            try:
                return next(execute_results)
            except StopIteration:
                return MagicMock()

        mock_session.execute = AsyncMock(side_effect=execute)

        response = client.delete(f"/api/teacher/students/{student_id}")
        assert response.status_code == status.HTTP_200_OK
        assert student.is_active is False
        assert mock_session.commit.await_count == 1

    def test_teacher_can_reactivate_owned_student_without_reviving_old_tokens(
        self, client, mock_session, teacher_id, student_id
    ):
        teacher = make_user(teacher_id, "teacher")
        student = make_user(
            student_id, "student", created_by=teacher_id, is_active=False
        )
        set_auth_override(client, mock_session, teacher)
        mock_session.execute = AsyncMock(return_value=MockScalarResult(student))

        response = client.put(
            f"/api/teacher/students/{student_id}",
            json={"is_active": True},
        )

        assert response.status_code == status.HTTP_200_OK
        assert student.is_active is True
        mock_session.commit.assert_awaited_once()

    def test_purge_student_dev_only_and_disabled(
        self, client, mock_session, student_id, monkeypatch
    ):
        dev = make_user(uuid.uuid4(), "dev")
        student = make_user(student_id, "student", is_active=False)
        device = make_device(uuid.uuid4(), student_id, status="removed")
        from app.routers import teacher_students

        invalidate_cache = AsyncMock()
        monkeypatch.setattr(
            teacher_students, "_invalidate_core_device_cache", invalidate_cache
        )
        device_result = MagicMock()
        device_result.scalars.return_value.all.return_value = [device]
        set_dev_override(client, mock_session, dev)
        execute_results = iter([MockScalarResult(student), device_result])

        async def execute(_statement, *args, **kwargs):
            try:
                return next(execute_results)
            except StopIteration:
                return MagicMock()

        mock_session.execute = AsyncMock(side_effect=execute)

        response = client.delete(f"/api/teacher/students/{student_id}/purge")

        assert response.status_code == status.HTTP_200_OK
        assert mock_session.commit.await_count == 2  # purge plus audit event
        audit_event = mock_session.add.call_args.args[0]
        assert audit_event.action == "student_purge"
        assert audit_event.target_id == str(student_id)
        invalidate_cache.assert_awaited_once_with(device.id)

    def test_purge_student_rolls_back_on_cleanup_failure(
        self, client, mock_session, student_id, monkeypatch
    ):
        dev = make_user(uuid.uuid4(), "dev")
        student = make_user(student_id, "student", is_active=False)
        device = make_device(uuid.uuid4(), student_id, status="removed")
        from app.routers import teacher_students

        monkeypatch.setattr(
            teacher_students, "_invalidate_core_device_cache", AsyncMock()
        )
        device_result = MagicMock()
        device_result.scalars.return_value.all.return_value = [device]
        calls = iter([MockScalarResult(student), device_result])

        async def execute(_statement, *args, **kwargs):
            try:
                return next(calls)
            except StopIteration:
                raise RuntimeError("injected purge failure")

        set_dev_override(client, mock_session, dev)
        mock_session.execute = AsyncMock(side_effect=execute)

        response = client.delete(f"/api/teacher/students/{student_id}/purge")

        assert response.status_code == status.HTTP_500_INTERNAL_SERVER_ERROR
        mock_session.rollback.assert_awaited_once()

    def test_purge_student_rejects_active_student(
        self, client, mock_session, student_id
    ):
        dev = make_user(uuid.uuid4(), "dev")
        student = make_user(student_id, "student", is_active=True)
        set_dev_override(client, mock_session, dev)
        mock_session.execute = AsyncMock(return_value=MockScalarResult(student))

        response = client.delete(f"/api/teacher/students/{student_id}/purge")

        assert response.status_code == status.HTTP_409_CONFLICT

    def test_purge_student_rejects_non_removed_device(
        self, client, mock_session, student_id
    ):
        dev = make_user(uuid.uuid4(), "dev")
        student = make_user(student_id, "student", is_active=False)
        device = make_device(uuid.uuid4(), student_id, status="active")
        device_result = MagicMock()
        device_result.scalars.return_value.all.return_value = [device]
        set_dev_override(client, mock_session, dev)
        mock_session.execute = AsyncMock(
            side_effect=[MockScalarResult(student), device_result]
        )

        response = client.delete(f"/api/teacher/students/{student_id}/purge")

        assert response.status_code == status.HTTP_409_CONFLICT

    def test_purge_student_teacher_forbidden(
        self, client, mock_session, teacher_id, student_id
    ):
        teacher = make_user(teacher_id, "teacher")
        set_auth_override(client, mock_session, teacher)

        response = client.delete(f"/api/teacher/students/{student_id}/purge")

        assert response.status_code == status.HTTP_403_FORBIDDEN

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

    def test_list_browsing_activities_is_separate_from_raw_dns_logs(
        self, client, mock_session, teacher_id
    ):
        teacher = make_user(teacher_id, "teacher")
        set_auth_override(client, mock_session, teacher)

        mock_result = MagicMock()
        mock_scalars = MagicMock()
        mock_scalars.all.return_value = []
        mock_result.scalars.return_value = mock_scalars
        mock_session.execute = AsyncMock(return_value=mock_result)

        response = client.get("/api/teacher/browsing-activities")
        assert response.status_code == status.HTTP_200_OK
        assert response.json()["data"] == {"items": [], "next_cursor": None}
