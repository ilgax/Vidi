"""Tests for health endpoint."""

from fastapi import status


class TestHealth:
    def test_health_returns_service_unavailable_without_database(self, client):
        response = client.get("/api/health")

        assert response.status_code == status.HTTP_503_SERVICE_UNAVAILABLE
