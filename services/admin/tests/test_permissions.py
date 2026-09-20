import uuid
from unittest.mock import AsyncMock

import pytest
from fastapi import HTTPException, Request

from app.core.permissions import get_current_user
from tests.conftest import MockScalarResult, make_user


def request() -> Request:
    return Request(
        {
            "type": "http",
            "method": "GET",
            "path": "/api/auth/me",
            "headers": [],
            "query_string": b"",
            "scheme": "http",
            "server": ("test", 80),
        }
    )


@pytest.mark.asyncio
async def test_dev_cannot_impersonate_student(monkeypatch):
    dev = make_user(uuid.uuid4(), "dev")
    student = make_user(uuid.uuid4(), "student")
    session = AsyncMock()
    session.execute = AsyncMock(
        side_effect=[MockScalarResult(dev), MockScalarResult(student)]
    )
    monkeypatch.setattr(
        "app.core.permissions.verify_token",
        lambda _: {"sub": str(dev.id), "ver": dev.auth_version},
    )

    with pytest.raises(HTTPException) as error:
        await get_current_user(request(), "token", session, str(student.id))

    assert error.value.status_code == 403
    assert error.value.detail == "Only teachers can be impersonated"
    session.commit.assert_not_awaited()
