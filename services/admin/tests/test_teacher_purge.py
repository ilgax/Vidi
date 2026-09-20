import uuid
from unittest.mock import AsyncMock, MagicMock

import pytest
from fastapi import HTTPException
from sqlalchemy.dialects import sqlite

from app.core.teacher_lifecycle import purge_teacher_data, purgeable_teacher_scope
from tests.conftest import MockScalarResult, make_device, make_user
from tests.test_dev_teacher_delete import _set_dev_auth_override


def rows(items):
    result = MagicMock()
    result.scalars.return_value.all.return_value = items
    return result


def prepare(session, dev, students=(), devices=(), active=False):
    teacher = make_user(uuid.uuid4(), created_by=dev.id, is_active=active)
    results = [MockScalarResult(teacher), rows(students)]
    results += [MagicMock() for _ in students]
    if students:
        results.append(rows(students))
    results.append(rows(devices))
    session.execute = AsyncMock(side_effect=results + [MagicMock() for _ in range(8)])
    return teacher


def test_purge_http_success_and_default_non_cascading(client, mock_session):
    dev = make_user(uuid.uuid4(), "dev")
    teacher = prepare(mock_session, dev)
    _set_dev_auth_override(dev)
    response = client.delete(f"/api/dev/teachers/{teacher.id}/purge")
    assert response.status_code == 200, response.text
    assert response.json()["data"] == {"purged": str(teacher.id), "students_deleted": 0}
    mock_session.commit.assert_awaited_once()
    event = mock_session.add.call_args.args[0]
    assert event.action == "teacher.purged"
    assert event.actor_id == str(dev.id)
    assert '"cascade_students": false' in event.details
    assert "password" not in event.details


def test_purge_without_consent_returns_ownership_count(client, mock_session):
    dev = make_user(uuid.uuid4(), "dev")
    teacher = prepare(mock_session, dev, students=[uuid.uuid4()])
    _set_dev_auth_override(dev)
    response = client.delete(f"/api/dev/teachers/{teacher.id}/purge")
    assert response.status_code == 409
    assert response.json()["detail"]["student_count"] == 1
    assert mock_session.execute.await_count == 2
    mock_session.commit.assert_not_awaited()
    mock_session.rollback.assert_awaited_once()


@pytest.mark.parametrize("role", ["student", "teacher"])
def test_non_dev_cannot_purge(client, mock_session, role):
    _set_dev_auth_override(make_user(uuid.uuid4(), role))
    response = client.delete(
        f"/api/dev/teachers/{uuid.uuid4()}/purge?cascade_students=true"
    )
    assert response.status_code == 403
    mock_session.execute.assert_not_awaited()


@pytest.mark.parametrize("active,expected", [(True, 400), (False, 404)])
def test_active_or_missing_teacher_rejected(client, mock_session, active, expected):
    dev = make_user(uuid.uuid4(), "dev")
    teacher = prepare(mock_session, dev, active=active)
    if not active:
        mock_session.execute = AsyncMock(return_value=MockScalarResult(None))
    _set_dev_auth_override(dev)
    response = client.delete(f"/api/dev/teachers/{teacher.id}/purge")
    assert response.status_code == expected
    mock_session.commit.assert_not_awaited()


@pytest.mark.asyncio
@pytest.mark.parametrize("failure", ["cache", "delete", "audit"])
async def test_required_cleanup_failure_rolls_back(mock_session, monkeypatch, failure):
    dev = make_user(uuid.uuid4(), "dev")
    student = uuid.uuid4()
    device = make_device(uuid.uuid4(), student, platform="android")
    teacher = prepare(mock_session, dev, [student], [device])
    invalidate = AsyncMock(
        side_effect=RuntimeError("cache unavailable") if failure == "cache" else None
    )
    monkeypatch.setattr(
        "app.routers.teacher_students._invalidate_core_device_cache", invalidate
    )
    if failure == "delete":
        original = mock_session.execute.side_effect

        async def execute(statement, *args):
            if str(statement).startswith("DELETE FROM users"):
                raise RuntimeError("FK failure")
            return next(original)

        mock_session.execute = AsyncMock(side_effect=execute)
    if failure == "audit":
        mock_session.commit.side_effect = RuntimeError("audit failure")
    with pytest.raises(RuntimeError):
        await purge_teacher_data(mock_session, dev, teacher.id, True)
    mock_session.rollback.assert_awaited_once()
    invalidate.assert_awaited_once_with(device.id)


@pytest.mark.asyncio
async def test_ios_offboarding_blocks_before_any_cleanup(mock_session, monkeypatch):
    dev = make_user(uuid.uuid4(), "dev")
    student = uuid.uuid4()
    teacher = prepare(
        mock_session, dev, [student], [make_device(uuid.uuid4(), student)]
    )
    invalidate = AsyncMock()
    monkeypatch.setattr(
        "app.routers.teacher_students._invalidate_core_device_cache", invalidate
    )
    with pytest.raises(HTTPException) as error:
        await purge_teacher_data(mock_session, dev, teacher.id, True)
    assert error.value.detail["code"] == "ios_offboarding_required"
    invalidate.assert_not_awaited()
    mock_session.commit.assert_not_awaited()


def test_purge_authorization_predicate_against_real_rows():
    import sqlite3

    from sqlalchemy import select

    from app.models.user import User

    dev_id, other_dev_id = uuid.uuid4(), uuid.uuid4()
    values = [
        ("owned", "teacher", dev_id.hex, False),
        ("legacy", "teacher", None, False),
        ("active_orphan", "teacher", None, True),
        ("other_dev", "teacher", other_dev_id.hex, False),
        ("student", "student", dev_id.hex, False),
        ("dev", "dev", dev_id.hex, False),
    ]
    query = select(User.id).where(purgeable_teacher_scope(dev_id))
    with sqlite3.connect(":memory:") as db:
        db.execute(
            "CREATE TABLE users(id TEXT, role TEXT, created_by TEXT, is_active BOOLEAN)"
        )
        db.executemany("INSERT INTO users VALUES(?,?,?,?)", values)
        actual = db.execute(
            str(
                query.compile(
                    dialect=sqlite.dialect(), compile_kwargs={"literal_binds": True}
                )
            )
        ).fetchall()
    assert actual == [("owned",), ("legacy",)]


def test_developer_user_listing_exposes_only_teachers_and_allowed_purge_actions(
    client, mock_session
):
    dev = make_user(uuid.uuid4(), "dev")
    users = [
        make_user(uuid.uuid4(), created_by=dev.id, is_active=False),
        make_user(uuid.uuid4(), is_active=False),
        make_user(uuid.uuid4()),
        make_user(uuid.uuid4(), created_by=uuid.uuid4(), is_active=False),
        make_user(uuid.uuid4(), "student"),
    ]
    counts = MagicMock()
    counts.all.return_value = [(users[0].id, 2), (users[1].id, 1)]
    mock_session.execute = AsyncMock(side_effect=[rows(users), counts])
    _set_dev_auth_override(dev)
    response = client.get("/api/dev/users")
    assert response.status_code == 200, response.text
    data = response.json()["data"]
    assert [item["can_purge"] for item in data] == [True, True, False, False]
    assert [item["student_count"] for item in data] == [2, 1, 0, 0]
    assert all(item["role"] == "teacher" for item in data)
