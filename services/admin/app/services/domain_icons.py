"""Bounded, cached favicon discovery from public HTTPS sites.

Every hop resolves and validates its destination, then connects to that exact IP
while retaining the original hostname for TLS verification and the Host header.
"""

import asyncio
import http.client
import ipaddress
import re
import socket
import ssl
import time
from collections import OrderedDict
from html.parser import HTMLParser
from urllib.parse import urljoin, urlsplit

MAX_BYTES = 256 * 1024
MAX_CACHE_ENTRIES = 128
Icon = tuple[bytes, str]
_cache: OrderedDict[str, tuple[float, Icon | None]] = OrderedDict()
_pending: dict[str, asyncio.Task[Icon | None]] = {}
_slots = asyncio.Semaphore(4)
_tls = ssl.create_default_context()


def normalize_domain(value: str) -> str:
    if len(value) > 254 or value != value.strip():
        raise ValueError("invalid domain")
    domain = value.rstrip(".").encode("idna").decode("ascii").lower()
    if len(domain) > 253 or "." not in domain:
        raise ValueError("invalid domain")
    if not all(
        re.fullmatch(r"[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?", label)
        for label in domain.split(".")
    ):
        raise ValueError("invalid domain")
    if domain.rsplit(".", 1)[-1].isdigit():
        raise ValueError("IP literals are not domains")
    return domain


def _public_address(address: str) -> bool:
    ip = ipaddress.ip_address(address)
    if not ip.is_global or ip.is_multicast:
        return False
    if isinstance(ip, ipaddress.IPv6Address):
        # Reject transition mechanisms that could tunnel to a private IPv4 host.
        if ip.ipv4_mapped or ip.sixtofour or ip.teredo:
            return False
        if ip in ipaddress.ip_network("64:ff9b::/96") or ip in ipaddress.ip_network(
            "64:ff9b:1::/48"
        ):
            return False
    return True


def _destination(url: str) -> tuple[str, str, str]:
    if len(url) > 2048 or any(ord(char) < 33 or ord(char) == 127 for char in url):
        raise ValueError("invalid URL")
    parts = urlsplit(url)
    if (
        parts.scheme != "https"
        or parts.username
        or parts.password
        or parts.port not in (None, 443)
    ):
        raise ValueError("only public HTTPS is supported")
    host = normalize_domain(parts.hostname or "")
    addresses = socket.getaddrinfo(host, 443, type=socket.SOCK_STREAM)
    ips = [address[4][0] for address in addresses]
    if not ips or not all(_public_address(ip) for ip in ips):
        raise ValueError("non-public destination")
    path = parts.path or "/"
    if parts.query:
        path += "?" + parts.query
    return host, ips[0], path


class _PinnedHTTPSConnection(http.client.HTTPSConnection):
    def __init__(self, host: str, address: str, timeout: float):
        super().__init__(host, timeout=timeout, context=_tls)
        self.address = address

    def connect(self) -> None:
        sock = socket.create_connection((self.address, 443), timeout=self.timeout)
        try:
            self.sock = _tls.wrap_socket(sock, server_hostname=self.host)
        except Exception:
            sock.close()
            raise


