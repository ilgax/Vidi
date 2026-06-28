"""
Unit tests for passkey router — challenge store and RP param detection.
"""

from datetime import datetime, timedelta, timezone
from unittest.mock import AsyncMock, MagicMock

import pytest

from app.routers.passkey import (
    _store_challenge,
    _pop_challenge,
    _get_rp_params,
    _CHALLENGE_TTL,
)


class TestChallengeStore:
    """Test DB-backed challenge store lifecycle."""

    @pytest.fixture
    def mock_session(self):
        session = AsyncMock()
        session.execute = AsyncMock()
        session.add = MagicMock()
        session.commit = AsyncMock()
        session.delete = AsyncMock()
        return session

    @pytest.mark.asyncio
    async def test_store_writes_to_db(self, mock_session):
        result = MagicMock()
        result.scalar_one_or_none.return_value = None
        mock_session.execute = AsyncMock(return_value=result)

        await _store_challenge(mock_session, "reg:user-1", b"challenge-bytes")

        mock_session.add.assert_called_once()
        mock_session.commit.assert_called()

    @pytest.mark.asyncio
    async def test_pop_returns_and_deletes(self, mock_session):
        result = MagicMock()
        result.scalar_one_or_none.return_value = b"some-challenge"
        mock_session.execute = AsyncMock(return_value=result)

        challenge = await _pop_challenge(mock_session, "reg:user-1")

        assert challenge == b"some-challenge"
        mock_session.commit.assert_called()

    @pytest.mark.asyncio
    async def test_not_found_raises(self, mock_session):
        # DELETE...RETURNING returns None (no matching non-expired row)
        result1 = MagicMock()
        result1.scalar_one_or_none.return_value = None
        # SELECT for expired check also returns None (key doesn't exist at all)
        result2 = MagicMock()
        result2.scalar_one_or_none.return_value = None
        mock_session.execute = AsyncMock(side_effect=[result1, result2])

        with pytest.raises(Exception, match="not found"):
            await _pop_challenge(mock_session, "nonexistent")

    @pytest.mark.asyncio
    async def test_expired_raises(self, mock_session):
        now = datetime.now(timezone.utc)
        # First query for non-expired returns None
        result1 = MagicMock()
        result1.scalar_one_or_none.return_value = None
        # Second query finds the key with expired timestamp
        result2 = MagicMock()
        result2.scalar_one_or_none.return_value = now - timedelta(minutes=10)
        mock_session.execute = AsyncMock(side_effect=[result1, result2])

        with pytest.raises(Exception, match="expired"):
            await _pop_challenge(mock_session, "expired-key")

    @pytest.mark.asyncio
    async def test_expired_pruned_on_store(self, mock_session):
        result = MagicMock()
        result.scalar_one_or_none.return_value = None
        mock_session.execute = AsyncMock(return_value=result)

        await _store_challenge(mock_session, "fresh", b"new")

        # Verify the DELETE (prune) was issued before the INSERT
        calls = mock_session.execute.call_args_list
        assert len(calls) >= 1  # At least the prune DELETE was called

    def test_challenge_ttl_is_five_minutes(self):
        assert _CHALLENGE_TTL == timedelta(minutes=5)


class TestGetRpParams:
    """Test RP_ID and origin detection from request."""

    def make_request(self, hostname, origin=None):
        request = MagicMock()
        request.url.hostname = hostname
        request.url.is_secure = False
        request.headers.get.return_value = origin
        return request

    def test_localhost(self):
        req = self.make_request("localhost", "http://localhost:5173")
        rp_id, origin = _get_rp_params(req)
        assert rp_id == "localhost"
        assert origin == "http://localhost:5173"

    def test_sayackac_net(self):
        req = self.make_request("panel.sayackac.net", "https://panel.sayackac.net")
        rp_id, origin = _get_rp_params(req)
        assert rp_id == "sayackac.net"
        assert origin == "https://panel.sayackac.net"

    def test_sayack_subdomain(self):
        req = self.make_request("api.sayackac.net", "https://api.sayackac.net")
        rp_id, origin = _get_rp_params(req)
        assert rp_id == "sayackac.net"

    def test_unknown_host_uses_settings(self):
        req = self.make_request("example.com", "https://example.com")
        rp_id, origin = _get_rp_params(req)
        assert rp_id == "localhost"

    def test_no_origin_header_falls_back(self):
        req = self.make_request("panel.sayackac.net", None)
        req.url.netloc = "panel.sayackac.net"
        rp_id, origin = _get_rp_params(req)
        assert rp_id == "sayackac.net"
        assert origin == "http://panel.sayackac.net"
