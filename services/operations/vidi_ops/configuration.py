"""Typed non-secret runtime changes. Dangerous identity changes need dedicated flows."""

import os
import re
import tempfile
from decimal import Decimal
from pathlib import Path
from urllib.parse import urlsplit
from zoneinfo import ZoneInfo

from .configuration_catalog import CATALOG
from .configuration_observation import (
    catalog_inventory,
    file_value,
    public_value,
    read_file,
)
from .contracts import digest

FIELDS = {
    "ADMIN_DB_POOL_SIZE": ("integer", 1, 20, "Admin retained connections"),
    "ADMIN_DB_MAX_OVERFLOW": ("integer", 0, 20, "Admin overflow connections"),
    "CORE_DB_MAX_CONNS": ("integer", 1, 30, "Core connections"),
    "CORE_NANOMDM_DB_MAX_CONNS": ("integer", 1, 10, "Core MDM reader connections"),
    "DNS_DB_MAX_CONNS": ("integer", 1, 20, "DNS connections"),
    "NANOMDM_DB_MAX_CONNS": ("integer", 1, 20, "NanoMDM connections"),
    # Authentication retains a seven-day minimum for legacy short settings.
    # Offer only effective values, with a bounded thirty-day operator choice.
    "ACCESS_TOKEN_EXPIRE_MINUTES": (
        "integer",
        10080,
        43200,
        "Session duration in minutes",
    ),
    "RP_NAME": ("label", 1, 80, "Passkey display name"),
    "DNS_UPSTREAM": ("doh_url", 0, 0, "Upstream DNS-over-HTTPS resolver"),
    "SCHOOL_TIMEZONE": ("timezone", 0, 0, "School timezone"),
    "EXPECTED_COUNTRY": ("country", 0, 0, "Expected country"),
    "PLAY_INTEGRITY_REQUIRED": (
        "boolean",
        0,
        0,
        "Require Play Integrity configuration",
    ),
    "DNS_RATE_LIMIT_RATE": ("decimal", 0.1, 1000, "DNS requests per second"),
    "DNS_RATE_LIMIT_BURST": ("decimal", 1, 1000, "DNS request burst"),
    "DNS_PREAUTH_RATE_LIMIT_RATE": (
        "decimal",
        0.1,
        100,
        "DNS pre-authentication requests per second",
    ),
    "DNS_PREAUTH_RATE_LIMIT_BURST": ("decimal", 1, 200, "DNS pre-authentication burst"),
    "DNS_V2_PREDB_RATE_LIMIT_RATE": (
        "decimal",
        100,
        10000,
        "DNS v2 requests per second per source before database access",
    ),
    "DNS_V2_PREDB_RATE_LIMIT_BURST": (
        "decimal",
        1000,
        20000,
        "DNS v2 shared-NAT source burst before database access",
    ),
    "MAX_WS_CONNS_PER_TEACHER": ("integer", 1, 50, "WebSocket connections per teacher"),
    "SENTRY_TRACES_SAMPLE_RATE": ("decimal", 0, 1, "Tracing sample rate"),
    "SENTRY_ENVIRONMENT": ("identifier", 0, 0, "Error reporting environment"),
}


