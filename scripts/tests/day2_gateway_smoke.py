"""Exercise the live Day 2 gateway without printing local credentials."""

from __future__ import annotations

import argparse
import base64
import json
from pathlib import Path
import secrets
import socket
import struct
import time
from urllib.error import HTTPError
from urllib.parse import quote, urlencode, urlparse
from urllib.request import Request, urlopen
import uuid


def read_env_value(path: Path, key: str) -> str:
    for raw_line in path.read_text(encoding="utf-8").splitlines():
        line = raw_line.strip()
        if not line or line.startswith("#") or "=" not in line:
            continue
        candidate, value = line.split("=", 1)
        if candidate == key:
            return value
    raise RuntimeError(f"{key} is missing from {path}")


def request(
    base_url: str,
    method: str,
    path: str,
    *,
    bearer: str | None = None,
    body: dict | bytes | None = None,
    content_type: str = "application/json",
    extra_headers: dict[str, str] | None = None,
) -> tuple[int, bytes]:
    headers = {"Accept": "application/json"}
    if bearer:
        headers["Authorization"] = f"Bearer {bearer}"
    if extra_headers:
        headers.update(extra_headers)

    data: bytes | None
    if isinstance(body, dict):
        data = json.dumps(body).encode()
        headers["Content-Type"] = content_type
    else:
        data = body
        if body is not None:
            headers["Content-Type"] = content_type

    req = Request(
        f"{base_url.rstrip('/')}{path}",
        data=data,
        headers=headers,
        method=method,
    )
    try:
        with urlopen(req, timeout=15) as response:
            return response.status, response.read()
    except HTTPError as error:
        return error.code, error.read()


def require_status(label: str, result: tuple[int, bytes], expected: int) -> bytes:
    status, body = result
    if status != expected:
        safe_body = body.decode(errors="replace")[:300]
        raise RuntimeError(
            f"{label}: expected HTTP {expected}, got {status}: {safe_body}"
        )
    print(f"ok: {label}")
    return body


def websocket_client_frame(payload: bytes, opcode: int = 1) -> bytes:
    mask = secrets.token_bytes(4)
    length = len(payload)
    if length < 126:
        header = bytes([0x80 | opcode, 0x80 | length])
    elif length <= 0xFFFF:
        header = bytes([0x80 | opcode, 0x80 | 126]) + struct.pack("!H", length)
    else:
        header = bytes([0x80 | opcode, 0x80 | 127]) + struct.pack("!Q", length)
    masked = bytes(value ^ mask[index % 4] for index, value in enumerate(payload))
    return header + mask + masked


def recv_exact(connection: socket.socket, size: int) -> bytes:
    result = b""
    while len(result) < size:
        chunk = connection.recv(size - len(result))
        if not chunk:
            raise RuntimeError("WebSocket closed before authentication completed")
        result += chunk
    return result


def websocket_server_frame(connection: socket.socket) -> tuple[int, bytes]:
    first, second = recv_exact(connection, 2)
    opcode = first & 0x0F
    length = second & 0x7F
    if second & 0x80:
        raise RuntimeError("WebSocket server sent an invalid masked frame")
    if length == 126:
        length = struct.unpack("!H", recv_exact(connection, 2))[0]
    elif length == 127:
        length = struct.unpack("!Q", recv_exact(connection, 8))[0]
    return opcode, recv_exact(connection, length)


def websocket_upgrade(base_url: str, token: str) -> None:
    parsed = urlparse(base_url)
    if parsed.scheme != "http" or not parsed.hostname:
        raise RuntimeError("Day 2 WebSocket smoke requires an http:// base URL")
    port = parsed.port or 80
    websocket_key = base64.b64encode(secrets.token_bytes(16)).decode()
    upgrade = (
        "GET /api/ws HTTP/1.1\r\n"
        f"Host: {parsed.hostname}:{port}\r\n"
        "Connection: Upgrade\r\n"
        "Upgrade: websocket\r\n"
        "Sec-WebSocket-Version: 13\r\n"
        f"Sec-WebSocket-Key: {websocket_key}\r\n"
        "\r\n"
    ).encode()
    with socket.create_connection((parsed.hostname, port), timeout=10) as connection:
        connection.sendall(upgrade)
        response = b""
        while b"\r\n\r\n" not in response and len(response) < 8192:
            response += connection.recv(1024)
        if not response.startswith(b"HTTP/1.1 101"):
            first_line = response.split(b"\r\n", 1)[0].decode(errors="replace")
            raise RuntimeError(
                f"WebSocket upgrade: expected HTTP 101, got {first_line}"
            )

        auth_frame = json.dumps({"type": "auth", "token": token}).encode()
        connection.sendall(websocket_client_frame(auth_frame))
        opcode, payload = websocket_server_frame(connection)
        if opcode != 1 or json.loads(payload).get("type") != "auth_ok":
            raise RuntimeError(
                "WebSocket did not acknowledge first-frame authentication"
            )
        connection.sendall(websocket_client_frame(b"", opcode=8))
        print("ok: authenticated WebSocket upgrade")


