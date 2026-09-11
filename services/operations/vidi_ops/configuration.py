"""Typed non-secret runtime changes. Dangerous identity changes need dedicated flows."""

import os
import re
import tempfile
from pathlib import Path
from zoneinfo import ZoneInfo

from .contracts import digest

FIELDS = {
    "ADMIN_DB_POOL_SIZE": ("integer", 1, 20, "Admin retained connections"),
    "ADMIN_DB_MAX_OVERFLOW": ("integer", 0, 20, "Admin overflow connections"),
    "CORE_DB_MAX_CONNS": ("integer", 1, 30, "Core connections"),
    "CORE_NANOMDM_DB_MAX_CONNS": ("integer", 1, 10, "Core MDM reader connections"),
    "DNS_DB_MAX_CONNS": ("integer", 1, 20, "DNS connections"),
    "NANOMDM_DB_MAX_CONNS": ("integer", 1, 20, "NanoMDM connections"),
    "ACCESS_TOKEN_EXPIRE_MINUTES": ("integer", 5, 1440, "Session duration in minutes"),
    "SCHOOL_TIMEZONE": ("timezone", 0, 0, "School timezone"),
    "EXPECTED_COUNTRY": ("country", 0, 0, "Expected country"),
    "PLAY_INTEGRITY_REQUIRED": (
        "boolean",
        0,
        0,
        "Require Play Integrity configuration",
    ),
}


def validate_changes(changes):
    if not isinstance(changes, dict) or not changes or set(changes) - FIELDS.keys():
        raise ValueError("Choose supported runtime settings")
    result = {}
    for key, value in changes.items():
        kind, minimum, maximum, _ = FIELDS[key]
        if (
            not isinstance(value, str)
            or len(value) > 100
            or not re.fullmatch(r"[A-Za-z0-9_+./-]+", value)
        ):
            raise ValueError("Invalid setting value")
        if kind == "integer" and (
            not value.isdecimal() or not minimum <= int(value) <= maximum
        ):
            raise ValueError(f"{key} must be between {minimum} and {maximum}")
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


def inventory(path: Path):
    text = path.read_text()
    # Only exact allowlisted fields are returned. All other settings expose presence only.
    values = {}
    for line in text.splitlines():
        match = re.match(r"^([A-Z][A-Z0-9_]*)=(.*)$", line)
        if match:
            key, value = match.groups()
            values[key] = value.split(" #", 1)[0].strip().strip("\"'")
    return {
        "revision": digest(text),
        "settings": [
            {
                "key": key,
                "value": values.get(key),
                "type": spec[0],
                "minimum": spec[1],
                "maximum": spec[2],
                "label": spec[3],
                "requires_deployment": True,
            }
            for key, spec in FIELDS.items()
        ],
        "other_settings": [
            {"key": key, "configured": bool(value), "editable": False}
            for key, value in sorted(values.items())
            if key not in FIELDS
        ],
    }


def stage(path: Path, changes):
    changes = validate_changes(changes)
    original = path.read_bytes()
    seen = set()
    lines = []
    for line in original.decode().splitlines():
        key = line.split("=", 1)[0]
        if key in changes:
            if key in seen:
                raise ValueError("Duplicate setting in runtime configuration")
            line = key + "=" + changes[key]
            seen.add(key)
        lines.append(line)
    lines.extend(key + "=" + value for key, value in changes.items() if key not in seen)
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