def validate_changes(changes):
    if not isinstance(changes, dict) or not changes or set(changes) - FIELDS.keys():
        raise ValueError("Choose supported runtime settings")
    result = {}
    for key, value in changes.items():
        kind, minimum, maximum, _ = FIELDS[key]
        if not isinstance(value, str) or len(value) > (
            256 if kind == "doh_url" else 100
        ):
            raise ValueError("Invalid setting value")
        if kind == "label":
            if not 1 <= len(value) <= 80 or public_value("label", value) is None:
                raise ValueError(
                    "Use a display name of 1 to 80 letters, numbers, spaces, periods, hyphens or underscores"
                )
        elif kind == "doh_url":
            if (
                public_value("url", value) is None
                or urlsplit(value).scheme != "https"
                or not re.fullmatch(r"https://[A-Za-z0-9._:/-]+", value)
            ):
                raise ValueError(
                    "Use an HTTPS resolver URL without credentials, query parameters or fragments"
                )
        elif not re.fullmatch(r"[A-Za-z0-9_+./-]+", value):
            raise ValueError("Invalid setting value")
        if kind == "integer" and (
            not value.isdecimal() or not minimum <= int(value) <= maximum
        ):
            raise ValueError(f"{key} must be between {minimum} and {maximum}")
        if kind == "decimal" and (
            not re.fullmatch(r"[0-9]{1,6}(?:\.[0-9]{1,6})?", value)
            or not Decimal(str(minimum)) <= Decimal(value) <= Decimal(str(maximum))
        ):
            raise ValueError(f"{key} must be between {minimum} and {maximum}")
        if kind == "identifier" and not re.fullmatch(
            r"[A-Za-z0-9][A-Za-z0-9_.-]{0,63}", value
        ):
            raise ValueError("Expected a short environment name")
        if kind == "boolean" and value not in {"true", "false"}:
            raise ValueError("Expected true or false")
        if kind == "country" and not re.fullmatch(r"[A-Z]{2}", value):
            raise ValueError("Expected a two-letter country code")
        if kind == "timezone":
            try:
                ZoneInfo(value)
            except Exception as exc:
                raise ValueError("Unknown timezone") from exc
        result[key] = value
    return result


def inventory(path: Path, observed=None):
    with path.open(encoding="utf-8") as source:
        text = source.read(1048577)
    if len(text) > 1048576:
        raise ValueError("Runtime configuration exceeds the inspection limit")
    values = read_file(text)
    return {
        **catalog_inventory(text, FIELDS, observed),
        "revision": digest(text),
        "settings": [
            {
                "key": key,
                "value": file_value(CATALOG[key], values.get(key)).get("value"),
                "type": spec[0],
                "minimum": spec[1],
                "maximum": spec[2],
                "label": spec[3],
                "requires_deployment": True,
            }
            for key, spec in FIELDS.items()
        ],
        "other_settings": [
            {"key": key, "configured": value["status"] != "empty", "editable": False}
            for key, value in sorted(values.items())[:500]
            if key not in FIELDS
        ],
    }


def stage(path: Path, changes):
    changes = validate_changes(changes)
    original = path.read_bytes()
    entries = read_file(original.decode())
    lines = original.decode().splitlines()
    for key, value in changes.items():
        # Labels can contain spaces. Single quotes have literal semantics in
        # both Compose dotenv and shell; validation excludes quote characters.
        encoded = "'" + value + "'" if FIELDS[key][0] in {"label", "doh_url"} else value
        entry = entries.get(key)
        if entry is None:
            lines.append(key + "=" + encoded)
        elif entry["status"] in {"duplicate", "unresolved"}:
            raise ValueError(
                "Ambiguous setting in runtime configuration; restore a known configuration"
            )
        else:
            lines[entry["line"]] = key + "=" + encoded
    return original, ("\n".join(lines) + "\n").encode()


def atomic_write(path: Path, value: bytes):
    # Never write in place: a process crash must leave an entire previous/candidate file.
    info = path.stat() if path.exists() else None
    fd, temporary = tempfile.mkstemp(prefix=".vidi-config-", dir=path.parent)
    try:
        if info and hasattr(os, "fchown"):
            os.fchown(fd, info.st_uid, info.st_gid)
        os.chmod(temporary, 0o600)
        with os.fdopen(fd, "wb") as target:
            target.write(value)
            target.flush()
            os.fsync(target.fileno())
        os.replace(temporary, path)
        if os.name == "posix":
            directory = os.open(path.parent, os.O_DIRECTORY)
            try:
                os.fsync(directory)
            finally:
                os.close(directory)
    finally:
        if os.path.exists(temporary):
            os.unlink(temporary)
