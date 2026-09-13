"""Opt-in local Docker acceptance using the actual Admin/Core/DNS images.

Build vidi-operations-config-{admin,core,dns}:local from their normal Dockerfiles
first. Only a unique fixture project and labelled one-shot probes are used.
"""

import datetime
import json
import os
import subprocess
import sys
import tempfile
import time
import uuid
from pathlib import Path

from cryptography import x509
from cryptography.hazmat.primitives import hashes, serialization
from cryptography.hazmat.primitives.asymmetric import rsa
from cryptography.x509.oid import NameOID

REPO = Path(__file__).resolve().parents[3]
sys.path.insert(0, str(REPO / "services/operations"))
os.environ["PYTHONPATH"] = str(REPO / "services/operations")

from vidi_ops.configuration import stage
from vidi_ops.configuration_preflight import validate_candidate
from vidi_ops.executor import Adapter

SERVER = """import http.server, pathlib, ssl, struct
class Resolver(http.server.BaseHTTPRequestHandler):
    def log_message(self, *_): pass
    def do_POST(self):
        body = self.rfile.read(int(self.headers.get('Content-Length', '0')))
        if self.path != '/dns-query' or body[12:] != b'\\x00\\x00\\x02\\x00\\x01':
            self.send_error(400); return
        mode = pathlib.Path('/fixture/mode').read_text().strip()
        self.send_response(200)
        self.send_header('Content-Type', 'text/html' if mode == 'invalid' else 'application/dns-message')
        self.end_headers()
        answer = b'\\x01a\\x0croot-servers\\x03net\\x00'
        packet = body[:2] + struct.pack('!HHHHH', 0x8180, 1, 1, 0, 0) + body[12:] + b'\\xc0\\x0c' + struct.pack('!HHIH', 2, 1, 60, len(answer)) + answer
        self.wfile.write(b'private-response-canary' if mode == 'invalid' else packet)
server = http.server.HTTPServer(('0.0.0.0', 8443), Resolver)
context = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
context.load_cert_chain('/fixture/ca.crt', '/fixture/ca.key')
server.socket = context.wrap_socket(server.socket, server_side=True)
server.serve_forever()
"""


def docker(*args, cwd, timeout=60):
    result = subprocess.run(
        ["docker", *args],
        cwd=cwd,
        capture_output=True,
        text=True,
        timeout=timeout,
        check=False,
    )
    if result.returncode:
        # This fixture uses only synthetic values; product helpers still suppress
        # raw command output. Keep CLI failures bounded in the test diagnostic.
        raise AssertionError(result.stderr[-2000:])
    return result.stdout.strip()


