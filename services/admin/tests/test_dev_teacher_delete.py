import sqlite3
import uuid
from unittest.mock import AsyncMock, MagicMock

import pytest
from fastapi import status
from sqlalchemy.dialects import sqlite
from sqlalchemy.sql.dml import Delete

from tests.conftest import MockScalarResult, make_user


def _set_dev_auth_override(dev_user):
    from app import main as app_module
    from app.core import permissions

    async def mock_get_current_user():
        return dev_user

    app_module.app.dependency_overrides[permissions.get_current_user] = (
        mock_get_current_user
    )


def test_legacy_delete_disables_teacher_and_preserves_ownership(client, mock_session):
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
            MagicMock(),
        ]
    )

    response = client.delete(f"/api/dev/teachers/{teacher.id}")

    assert response.status_code == status.HTTP_200_OK
    assert response.json() == {"data": None, "error": None}
    assert teacher.is_active is False
    assert teacher.auth_version == 1
    assert teacher.fcm_token is None
    assert teacher.created_by == dev.id
    assert mock_session.execute.await_count == 3
    assert mock_session.commit.await_count == 1
    assert mock_session.add.call_args.args[0].action == "teacher.disabled"


@pytest.mark.parametrize("operation", ["disable", "disable_again", "delete"])
def test_teacher_deactivation_revokes_only_its_push_registrations(
    client, mock_session, operation
):
    dev = make_user(uuid.uuid4(), "dev", "admin")
    teacher = make_user(
        uuid.uuid4(),
        created_by=dev.id,
        is_active=operation != "disable_again",
        fcm_token="legacy-browser",
    )
    other_teacher_id = uuid.uuid4()
    _set_dev_auth_override(dev)

    # Execute the actual DELETE emitted by the endpoint against multiple
    # registrations, including another teacher's shared-browser registration.
    with sqlite3.connect(":memory:", check_same_thread=False) as tokens_db:
        tokens_db.execute(
            "CREATE TABLE user_fcm_tokens (user_id TEXT NOT NULL, token TEXT)"
        )
        tokens_db.executemany(
            "INSERT INTO user_fcm_tokens VALUES (?, ?)",
            [
                (teacher.id.hex, "browser-a"),
                (teacher.id.hex, "browser-b"),
                (other_teacher_id.hex, "other-browser"),
            ],
        )

        async def execute(statement):
            if isinstance(statement, Delete):
                sql = str(
                    statement.compile(
                        dialect=sqlite.dialect(),
                        compile_kwargs={"literal_binds": True},
                    )
                )
                tokens_db.execute(sql)
                return MagicMock()
            if "count(" in str(statement):
                return MockScalarResult(2)
            return MockScalarResult(teacher)

        mock_session.execute = AsyncMock(side_effect=execute)

        async def commit():
            # Revocation and account deactivation must precede the commit.
            assert teacher.is_active is False
            assert teacher.fcm_token is None
            assert tokens_db.execute(
                "SELECT token FROM user_fcm_tokens ORDER BY token"
            ).fetchall() == [("other-browser",)]

        mock_session.commit = AsyncMock(side_effect=commit)

        if operation == "delete":
            response = client.delete(f"/api/dev/teachers/{teacher.id}")
        else:
            response = client.put(
                f"/api/dev/teachers/{teacher.id}", json={"is_active": False}
            )

        assert response.status_code == status.HTTP_200_OK, response.text
        assert teacher.auth_version == 1
        assert teacher.created_by == dev.id
        mock_session.commit.assert_awaited()


@pytest.mark.parametrize("initially_active", [True, False])
def test_active_teacher_update_does_not_revoke_push_registrations(
    client, mock_session, initially_active
):
    dev = make_user(uuid.uuid4(), "dev", "admin")
    teacher = make_user(
        uuid.uuid4(),
        created_by=dev.id,
        is_active=initially_active,
        fcm_token="browser-token" if initially_active else None,
    )
    _set_dev_auth_override(dev)
    results = [MockScalarResult(teacher)]
    if not initially_active:
        results.append(MockScalarResult(None))  # login-name availability
    results.append(MockScalarResult(2))
    mock_session.execute = AsyncMock(side_effect=results)

    response = client.put(f"/api/dev/teachers/{teacher.id}", json={"is_active": True})

    assert response.status_code == status.HTTP_200_OK, response.text
    assert teacher.is_active is True
    assert teacher.fcm_token == ("browser-token" if initially_active else None)
    assert teacher.auth_version == 0
    assert not any(
        isinstance(call.args[0], Delete)
        for call in mock_session.execute.await_args_list
    )


def test_reenable_rejects_a_taken_login_name(client, mock_session):
    dev = make_user(uuid.uuid4(), "dev", "admin")
    teacher = make_user(uuid.uuid4(), created_by=dev.id, is_active=False)
    _set_dev_auth_override(dev)
    mock_session.execute = AsyncMock(
        side_effect=[
            MockScalarResult(teacher),
            MockScalarResult(uuid.uuid4()),
        ]
    )
    response = client.put(f"/api/dev/teachers/{teacher.id}", json={"is_active": True})
    assert response.status_code == 409
    assert not teacher.is_active
    assert teacher.created_by == dev.id
    mock_session.commit.assert_not_awaited()
