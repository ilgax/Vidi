import json
import uuid

import pytest

from app.routers.ws import _read_auth_token, is_websocket_user_authorized
from tests.conftest import make_user


def test_websocket_rejects_inactive_user():
    user = make_user(uuid.uuid4(), is_active=False, auth_version=2)

    assert not is_websocket_user_authorized(user, {"ver": 2})


def test_websocket_rejects_stale_token_version():
    user = make_user(uuid.uuid4(), auth_version=3)

    assert not is_websocket_user_authorized(user, {"ver": 2})


def test_websocket_accepts_current_active_teacher():
    user = make_user(uuid.uuid4(), auth_version=3)

    assert is_websocket_user_authorized(user, {"ver": 3})


class TestAuthFrame:
    @pytest.mark.asyncio
    async def test_accepts_valid_auth_frame(self):
        ws = _FakeWebSocket(json.dumps({"type": "auth", "token": "jwt-abc"}))
        assert await _read_auth_token(ws) == "jwt-abc"

    @pytest.mark.asyncio
    async def test_rejects_non_auth_type(self):
        ws = _FakeWebSocket(json.dumps({"type": "ping", "token": "jwt-abc"}))
        assert await _read_auth_token(ws) is None

    @pytest.mark.asyncio
    async def test_rejects_missing_or_empty_token(self):
        assert (
            await _read_auth_token(_FakeWebSocket(json.dumps({"type": "auth"}))) is None
        )
        assert (
            await _read_auth_token(
                _FakeWebSocket(json.dumps({"type": "auth", "token": ""}))
            )
            is None
        )

    @pytest.mark.asyncio
    async def test_rejects_malformed_json(self):
        assert await _read_auth_token(_FakeWebSocket("not-json{{")) is None

    @pytest.mark.asyncio
    async def test_rejects_missing_frame(self):
        assert await _read_auth_token(_FakeWebSocket(None)) is None

    @pytest.mark.asyncio
    async def test_query_token_never_accepted(self):
        ws = _FakeWebSocket(json.dumps({"type": "auth", "?token": "jwt-abc"}))
        assert await _read_auth_token(ws) is None


class _FakeWebSocket:
    def __init__(self, raw: str | None):
        self._raw = raw

    async def receive_text(self):
        if self._raw is None:
            raise TimeoutError("no frame")
        return self._raw
