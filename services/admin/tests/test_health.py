"""Tests for health endpoint."""

from fastapi import status


class TestHealth:
    def test_health_returns_ok(self, client):
        response = client.get("/api/health")

        assert response.status_code == status.HTTP_200_OK
        data = response.json()
        assert "data" in data
        assert "status" in data["data"]
