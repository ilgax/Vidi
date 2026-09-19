"""Exact-origin CORS coverage for cross-origin personalized dashboards."""


def test_cors_accepts_both_exact_frontend_origins(client):
    for origin in ("https://vidi.example.com", "https://panel.example.com"):
        response = client.get("/api/health", headers={"Origin": origin})
        assert response.headers.get("access-control-allow-origin") == origin
        exposed = response.headers.get("access-control-expose-headers", "")
        assert "X-New-Token" in exposed


def test_cors_does_not_trust_unknown_origin(client):
    response = client.get(
        "/api/health", headers={"Origin": "https://untrusted.example"}
    )

    assert "access-control-allow-origin" not in response.headers


def test_cors_preflight_allows_approved_origin_auth_headers(client):
    response = client.options(
        "/api/auth/passkey/credentials",
        headers={
            "Origin": "https://panel.example.com",
            "Access-Control-Request-Method": "GET",
            "Access-Control-Request-Headers": "authorization,x-impersonate",
        },
    )

    assert response.status_code == 200
    assert (
        response.headers.get("access-control-allow-origin")
        == "https://panel.example.com"
    )
    allowed = response.headers.get("access-control-allow-headers", "").lower()
    assert "authorization" in allowed
    assert "x-impersonate" in allowed


def test_cors_preflight_rejects_unknown_origin(client):
    response = client.options(
        "/api/auth/passkey/credentials",
        headers={
            "Origin": "https://untrusted.example",
            "Access-Control-Request-Method": "GET",
        },
    )

    assert "access-control-allow-origin" not in response.headers
