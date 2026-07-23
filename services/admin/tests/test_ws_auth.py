import uuid

from app.routers.ws import is_websocket_user_authorized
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
