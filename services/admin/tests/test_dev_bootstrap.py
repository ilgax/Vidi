from unittest.mock import AsyncMock, MagicMock

from app import main
from tests.conftest import MockScalarResult, make_user


async def test_startup_preserves_dashboard_password_and_session_version(monkeypatch):
    import uuid

    user = make_user(uuid.uuid4(), "dev", auth_version=7)
    original_password = user.password_hash
    session = AsyncMock()
    session.execute.return_value = MockScalarResult(user)
    context = MagicMock()
    context.__aenter__ = AsyncMock(return_value=session)
    context.__aexit__ = AsyncMock()
    monkeypatch.setattr(main, "async_session_factory", lambda: context)
    assert await main._seed_dev_account() is user
    assert user.password_hash == original_password
    assert user.auth_version == 7
    session.commit.assert_not_awaited()
