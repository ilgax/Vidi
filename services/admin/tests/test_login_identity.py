import uuid
from unittest.mock import AsyncMock

import pytest
from fastapi import HTTPException, status

from sqlalchemy.exc import IntegrityError

from app.core.login_identity import (
    commit_login_identity,
    ensure_login_name_available,
    normalize_login_name,
)
from tests.conftest import MockScalarResult


@pytest.mark.asyncio
async def test_duplicate_active_login_name_returns_conflict(mock_session):
    mock_session.execute = AsyncMock(return_value=MockScalarResult(uuid.uuid4()))

    with pytest.raises(HTTPException) as exc:
        await ensure_login_name_available(mock_session, "Teacher")

    assert exc.value.status_code == status.HTTP_409_CONFLICT


@pytest.mark.asyncio
async def test_available_login_name_is_accepted(mock_session):
    mock_session.execute = AsyncMock(return_value=MockScalarResult(None))

    await ensure_login_name_available(mock_session, "Teacher")


@pytest.mark.asyncio
async def test_duplicate_login_name_commit_race_returns_conflict(mock_session):
    mock_session.commit = AsyncMock(
        side_effect=IntegrityError(
            "INSERT",
            {},
            Exception("duplicate key uq_users_active_login_name"),
        )
    )

    with pytest.raises(HTTPException) as exc:
        await commit_login_identity(mock_session)

    assert exc.value.status_code == status.HTTP_409_CONFLICT
    mock_session.rollback.assert_awaited_once()


def test_login_name_normalization_trims_outer_whitespace():
    assert normalize_login_name("  Teacher  ") == "Teacher"
