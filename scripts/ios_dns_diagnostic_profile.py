#!/usr/bin/env python3
"""Generate a temporary Apple DNS diagnostic .mobileconfig.

The profile targets Vidi's isolated diagnostic DoH listener on port 4443.
It can be generated either without an identity (activation test) or with a
PKCS#12 identity referenced by PayloadCertificateUUID (client-cert test).
The bearer token comes from a dev-only Vidi Maintenance Mode diagnostic session.
"""

from __future__ import annotations

import argparse
import plistlib
import sys
import uuid
from pathlib import Path


def payload_base(identifier: str, display_name: str) -> dict:
    return {
        "PayloadType": "Configuration",
        "PayloadVersion": 1,
        "PayloadIdentifier": identifier,
        "PayloadUUID": str(uuid.uuid4()).upper(),
        "PayloadDisplayName": display_name,
        "PayloadOrganization": "Vidi",
        "PayloadRemovalDisallowed": False,
    }


def child_base(payload_type: str, identifier: str, display_name: str) -> dict:
    return {
        "PayloadType": payload_type,
        "PayloadVersion": 1,
        "PayloadIdentifier": identifier,
        "PayloadUUID": str(uuid.uuid4()).upper(),
        "PayloadDisplayName": display_name,
    }


def main() -> int:
    parser = argparse.ArgumentParser()
    parser.add_argument("--token", required=True, help="active Vidi maintenance DNS diagnostic session token")
    parser.add_argument(
        "--host",
        default="mdm.umitylmz.com",
        help="diagnostic TLS hostname (default: mdm.umitylmz.com)",
    )
    parser.add_argument("--port", type=int, default=4443)
    parser.add_argument("--p12", type=Path, help="optional PKCS#12 identity file")
    parser.add_argument("--p12-password", default="", help="PKCS#12 password")
    parser.add_argument("--output", type=Path, required=True)
    args = parser.parse_args()

    token = args.token.strip()
    if len(token) < 32 or "/" in token:
        parser.error("--token must be at least 32 characters and must not contain '/' ")
    if args.port < 1 or args.port > 65535:
        parser.error("--port must be between 1 and 65535")
    if bool(args.p12) != bool(args.p12_password):
        parser.error("--p12 and --p12-password must be supplied together")

    suffix = uuid.uuid4().hex
    root = payload_base(
        f"com.vidi.dnsdiagnostic.{suffix}",
        "Vidi DNS Diagnostic",
    )
    root["PayloadDescription"] = (
        "Temporary Vidi DNS diagnostic profile. Remove it immediately after testing."
    )

    dns_payload = child_base(
        "com.apple.dnsSettings.managed",
        f"com.vidi.dnsdiagnostic.dns.{suffix}",
        "Vidi Diagnostic DNS",
    )
    dns_settings = {
        "DNSProtocol": "HTTPS",
        "ServerURL": (
            f"https://{args.host}:{args.port}/dns-diagnostic/{token}/dns-query"
        ),
    }
    dns_payload["DNSSettings"] = dns_settings

    contents: list[dict] = []
    if args.p12:
        p12_payload = child_base(
            "com.apple.security.pkcs12",
            f"com.vidi.dnsdiagnostic.identity.{suffix}",
            "Vidi Diagnostic Identity",
        )
        p12_payload["PayloadContent"] = args.p12.read_bytes()
        p12_payload["Password"] = args.p12_password
        dns_settings["PayloadCertificateUUID"] = p12_payload["PayloadUUID"]
        contents.append(p12_payload)

    contents.insert(0, dns_payload)
    root["PayloadContent"] = contents

    args.output.parent.mkdir(parents=True, exist_ok=True)
    with args.output.open("wb") as fh:
        plistlib.dump(root, fh, fmt=plistlib.FMT_XML, sort_keys=False)

    mode = "with PKCS#12 identity" if args.p12 else "without client identity"
    print(f"Wrote {args.output} ({mode})")
    print(f"DoH URL: {dns_settings['ServerURL']}")
    return 0


if __name__ == "__main__":
    sys.exit(main())
