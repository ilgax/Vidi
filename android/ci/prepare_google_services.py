#!/usr/bin/env python3
"""Decode and validate the CI-injected Firebase Android configuration."""

from __future__ import annotations

import base64
import binascii
import json
import os
from pathlib import Path
import sys


PACKAGE_NAME = "com.vidi.android"
SECRET_NAME = "ANDROID_GOOGLE_SERVICES_JSON_BASE64"


def ci_placeholder_config() -> bytes:
    """Return a non-production Firebase config for compile-only CI jobs."""
    return json.dumps(
        {
            "project_info": {
                "project_number": "1234567890",
                "project_id": "vidi-ci-placeholder",
            },
            "client": [
                {
                    "client_info": {
                        "mobilesdk_app_id": "1:1234567890:android:0000000000000000",
                        "android_client_info": {"package_name": PACKAGE_NAME},
                    },
                    "api_key": [{"current_key": "ci-placeholder-not-a-real-api-key"}],
                }
            ],
            "configuration_version": "1",
        },
        separators=(",", ":"),
    ).encode()


def decode_config(encoded: str) -> bytes:
    try:
        return base64.b64decode("".join(encoded.split()), validate=True)
    except (binascii.Error, ValueError) as exc:
        raise ValueError(f"{SECRET_NAME} is not valid Base64") from exc


def validate_config(raw: bytes) -> None:
    try:
        config = json.loads(raw)
    except (UnicodeDecodeError, json.JSONDecodeError) as exc:
        raise ValueError("decoded Firebase Android configuration is not valid JSON") from exc

    project_info = config.get("project_info")
    if not isinstance(project_info, dict) or not all(
        isinstance(project_info.get(field), str) and project_info[field]
        for field in ("project_number", "project_id")
    ):
        raise ValueError("Firebase Android configuration has incomplete project_info")

    clients = config.get("client")
    if not isinstance(clients, list):
        raise ValueError("Firebase Android configuration has no clients")

    for client in clients:
        client_info = client.get("client_info", {}) if isinstance(client, dict) else {}
        android_info = client_info.get("android_client_info", {})
        package_name = android_info.get("package_name")
        app_id = client_info.get("mobilesdk_app_id")
        api_keys = client.get("api_key", []) if isinstance(client, dict) else []
        has_api_key = any(
            isinstance(item, dict) and isinstance(item.get("current_key"), str) and item["current_key"]
            for item in api_keys
        )
        if package_name == PACKAGE_NAME and isinstance(app_id, str) and app_id and has_api_key:
            return

    raise ValueError(f"Firebase Android configuration has no complete {PACKAGE_NAME} client")


def main() -> int:
    allow_placeholder = len(sys.argv) == 3 and sys.argv[2] == "--allow-placeholder"
    if len(sys.argv) not in (2, 3) or (len(sys.argv) == 3 and not allow_placeholder):
        print(
            "usage: prepare_google_services.py OUTPUT [--allow-placeholder]",
            file=sys.stderr,
        )
        return 2

    output = Path(sys.argv[1])
    try:
        encoded = os.environ.get(SECRET_NAME, "")
        if encoded:
            raw = decode_config(encoded)
        elif allow_placeholder:
            raw = ci_placeholder_config()
        else:
            print(f"{SECRET_NAME} is required", file=sys.stderr)
            return 1

        validate_config(raw)
        output.parent.mkdir(parents=True, exist_ok=True)
        output.write_bytes(raw)
        output.chmod(0o600)
    except (OSError, ValueError) as exc:
        output.unlink(missing_ok=True)
        print(str(exc), file=sys.stderr)
        return 1
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