def dns_query(domain: str) -> bytes:
    transaction_id = secrets.randbits(16)
    header = struct.pack("!HHHHHH", transaction_id, 0x0100, 1, 0, 0, 0)
    question = b"".join(
        bytes([len(label)]) + label.encode("ascii") for label in domain.split(".")
    )
    return header + question + b"\x00" + struct.pack("!HH", 1, 1)


def main() -> int:
    parser = argparse.ArgumentParser()
    parser.add_argument("--env-file", type=Path, default=Path("day2.env"))
    parser.add_argument("--base-url", default="http://localhost:8000")
    args = parser.parse_args()

    password = read_env_value(args.env_file, "DEV_PASSWORD")
    login_body = urlencode({"username": "dev", "password": password}).encode()
    login = require_status(
        "dashboard login through gateway",
        request(
            args.base_url,
            "POST",
            "/api/auth/login",
            body=login_body,
            content_type="application/x-www-form-urlencoded",
        ),
        200,
    )
    token = json.loads(login)["access_token"]

    require_status(
        "gateway health",
        request(args.base_url, "GET", "/health"),
        200,
    )
    websocket_upgrade(args.base_url, token)

    existing_devices = json.loads(
        require_status(
            "stale smoke-device lookup",
            request(
                args.base_url,
                "GET",
                "/api/teacher/devices",
                bearer=token,
            ),
            200,
        )
    )["data"]
    for existing_device in existing_devices:
        if existing_device.get("udid", "").startswith("DAY2-SMOKE-"):
            request(
                args.base_url,
                "DELETE",
                f"/api/teacher/devices/{quote(existing_device['id'])}",
                bearer=token,
            )

    suffix = uuid.uuid4().hex[:10]
    student = json.loads(
        require_status(
            "disposable student creation",
            request(
                args.base_url,
                "POST",
                "/api/teacher/students",
                bearer=token,
                body={
                    "role": "student",
                    "name": "Day2",
                    "surname": f"Smoke-{suffix}",
                },
            ),
            201,
        )
    )["data"]
    student_id = student["id"]
    device_uuid: str | None = None

    try:
        enrollment = json.loads(
            require_status(
                "enrollment token creation",
                request(
                    args.base_url,
                    "POST",
                    "/api/teacher/tokens",
                    bearer=token,
                    body={"student_id": student_id, "target_platform": "android"},
                ),
                201,
            )
        )["data"]
        device = json.loads(
            require_status(
                "Android enrollment routed to Core",
                request(
                    args.base_url,
                    "POST",
                    "/api/mdm/enroll",
                    body={
                        "token": enrollment["token"],
                        "udid": f"DAY2-SMOKE-{suffix}",
                        "platform": "android",
                        "name": "Day 2 Gateway Smoke",
                        "model": "API 35",
                        "os_version": "Android 15",
                    },
                ),
                201,
            )
        )["data"]
        device_auth = device["id"]
        device_uuid = device_auth.split(".", 2)[1]

        require_status(
            "authenticated Android heartbeat routed to Core",
            request(
                args.base_url,
                "POST",
                "/api/mdm/checkin",
                body={"os_version": "Android 15", "model": "API 35"},
                extra_headers={"X-Device-ID": device_auth},
            ),
            200,
        )
        require_status(
            "authenticated DoH forwarding routed to DNS",
            request(
                args.base_url,
                "POST",
                "/dns-query",
                body=dns_query("example.com"),
                content_type="application/dns-message",
                extra_headers={
                    "Accept": "application/dns-message",
                    "X-Device-ID": device_auth,
                },
            ),
            200,
        )

        for _ in range(10):
            stats_body = require_status(
                "dashboard DNS stats query",
                request(
                    args.base_url,
                    "GET",
                    f"/api/teacher/dns-stats?device_id={quote(device_uuid)}",
                    bearer=token,
                ),
                200,
            )
            if json.loads(stats_body)["data"]["total"] > 0:
                print("ok: DNS activity persisted for dashboard visibility")
                break
            time.sleep(0.25)
        else:
            raise RuntimeError("DNS activity did not reach dashboard stats")
    finally:
        if device_uuid is not None:
            request(
                args.base_url,
                "DELETE",
                f"/api/teacher/devices/{quote(device_uuid)}",
                bearer=token,
            )
        request(
            args.base_url,
            "DELETE",
            f"/api/teacher/students/{quote(student_id)}",
            bearer=token,
        )

    return 0


if __name__ == "__main__":
    raise SystemExit(main())
