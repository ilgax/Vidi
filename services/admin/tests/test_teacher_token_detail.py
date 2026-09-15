"""Standalone enrollment token reads preserve ownership and enrollment state."""

import uuid
from datetime import UTC, datetime, timedelta
from unittest.mock import AsyncMock

import pytest

from app.models.enrollment_token import EnrollmentToken
from tests.conftest import MockScalarResult, make_user
from tests.test_teacher import set_auth_override


@pytest.fixture
def enrollment(teacher_id, student_id):
    now = datetime.now(UTC)
    return EnrollmentToken(
        id=uuid.uuid4(),
        token="manual-enrollment-code",
        student_id=student_id,
        created_by=teacher_id,
        created_at=now,
        expires_at=now + timedelta(minutes=15),
        used_at=None,
        device_id=None,
    )


def prepare(client, mock_session, enrollment, actor, owner_id, *, active=True):
    set_auth_override(client, mock_session, actor)
    student = make_user(
        enrollment.student_id, "student", created_by=owner_id, is_active=active
    )
    mock_session.execute = AsyncMock(
        side_effect=[
            MockScalarResult(enrollment),
            MockScalarResult(student),
        ]
    )


@pytest.mark.parametrize("active", [True, False])
def test_owner_can_read_token(client, mock_session, enrollment, teacher_id, active):
    prepare(
        client,
        mock_session,
        enrollment,
        make_user(teacher_id),
        teacher_id,
        active=active,
    )
    response = client.get(f"/api/teacher/tokens/{enrollment.id}")
    assert response.status_code == 200
    data = response.json()["data"]
    assert data["id"] == str(enrollment.id)
    assert data["student_id"] == str(enrollment.student_id)
    assert data["token"] == enrollment.token
    assert data["used_at"] is None
    assert data["device_id"] is None
    mock_session.commit.assert_not_awaited()


def test_other_teacher_and_missing_token_are_indistinguishable(
    client, mock_session, enrollment, teacher_id
):
    prepare(client, mock_session, enrollment, make_user(uuid.uuid4()), teacher_id)
    forbidden = client.get(f"/api/teacher/tokens/{enrollment.id}")
    mock_session.execute = AsyncMock(return_value=MockScalarResult(None))
    missing = client.get(f"/api/teacher/tokens/{uuid.uuid4()}")
    assert forbidden.status_code == missing.status_code == 404
    assert forbidden.json() == missing.json() == {"detail": "Token not found"}


def test_dev_can_read_another_teachers_token(
    client, mock_session, enrollment, teacher_id
):
    prepare(
        client, mock_session, enrollment, make_user(uuid.uuid4(), "dev"), teacher_id
    )
    response = client.get(f"/api/teacher/tokens/{enrollment.id}")
    assert response.status_code == 200
    assert response.json()["data"]["id"] == str(enrollment.id)


def test_used_token_exposes_device_and_enrollment_time(
    client, mock_session, enrollment, teacher_id
):
    enrollment.used_at = datetime.now(UTC)
    enrollment.device_id = uuid.uuid4()
    prepare(client, mock_session, enrollment, make_user(teacher_id), teacher_id)
    response = client.get(f"/api/teacher/tokens/{enrollment.id}")
    assert response.status_code == 200
    data = response.json()["data"]
    assert (
        data["device_id"]
        == "dvc_"
        + uuid.uuid5(uuid.NAMESPACE_URL, "panel:" + str(enrollment.device_id)).hex
    )
    assert datetime.fromisoformat(data["used_at"]) == enrollment.used_at


def test_orphan_token_is_not_found(client, mock_session, enrollment, teacher_id):
    set_auth_override(client, mock_session, make_user(teacher_id))
    mock_session.execute = AsyncMock(
        side_effect=[MockScalarResult(enrollment), MockScalarResult(None)]
    )
    response = client.get(f"/api/teacher/tokens/{enrollment.id}")
    assert response.status_code == 404
    assert response.json() == {"detail": "Token not found"}


def test_read_requires_authentication(client, enrollment):
    assert client.get(f"/api/teacher/tokens/{enrollment.id}").status_code == 401


@pytest.mark.parametrize(
    "role,owns,expected",
    [("teacher", True, 200), ("teacher", False, 403), ("dev", False, 200)],
)
def test_delete_keeps_existing_permissions_and_permanent_deletion(
    client,
    mock_session,
    enrollment,
    teacher_id,
    role,
    owns,
    expected,
):
    actor_id = teacher_id if owns else uuid.uuid4()
    prepare(client, mock_session, enrollment, make_user(actor_id, role), teacher_id)
    mock_session.delete = AsyncMock()
    response = client.delete(f"/api/teacher/tokens/{enrollment.id}")
    assert response.status_code == expected
    if expected == 200:
        mock_session.delete.assert_awaited_once_with(enrollment)
        mock_session.commit.assert_awaited_once()
    else:
        mock_session.delete.assert_not_awaited()


@pytest.mark.parametrize("minutes", [0, 10081, 1.5])
def test_issue_rejects_invalid_expiration(
    client, mock_session, teacher_id, student_id, minutes
):
    set_auth_override(client, mock_session, make_user(teacher_id))
    response = client.post(
        "/api/teacher/tokens",
        json={
            "student_id": str(student_id),
            "expires_in_minutes": minutes,
        },
    )
    assert response.status_code == 422
    mock_session.commit.assert_not_awaited()