def _fetch(
    url: str, deadline: float, *, html_prefix: bool = False
) -> tuple[bytes, str, str]:
    for _ in range(3):
        host, address, path = _destination(url)
        remaining = deadline - time.monotonic()
        if remaining <= 0:
            raise TimeoutError()
        connection = _PinnedHTTPSConnection(host, address, min(3, remaining))
        try:
            connection.request(
                "GET",
                path,
                headers={
                    "User-Agent": "Vidi-Favicon/1.0",
                    "Accept": "text/html,image/png,image/jpeg,image/gif,image/webp,image/x-icon",
                    "Accept-Encoding": "identity",
                },
            )
            response = connection.getresponse()
            if response.status in (301, 302, 303, 307, 308):
                location = response.getheader("Location")
                if not location:
                    raise ValueError("missing redirect")
                url = urljoin(url, location)
                continue
            if (
                response.status != 200
                or response.getheader("Content-Encoding", "identity").lower()
                != "identity"
            ):
                raise ValueError("unusable response")
            content_type = response.getheader("Content-Type", "")
            partial = (
                html_prefix
                and content_type.lower().split(";", 1)[0].strip() == "text/html"
            )
            if (
                not partial
                and int(response.getheader("Content-Length", "0")) > MAX_BYTES
            ):
                raise ValueError("oversized response")
            body = bytearray()
            while len(body) <= MAX_BYTES:
                if time.monotonic() >= deadline:
                    raise TimeoutError()
                chunk = response.read1(min(16 * 1024, MAX_BYTES + 1 - len(body)))
                if not chunk:
                    return bytes(body), response.getheader("Content-Type", ""), url
                body.extend(chunk)
                if partial and len(body) >= MAX_BYTES:
                    return bytes(body[:MAX_BYTES]), content_type, url
            raise ValueError("oversized response")
        finally:
            connection.close()
    raise ValueError("too many redirects")


def _image_type(data: bytes) -> str | None:
    if data.startswith(b"\x89PNG\r\n\x1a\n"):
        return "image/png"
    if data.startswith(b"\xff\xd8\xff"):
        return "image/jpeg"
    if data.startswith((b"GIF87a", b"GIF89a")):
        return "image/gif"
    if data.startswith(b"\x00\x00\x01\x00"):
        return "image/x-icon"
    if data.startswith(b"RIFF") and data[8:12] == b"WEBP":
        return "image/webp"
    return None


class _IconLinks(HTMLParser):
    def __init__(self) -> None:
        super().__init__()
        self.links: list[str] = []

    def handle_starttag(self, tag: str, attrs: list[tuple[str, str | None]]) -> None:
        attributes = dict(attrs)
        rel = (attributes.get("rel") or "").lower().split()
        href = attributes.get("href")
        if (
            tag == "link"
            and href
            and len(self.links) < 8
            and any(
                value in rel
                for value in (
                    "icon",
                    "apple-touch-icon",
                    "apple-touch-icon-precomposed",
                )
            )
        ):
            self.links.append(href)


def discover_icon(domain: str) -> Icon | None:
    deadline = time.monotonic() + 12
    root = f"https://{normalize_domain(domain)}/"
    candidates: list[str] = []
    try:
        body, content_type, final_url = _fetch(root, deadline, html_prefix=True)
        if "text/html" in content_type.lower():
            parser = _IconLinks()
            parser.feed(body.decode("utf-8", errors="replace"))
            candidates.extend(urljoin(final_url, href) for href in parser.links)
        candidates.append(urljoin(final_url, "/favicon.ico"))
    except (OSError, ValueError, http.client.HTTPException):
        pass
    candidates.append(urljoin(root, "/favicon.ico"))
    # Bound attempts even when a page advertises many broken icons.
    for candidate in list(dict.fromkeys(candidates))[:4]:
        if time.monotonic() >= deadline:
            break
        try:
            body, _, _ = _fetch(candidate, deadline)
            content_type = _image_type(body)
            if content_type:
                return body, content_type
        except (OSError, ValueError, http.client.HTTPException):
            continue
    return None


async def _load(domain: str) -> Icon | None:
    try:
        async with _slots:
            icon = await asyncio.to_thread(discover_icon, domain)
        _cache[domain] = (time.monotonic() + (86400 if icon else 3600), icon)
        _cache.move_to_end(domain)
        while len(_cache) > MAX_CACHE_ENTRIES:
            _cache.popitem(last=False)
        return icon
    finally:
        _pending.pop(domain, None)


async def get_domain_icon(domain: str) -> Icon | None:
    domain = normalize_domain(domain)
    cached = _cache.get(domain)
    if cached and cached[0] > time.monotonic():
        _cache.move_to_end(domain)
        return cached[1]
    if domain not in _pending:
        if len(_pending) >= 32:
            return None
        _pending[domain] = asyncio.create_task(_load(domain))
    # One cancelled HTTP request must not cancel discovery for other viewers.
    return await asyncio.shield(_pending[domain])
