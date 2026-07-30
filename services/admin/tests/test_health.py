"""Tests for health endpoint."""

from asyncpg import InvalidPasswordError
from fastapi import status


class FailingDatabaseSession:
    async def __aenter__(self):
        raise InvalidPasswordError("invalid database credentials")

    async def __aexit__(self, exc_type, exc, traceback):
        return False


class TestHealth:
    def test_health_returns_service_unavailable_without_database(
        self, client, monkeypatch
    ):
        monkeypatch.setattr(
            "app.main.async_session_factory", lambda: FailingDatabaseSession()
        )

        response = client.get("/api/health")

        assert response.status_code == status.HTTP_503_SERVICE_UNAVAILABLE
