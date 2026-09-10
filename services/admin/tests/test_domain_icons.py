import asyncio
import socket
import time
from unittest.mock import AsyncMock, MagicMock

import pytest
from sqlalchemy.dialects import postgresql

from app.services import domain_icons as icons
from tests.conftest import make_user
from tests.test_teacher import set_auth_override

PNG = b"\x89PNG\r\n\x1a\nexample"


@pytest.mark.parametrize(
    "domain",
    [
        "localhost",
        "127.0.0.1",
        "10.1.1.1",
        "example.com:8080",
        "a/b.com",
        "user@example.com",
        "a..com",
        " example.com",
    ],
)
def test_invalid_domains(domain):
    with pytest.raises(ValueError):
        icons.normalize_domain(domain)


def test_normalizes_case_idn_and_trailing_dot():
    assert icons.normalize_domain("EXAMPLE.COM.") == "example.com"
    assert icons.normalize_domain("bücher.de") == "xn--bcher-kva.de"


@pytest.mark.parametrize(
    "address",
    [
        "127.0.0.1",
        "10.0.0.1",
        "169.254.169.254",
        "100.64.0.1",
        "192.168.1.1",
        "::1",
        "fd00::1",
        "fe80::1",
        "::ffff:127.0.0.1",
        "64:ff9b::7f00:1",
        "224.0.0.1",
    ],
)
def test_rejects_private_and_translated_addresses(address):
    assert not icons._public_address(address)


def test_rejects_mixed_dns_answers_before_connecting(monkeypatch):
    monkeypatch.setattr(
        socket,
        "getaddrinfo",
        lambda *a, **k: [
            (socket.AF_INET, socket.SOCK_STREAM, 6, "", ("8.8.8.8", 443)),
            (socket.AF_INET, socket.SOCK_STREAM, 6, "", ("127.0.0.1", 443)),
        ],
    )
    with pytest.raises(ValueError, match="non-public"):
        icons._destination("https://example.com/favicon.ico")


@pytest.mark.parametrize(
    "url",
    [
        "http://example.com/a",
        "https://example.com:8080/a",
        "https://user:pass@example.com/a",
        "https://example.com/\r\nHost:evil",
    ],
)
def test_rejects_unsafe_icon_urls(url):
    with pytest.raises(ValueError):
        icons._destination(url)


def test_connects_to_validated_ip_with_original_tls_hostname(monkeypatch):
    sock = MagicMock()
    connect = MagicMock(return_value=sock)
    tls = MagicMock()
    monkeypatch.setattr(socket, "create_connection", connect)
    connection = icons._PinnedHTTPSConnection("example.com", "8.8.8.8", 3)
    monkeypatch.setattr(icons, "_tls", tls)
    connection.connect()
    connect.assert_called_once_with(("8.8.8.8", 443), timeout=3)
    tls.wrap_socket.assert_called_once_with(sock, server_hostname="example.com")


def test_discovers_relative_icon_from_final_page_and_sniffs_content(monkeypatch):
    calls = []

    def fetch(url, deadline, **kwargs):
        calls.append(url)
        if len(calls) == 1:
            return (
                b'<link rel="shortcut icon" href="../assets/icon.png">',
                "text/html",
                "https://www.example.com/home/",
            )
        return PNG, "application/octet-stream", url

    monkeypatch.setattr(icons, "_fetch", fetch)
    assert icons.discover_icon("example.com") == (PNG, "image/png")
    assert calls == ["https://example.com/", "https://www.example.com/assets/icon.png"]


def test_falls_back_to_favicon_and_rejects_svg_or_html(monkeypatch):
    monkeypatch.setattr(
        icons,
        "_fetch",
        lambda url, deadline, **kwargs: (
            (b'<link rel="icon" href="/icon.svg">', "text/html", url)
            if url.endswith("/")
            else (b"<svg/>", "image/svg+xml", url)
            if url.endswith("svg")
            else (PNG, "image/png", url)
        ),
    )
    assert icons.discover_icon("example.com") == (PNG, "image/png")
    assert icons._image_type(b"<script>alert(1)</script>") is None


