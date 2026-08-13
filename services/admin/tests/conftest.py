import os
import uuid
from collections.abc import AsyncIterator
from contextlib import asynccontextmanager
from datetime import UTC, datetime
from unittest.mock import AsyncMock, MagicMock

import pytest
from fastapi import FastAPI
from fastapi.testclient import TestClient

os.environ.setdefault(
    "DATABASE_URL", "postgresql+asyncpg://vidi:test-password@localhost:5432/vidi_test"
)
os.environ.setdefault("SECRET_KEY", "test-secret-key-not-for-production")
os.environ.setdefault("DEV_PASSWORD", "test-dev-password-not-for-production")
os.environ.setdefault("NANOMDM_WEBHOOK_KEY", "test-webhook-key-not-for-production")
os.environ.setdefault("NANOMDM_API_KEY", "test-api-key-not-for-production")

from app.core.security import hash_password
from app.models.device import Device
from app.models.user import User


@pytest.fixture
def teacher_id():
    return uuid.uuid4()


@pytest.fixture
def student_id():
    return uuid.uuid4()


@pytest.fixture
def device_id():
    return uuid.uuid4()


def make_device(device_id, student_id, **kwargs):
    defaults = {
        "id": device_id,
        "student_id": student_id,
        "udid": str(device_id),
        "platform": "ios",
        "status": "active",
        "removed_at": None,
        "last_checkin": datetime.now(UTC),
        "enrolled_at": datetime.now(UTC),
        "grace_period_mins": 10,
        "name": None,
        "model": None,
        "os_version": None,
        "last_ip": None,
        "last_asn": None,
        "last_ip_type": None,
    }
    defaults.update(kwargs)
    # Existing admin fixtures historically expressed removal through the
    # rollback-only status column. Keep those fixtures representative of the
    # Phase 1 schema while production code uses removed_at.
    if defaults["removed_at"] is None and defaults["status"] == "removed":
        defaults["removed_at"] = datetime.now(UTC)
    return Device(**defaults)


def make_user(user_id, role="teacher", name="test_user", created_by=None, **kwargs):
    now = datetime.now(UTC)
    defaults = {
        "id": user_id,
        "name": name,
        "password_hash": hash_password("testpass123"),
        "role": role,
        "is_active": True,
        "auth_version": 0,
        "created_at": now,
    }
    if created_by:
        defaults["created_by"] = created_by
    defaults.update(kwargs)
    return User(**defaults)


# ── Mock DB Session ───────────────────────────────────────────────────────


class MockScalarResult:
    def __init__(self, value):
        self._value = value

    def scalar_one_or_none(self):
        return self._value

    def scalar_one(self):
        if self._value is None:
            raise ValueError("no rows")
        return self._value


@pytest.fixture
def mock_session():
    session = AsyncMock()
    session.execute = AsyncMock(return_value=MockScalarResult(None))
    session.add = MagicMock()
    session.commit = AsyncMock()
    session.flush = AsyncMock()
    session.refresh = AsyncMock()
    session.delete = MagicMock()
    return session


@pytest.fixture
def client(mock_session):
    from app import main as app_module
    from app.database import get_session

    original_context = app_module.app.router.lifespan_context

    @asynccontextmanager
    async def test_lifespan(app: FastAPI) -> AsyncIterator[None]:
        yield

    app_module.app.router.lifespan_context = test_lifespan

    async def override_get_session():
        yield mock_session

    app_module.app.dependency_overrides[get_session] = override_get_session

    with TestClient(app_module.app, raise_server_exceptions=False) as c:
        yield c

    app_module.app.dependency_overrides.clear()
    app_module.app.router.lifespan_context = original_context
