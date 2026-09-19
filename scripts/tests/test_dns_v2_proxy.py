"""Exercise real nginx TLS negotiation and redaction, including malformed paths."""

import json
import re
import shutil
import socket
import ssl
import subprocess
import time
from pathlib import Path

import pytest

ROOT = Path(__file__).resolve().parents[2]


def free_port():
    with socket.socket() as sock:
        sock.bind(("127.0.0.1", 0))
        return sock.getsockname()[1]


def test_dns_listener_and_secret_redaction(tmp_path):
    nginx = shutil.which("nginx")
    if not nginx:
        pytest.skip("nginx is required for the live proxy contract")
    tls_port, http_port = free_port(), free_port()
    cert, key = tmp_path / "cert.pem", tmp_path / "key.pem"
    subprocess.run(
        [
            "openssl",
            "req",
            "-x509",
            "-newkey",
            "rsa:2048",
            "-nodes",
            "-keyout",
            str(key),
            "-out",
            str(cert),
            "-days",
            "1",
            "-subj",
            "/CN=dns.example.test",
        ],
        check=True,
        capture_output=True,
    )
    config = (ROOT / "services/proxy/vidi.conf").read_text()
    for name, value in {
        "VIDI_DOMAIN": "vidi.example.test",
        "PANEL_DOMAIN": "panel.example.test",
        "MDM_DOMAIN": "mdm.example.test",
        "DNS_PUBLIC_HOST": "dns.example.test",
        "DNS_PROXY_AUTH_KEY": "test-proxy-key",
    }.items():
        config = config.replace("${" + name + "}", value)
    config = config.replace(
        "listen 8443 ssl;", f"listen 127.0.0.1:{tls_port} ssl;"
    ).replace("listen 8080;", f"listen 127.0.0.1:{http_port};")
    # Ubuntu 1.24 uses the listen parameter; TLS/auth/log semantics are identical.
    version = subprocess.run(
        [nginx, "-v"], capture_output=True, text=True, check=True
    ).stderr
    if "nginx/1.24." in version:
        config = config.replace("http2 on;", "")
    config = (
        config.replace("/etc/nginx/tls/fullchain.pem", str(cert))
        .replace("/etc/nginx/tls/privkey.pem", str(key))
        .replace("/etc/nginx/certs/vidi_ca.crt", str(cert))
    )
    # A closed local port intentionally exercises nginx's upstream-error path.
    config = re.sub(
        r"http://(?:core|admin|mdm|dns):\d+", f"http://127.0.0.1:{free_port()}", config
    )
    config_path = tmp_path / "nginx.conf"
    config_path.write_text(
        f"pid {tmp_path}/nginx.pid;\nerror_log {tmp_path}/startup.log;\nevents {{}}\nhttp {{\naccess_log {tmp_path}/normal.log;\nclient_body_temp_path {tmp_path}/body;\nproxy_temp_path {tmp_path}/proxy;\n"
        + config
        + "\n}\n"
    )
    subprocess.run(
        [nginx, "-t", "-p", str(tmp_path), "-c", str(config_path)],
        check=True,
        capture_output=True,
    )
    log = tmp_path / "requests.log"
    with log.open("wb") as output:
        process = subprocess.Popen(
            [nginx, "-p", str(tmp_path), "-c", str(config_path), "-g", "daemon off;"],
            stdout=output,
            stderr=output,
        )
        try:
            for _ in range(100):
                try:
                    socket.create_connection(
                        ("127.0.0.1", tls_port), timeout=0.1
                    ).close()
                    break
                except OSError:
                    time.sleep(0.02)
            secret = "sensitive-credential-that-must-never-be-logged"
            device = "12345678-1234-4234-8234-123456789abc"
            for host, cert_requested in [
                ("dns.example.test", False),
                ("mdm.example.test", True),
            ]:
                messages = []
                context = ssl._create_unverified_context()
                context.maximum_version = ssl.TLSVersion.TLSv1_2
                context._msg_callback = lambda *args, messages=messages: (
                    messages.append(args[4])
                )
                with context.wrap_socket(
                    socket.create_connection(("127.0.0.1", tls_port)),
                    server_hostname=host,
                ) as conn:
                    conn.sendall(
                        f"GET /dns-query/{device}/{secret}?dns=private-wire-data HTTP/1.1\r\nHost: {host}\r\nConnection: close\r\n\r\n".encode()
                    )
                    response = b""
                    while chunk := conn.recv(65536):
                        response += chunk
                assert (13 in messages) == cert_requested, (
                    "TLS CertificateRequest boundary changed"
                )
                assert secret.encode() not in response
            for method, path in [
                ("GET", f"/dns-query/{device}/{secret}/extra"),
                ("POST", f"/dns-query/bad/{secret}"),
                ("GET", f"/dns-query/../{secret}"),
                ("GET", f"/unknown/{secret}"),
            ]:
                with ssl._create_unverified_context().wrap_socket(
                    socket.create_connection(("127.0.0.1", tls_port)),
                    server_hostname="dns.example.test",
                ) as conn:
                    conn.sendall(
                        f"{method} {path}?dns=private-wire-data HTTP/1.1\r\nHost: dns.example.test\r\nContent-Length: 0\r\nConnection: close\r\n\r\n".encode()
                    )
                    while conn.recv(65536):
                        pass
            for host in ["vidi.example.test", "panel.example.test", "mdm.example.test"]:
                with ssl._create_unverified_context().wrap_socket(
                    socket.create_connection(("127.0.0.1", tls_port)),
                    server_hostname=host,
                ) as conn:
                    conn.sendall(
                        f"GET /api/normal-traffic HTTP/1.1\r\nHost: {host}\r\nConnection: close\r\n\r\n".encode()
                    )
                    while conn.recv(65536):
                        pass
        finally:
            process.terminate()
            process.wait(timeout=10)
    normal = (tmp_path / "normal.log").read_text()
    assert normal.count("/api/normal-traffic") == 3
    assert "dns.proxy_request" not in normal
    assert "/api/normal-traffic" in (tmp_path / "startup.log").read_text()
    logs = log.read_text() + (tmp_path / "startup.log").read_text() + normal
    assert secret not in logs
    assert "private-wire-data" not in logs
    events = [
        json.loads(line)
        for line in log.read_text().splitlines()
        if line.startswith('{"time"')
    ]
    assert len(events) == 6  # Only the six DNS requests; no Panel/API/MDM traffic.
    assert all(event["device_id"] == "" for event in events)
    assert any(
        event["claimed_device_id"] == device
        and event["device_id"] == ""
        and event["dns_auth_mode"] == "url_credential_v2"
        for event in events
    )
    for event in events:
        assert {
            "request_id",
            "method",
            "status",
            "upstream_status",
            "request_time",
            "remote_ip",
            "dns_auth_mode",
        } <= event.keys()
