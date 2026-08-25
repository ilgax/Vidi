import uuid
from unittest.mock import AsyncMock, MagicMock

from fastapi import status

from tests.conftest import MockScalarResult, make_user


def _set_dev_auth_override(dev_user):
    from app import main as app_module
    from app.core import permissions

    async def mock_get_current_user():
        return dev_user

    app_module.app.dependency_overrides[permissions.get_current_user] = (
        mock_get_current_user
    )


def test_dev_can_delete_teacher_account(client, mock_session):
    dev = make_user(uuid.uuid4(), "dev", "admin")
    teacher = make_user(
        uuid.uuid4(),
        "teacher",
        "teacher",
        created_by=dev.id,
        fcm_token="stale-browser-token",
    )
    _set_dev_auth_override(dev)

    mock_session.execute = AsyncMock(
        side_effect=[
            MockScalarResult(teacher),
            MagicMock(),
        ]
    )

    response = client.delete(f"/api/dev/teachers/{teacher.id}")

    assert response.status_code == status.HTTP_200_OK
    assert response.json() == {"data": None, "error": None}
    assert teacher.is_active is False
    assert teacher.auth_version == 1
    assert teacher.fcm_token is None
    assert teacher.created_by is None
    assert mock_session.execute.await_count == 2
    assert mock_session.commit.await_count >= 2