def run():
    project = "vidi-config-acceptance-" + uuid.uuid4().hex
    with tempfile.TemporaryDirectory(
        prefix="config-native-", dir=REPO / "tmp"
    ) as temporary:
        root = Path(temporary).resolve()
        assert root.is_relative_to((REPO / "tmp").resolve())
        fixture = root / "fixture"
        fixture.mkdir()
        (fixture / "mode").write_text("valid")
        (fixture / "server.py").write_text(SERVER)
        key = rsa.generate_private_key(public_exponent=65537, key_size=2048)
        subject = x509.Name([x509.NameAttribute(NameOID.COMMON_NAME, "resolver")])
        now = datetime.datetime.now(datetime.UTC)
        certificate = (
            x509.CertificateBuilder()
            .subject_name(subject)
            .issuer_name(subject)
            .public_key(key.public_key())
            .serial_number(x509.random_serial_number())
            .not_valid_before(now - datetime.timedelta(minutes=1))
            .not_valid_after(now + datetime.timedelta(hours=2))
            .add_extension(
                x509.BasicConstraints(ca=True, path_length=None), critical=True
            )
            .add_extension(
                x509.SubjectAlternativeName([x509.DNSName("resolver")]), critical=False
            )
            .sign(key, hashes.SHA256())
        )
        (fixture / "ca.crt").write_bytes(
            certificate.public_bytes(serialization.Encoding.PEM)
        )
        (fixture / "ca.key").write_bytes(
            key.private_bytes(
                serialization.Encoding.PEM,
                serialization.PrivateFormat.PKCS8,
                serialization.NoEncryption(),
            )
        )
        original = (
            "RP_NAME=Vidi\nSCHOOL_TIMEZONE=Europe/Istanbul\nEXPECTED_COUNTRY=TR\n"
            "DNS_UPSTREAM=https://resolver:8443/dns-query\nSSL_CERT_FILE=/fixture/ca.crt\n"
            "PLAY_INTEGRITY_REQUIRED=false\nDATABASE_URL=postgresql://unreachable:1/no_connection\n"
            + "".join(
                name + "=private-fixture-canary\n"
                for name in [
                    "SECRET_KEY",
                    "DEV_PASSWORD",
                    "NANOMDM_WEBHOOK_KEY",
                    "NANOMDM_API_KEY",
                ]
            )
        ).encode()
        (root / ".env").write_bytes(original)
        (root / ".deploy").mkdir()
        (root / ".deploy/image-tag.env").write_text("VIDI_IMAGE_TAG=1.4.2\n")
        config = {
            "name": project,
            "services": {
                name: {
                    "image": f"vidi-operations-config-{name}:local",
                    "env_file": "${DAY2_ENV_FILE:-.env}",
                    "logging": {
                        "driver": "json-file",
                        "options": {"max-size": "10m", "max-file": "3"},
                    },
                    "volumes": [
                        {
                            "type": "bind",
                            "source": str(fixture),
                            "target": "/fixture",
                            "read_only": True,
                        }
                    ],
                }
                for name in ["admin", "core", "dns"]
            },
        }
        config["services"]["resolver"] = {
            "image": "vidi-operations-config-admin:local",
            "entrypoint": ["python", "/fixture/server.py"],
            "volumes": [
                {
                    "type": "bind",
                    "source": str(fixture),
                    "target": "/fixture",
                    "read_only": True,
                }
            ],
            "labels": {"vidi.configuration-fixture": project},
        }
        compose_file = root / "docker-compose.yml"
        compose_file.write_text(json.dumps(config))
        compose = ["compose", "-p", project, "-f", str(compose_file)]
        try:
            docker(
                *compose,
                "up",
                "--detach",
                "--no-deps",
                "--pull",
                "never",
                "resolver",
                cwd=root,
            )
            # The service stays local to the fixture's network; no published port.
            for attempt in range(20):
                result = subprocess.run(
                    [
                        "docker",
                        *compose,
                        "exec",
                        "-T",
                        "resolver",
                        "python",
                        "-c",
                        "import socket; socket.create_connection(('127.0.0.1',8443),1).close()",
                    ],
                    cwd=root,
                    capture_output=True,
                    timeout=10,
                    check=False,
                )
                if result.returncode == 0:
                    break
                time.sleep(0.2)
            else:
                raise AssertionError("Fixture TLS resolver did not start")
            adapter = Adapter(root, "production", root / "state")
            changes = {
                "RP_NAME": "Vidi İlkokulu",
                "DNS_UPSTREAM": "https://resolver:8443/dns-query",
            }
            _, candidate = stage(root / ".env", changes)
            validate_candidate(adapter, candidate, changes)
            assert (root / ".env").read_bytes() == original
            print(
                "PASS: actual application images accept the private candidate before any live-file write",
                flush=True,
            )
            _, candidate = stage(root / ".env", {"PLAY_INTEGRITY_REQUIRED": "true"})
            try:
                validate_candidate(
                    adapter, candidate, {"PLAY_INTEGRITY_REQUIRED": "true"}
                )
            except ValueError as error:
                assert "(core)" in str(error) and "private" not in str(error)
            else:
                raise AssertionError("Required missing credentials accepted")
            assert (root / ".env").read_bytes() == original
            print(
                "PASS: actual Core rejects missing required Integrity configuration without starting workers",
                flush=True,
            )
            (fixture / "mode").write_text("invalid")
            _, candidate = stage(root / ".env", changes)
            try:
                validate_candidate(adapter, candidate, changes)
            except ValueError as error:
                assert "(dns)" in str(error) and "private" not in str(error)
            else:
                raise AssertionError("Invalid resolver response accepted")
            assert (root / ".env").read_bytes() == original
            print(
                "PASS: actual DNS rejects invalid HTTPS protocol response; live configuration retained",
                flush=True,
            )
            (fixture / "mode").write_text("valid")
            config["services"]["admin"]["environment"] = {"RP_NAME": "Compose override"}
            compose_file.write_text(json.dumps(config))
            try:
                validate_candidate(adapter, candidate, changes)
            except ValueError as error:
                assert "(dependencies)" in str(error)
            else:
                raise AssertionError("Compose override accepted")
            print(
                "PASS: real Compose override rejected before service probes", flush=True
            )
            probes = docker(
                "ps",
                "--all",
                "--quiet",
                "--filter",
                f"label=com.docker.compose.project={project}",
                "--filter",
                "label=io.vidi.configuration-probe",
                cwd=root,
            )
            assert not probes, "Preflight containers remained"
        finally:
            docker(*compose, "down", "--remove-orphans", cwd=root)
        assert not docker(
            "ps",
            "--all",
            "--quiet",
            "--filter",
            f"label=com.docker.compose.project={project}",
            cwd=root,
        )
        print(
            "PASS: exact disposable project cleaned up; no production resources used",
            flush=True,
        )


if __name__ == "__main__":
    run()
