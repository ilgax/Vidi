"""Tests for health endpoint."""

import httpx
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


class FakeResponse:
    def __init__(self, status_code):
        self.status_code = status_code


class FakeClient:
    def __init__(self, statuses):
        self.statuses = statuses

    async def __aenter__(self):
        return self

    async def __aexit__(self, exc_type, exc, traceback):
        return False

    async def get(self, url):
        for suffix, code in self.statuses.items():
            if url.endswith(suffix):
                if code is None:
                    raise httpx.ConnectError("unreachable")
                return FakeResponse(code)
        raise AssertionError(url)


class TestStudentPathsHealth:
    def _patch(self, monkeypatch, statuses, database_ok=True):
        async def database():
            return database_ok

        monkeypatch.setattr("app.main._database_ok", database)
        monkeypatch.setattr(
            "app.main.httpx.AsyncClient", lambda **_: FakeClient(statuses)
        )

    def test_all_paths_healthy(self, client, monkeypatch):
        self._patch(monkeypatch, {"/readyz": 200, "/upstreamz": 200, "/health": 200})

        response = client.get("/api/health/students")

        assert response.status_code == status.HTTP_200_OK
        assert response.json() == {
            "status": "ok",
            "checks": {
                "database": True,
                "relay": True,
                "relay_dns": True,
                "dns": True,
            },
        }

    def test_relay_resolver_failure_is_unavailable(self, client, monkeypatch):
        self._patch(monkeypatch, {"/readyz": 200, "/upstreamz": 503, "/health": 200})

        response = client.get("/api/health/students")

        assert response.status_code == status.HTTP_503_SERVICE_UNAVAILABLE
        assert response.json()["checks"]["relay_dns"] is False

    def test_unreachable_relay_is_unavailable(self, client, monkeypatch):
        self._patch(monkeypatch, {"/readyz": None, "/upstreamz": None, "/health": 200})

        response = client.get("/api/health/students")

        assert response.status_code == status.HTTP_503_SERVICE_UNAVAILABLE
        assert response.json()["checks"]["relay"] is False