def test_validates_redirect_target_and_bounds_response_size(monkeypatch):
    destination = MagicMock(
        side_effect=[
            ("example.com", "8.8.8.8", "/"),
            ValueError("non-public destination"),
        ]
    )
    response = MagicMock(status=302)
    response.getheader.return_value = "https://internal.example/"
    connection = MagicMock()
    connection.getresponse.return_value = response
    factory = MagicMock(return_value=connection)
    monkeypatch.setattr(icons, "_destination", destination)
    monkeypatch.setattr(icons, "_PinnedHTTPSConnection", factory)
    with pytest.raises(ValueError, match="non-public"):
        icons._fetch("https://example.com/", time.monotonic() + 10)
    assert factory.call_count == 1
    connection.close.assert_called()

    destination.side_effect = None
    destination.return_value = ("example.com", "8.8.8.8", "/")
    response.status = 200
    response.getheader.side_effect = lambda key, default=None: (
        str(icons.MAX_BYTES + 1) if key == "Content-Length" else default
    )
    with pytest.raises(ValueError, match="oversized"):
        icons._fetch("https://example.com/", time.monotonic() + 10)
    response.read1.assert_not_called()


@pytest.mark.asyncio
async def test_caches_success_and_miss_and_coalesces_concurrent_requests(monkeypatch):
    icons._cache.clear()
    discover = MagicMock(
        side_effect=lambda domain: (
            (PNG, "image/png") if domain == "example.com" else None
        )
    )
    monkeypatch.setattr(icons, "discover_icon", discover)
    try:
        values = await asyncio.gather(
            *(icons.get_domain_icon("example.com") for _ in range(5))
        )
        assert values == [(PNG, "image/png")] * 5
        await icons.get_domain_icon("example.com")
        await icons.get_domain_icon("missing.com")
        await icons.get_domain_icon("missing.com")
        assert discover.call_count == 2
    finally:
        icons._cache.clear()


def test_endpoint_checks_domain_ownership_before_discovery(
    client, mock_session, teacher_id, monkeypatch
):
    teacher = make_user(teacher_id, "teacher")
    set_auth_override(client, mock_session, teacher)
    result = MagicMock()
    result.scalar_one_or_none.return_value = None
    mock_session.execute = AsyncMock(return_value=result)
    discover = AsyncMock(return_value=(PNG, "image/png"))
    monkeypatch.setattr("app.routers.teacher_domain_icons.get_domain_icon", discover)
    response = client.get("/api/teacher/domain-icon", params={"domain": "example.com"})
    assert response.status_code == 404
    discover.assert_not_called()
    query = mock_session.execute.await_args.args[0].compile(
        dialect=postgresql.dialect(), compile_kwargs={"literal_binds": True}
    )
    assert str(teacher_id) in str(query)
    assert "example.com" in str(query)
    result.scalar_one_or_none.return_value = 1
    response = client.get("/api/teacher/domain-icon", params={"domain": "example.com"})
    assert response.status_code == 200
    assert response.content == PNG
    assert response.headers["content-type"] == "image/png"
    assert response.headers["x-content-type-options"] == "nosniff"
    discover.return_value = None
    assert (
        client.get(
            "/api/teacher/domain-icon", params={"domain": "example.com"}
        ).status_code
        == 204
    )


def test_large_html_prefix_can_advertise_icon_without_relaxing_image_limit(monkeypatch):
    response = MagicMock(status=200)
    mime = "text/html; charset=utf-8"
    response.getheader.side_effect = lambda key, default=None: {
        "Content-Length": str(icons.MAX_BYTES * 2),
        "Content-Type": mime,
    }.get(key, default)
    prefix = b'<link rel="icon" href="/app.png">'
    response.read1.side_effect = lambda limit: (prefix + b" " * icons.MAX_BYTES)[:limit]
    connection = MagicMock()
    connection.getresponse.return_value = response
    monkeypatch.setattr(
        icons, "_destination", lambda url: ("example.com", "8.8.8.8", "/")
    )
    monkeypatch.setattr(icons, "_PinnedHTTPSConnection", lambda *args: connection)
    body, content_type, _ = icons._fetch(
        "https://example.com/", time.monotonic() + 10, html_prefix=True
    )
    assert len(body) == icons.MAX_BYTES
    assert body.startswith(prefix)
    assert content_type == mime
    mime = "image/png"
    with pytest.raises(ValueError, match="oversized"):
        icons._fetch(
            "https://example.com/icon.png", time.monotonic() + 10, html_prefix=True
        )
