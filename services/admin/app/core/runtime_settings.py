"""Server settings a developer edits in the dashboard instead of the .env file.

Values live in one system_settings row as a JSON object. Each service reads
that row every REFRESH_INTERVAL and uses, per key, the saved value, else the
.env value, else the built-in default. Removing a saved value falls back to
the .env value again, so an existing .env keeps working unchanged.

Core and DNS read the same row (runtime_settings.go in each service) and must
accept every value this module accepts.
"""

import asyncio
import logging
import os
import re
from collections.abc import Callable
from dataclasses import dataclass
from typing import Any
from urllib.parse import urlsplit
from zoneinfo import ZoneInfo, ZoneInfoNotFoundError

from sqlalchemy import select
from sqlalchemy.ext.asyncio import AsyncSession, async_sessionmaker

from app.config import settings
from app.models.system_setting import SystemSetting

logger = logging.getLogger(__name__)

RUNTIME_SETTINGS_KEY = "runtime_settings"
REFRESH_INTERVAL = 30.0

_MODEL_ID = re.compile(r"^[a-z0-9][a-z0-9.\-]{0,79}$")
_PACKAGE_NAME = re.compile(r"^[A-Za-z][A-Za-z0-9_]*(\.[A-Za-z][A-Za-z0-9_]*)+$")
_IDENTIFIER = re.compile(r"^[A-Za-z0-9][A-Za-z0-9_.\-]{0,63}$")
# Matches Core expectedRunnerHosts: dot-separated DNS labels.
_HOST_LABEL = re.compile(r"^[A-Za-z0-9]([A-Za-z0-9-]{0,61}[A-Za-z0-9])?$")


def _text(value: Any) -> str:
    if not isinstance(value, str):
        raise TypeError("must be text")
    return value.strip()


def _model_id(value: Any) -> str:
    text = _text(value)
    if text and not _MODEL_ID.match(text):
        raise ValueError("must be a model id such as gemini-3.5-flash-lite")
    return text


def _timezone(value: Any) -> str:
    text = _text(value)
    try:
        ZoneInfo(text)
    except (ZoneInfoNotFoundError, ValueError) as exc:
        raise ValueError("must be an IANA timezone such as Europe/Istanbul") from exc
    return text


def _package_name(value: Any) -> str:
    text = _text(value)
    if not _PACKAGE_NAME.match(text) or len(text) > 255:
        raise ValueError("must be an Android application id such as dev.ilgax.vidi")
    return text


def _fingerprint(value: Any) -> str:
    text = _text(value)
    compact = text.replace(":", "").replace(" ", "").upper()
    if text and (
        len(compact) != 64 or any(ch not in "0123456789ABCDEF" for ch in compact)
    ):
        raise ValueError("must be a SHA-256 fingerprint (64 hex digits)")
    return ":".join(compact[i : i + 2] for i in range(0, len(compact), 2))


def _label(value: Any) -> str:
    text = _text(value)
    if not 1 <= len(text) <= 80:
        raise ValueError("must be 1 to 80 characters")
    return text


def _https_origin(value: Any) -> str:
    text = _text(value).rstrip("/")
    if not text:
        return ""
    parsed = urlsplit(text)
    if (
        parsed.scheme != "https"
        or not parsed.hostname
        or parsed.username
        or parsed.password
        or parsed.path
        or parsed.query
        or parsed.fragment
    ):
        raise ValueError("must be an https origin such as https://ops.example.com")
    return text


def _resolver_url(value: Any) -> str:
    text = _text(value)
    parsed = urlsplit(text)
    if (
        parsed.scheme != "https"
        or not parsed.hostname
        or parsed.username
        or parsed.password
        or parsed.query
        or parsed.fragment
        or len(text) > 256
    ):
        raise ValueError("must be an https DNS-over-HTTPS URL")
    return text


def _identifier(value: Any) -> str:
    text = _text(value)
    if not _IDENTIFIER.match(text):
        raise ValueError("must be letters, digits, dot, dash or underscore")
    return text


def _host_list(value: Any) -> str:
    hosts = [part.strip() for part in _text(value).split(",") if part.strip()]
    if (
        len(hosts) > 64
        or len(hosts) != len(set(hosts))
        or any(
            len(host) > 253 or not all(_HOST_LABEL.match(p) for p in host.split("."))
            for host in hosts
        )
    ):
        raise ValueError("must be distinct host names separated by commas")
    return ",".join(hosts)


def _bool(value: Any) -> bool:
    if isinstance(value, bool):
        return value
    raise TypeError("must be true or false")


def _number(kind: type, low: float, high: float) -> Callable[[Any], Any]:
    def parse(value: Any) -> Any:
        if isinstance(value, bool) or not isinstance(value, int | float):
            raise TypeError("must be a number")
        if kind is int and value != int(value):
            raise ValueError("must be a whole number")
        if not low <= value <= high:
            raise ValueError(f"must be between {low:g} and {high:g}")
        return kind(value)

    return parse


@dataclass(frozen=True)
class Spec:
    group: str
    kind: str  # text, integer, decimal, boolean
    parse: Callable[[Any], Any]
    default: Any
    services: tuple[str, ...]
    live: bool = True


def _env(name: str, default: Any) -> Callable[[], Any]:
    return lambda: getattr(settings, name, default)


SPECS: dict[str, Spec] = {
    "MEDIA_CATEGORY_MODEL": Spec("media", "text", _model_id, "", ("admin",)),
    "MEDIA_CATEGORY_RPM": Spec(
        "media", "integer", _number(int, 1, 1000), 10, ("admin",)
    ),
    "MEDIA_CATEGORY_SEARCH_MODEL": Spec(
        "media", "text", _model_id, "gemini-2.5-flash-lite", ("admin",)
    ),
    "MEDIA_CATEGORY_SEARCH_BELOW": Spec(
        "media", "integer", _number(int, 0, 100), 60, ("admin",)
    ),
    "MEDIA_CATEGORY_SEARCHES_PER_DAY": Spec(
        "media", "integer", _number(int, 1, 100000), 400, ("admin",)
    ),
    "ACCESS_TOKEN_EXPIRE_MINUTES": Spec(
        "access", "integer", _number(int, 10080, 43200), 10080, ("admin",)
    ),
    "RP_NAME": Spec("access", "text", _label, "Vidi", ("admin",)),
    "ANDROID_PACKAGE_NAME": Spec(
        "access", "text", _package_name, "dev.ilgax.vidi", ("admin",)
    ),
    "ANDROID_RELEASE_CERT_SHA256": Spec(
        "access", "text", _fingerprint, "", ("admin",)
    ),
    "ANDROID_PLAY_APP_SIGNING_CERT_SHA256": Spec(
        "access", "text", _fingerprint, "", ("admin",)
    ),
    "OPS_PUBLIC_ORIGIN": Spec("access", "text", _https_origin, "", ("admin",)),
    "SCHOOL_TIMEZONE": Spec(
        "school", "text", _timezone, "Europe/Istanbul", ("admin", "core")
    ),
    "DEVICE_OFFLINE_HOURS": Spec(
        "devices", "integer", _number(int, 1, 720), 48, ("core",)
    ),
    "DNS_SILENCE_MINUTES": Spec(
        "devices", "integer", _number(int, 5, 10080), 120, ("core",)
    ),
    "MAX_WS_CONNS_PER_TEACHER": Spec(
        "devices", "integer", _number(int, 1, 50), 5, ("core",)
    ),
    "IOS_DNS_V2_ENABLED": Spec("dns", "boolean", _bool, False, ("admin",)),
    "DNS_UPSTREAM": Spec(
        "dns", "text", _resolver_url, "https://1.1.1.1/dns-query", ("dns",)
    ),
    "DNS_RATE_LIMIT_RATE": Spec(
        "dns", "decimal", _number(float, 0.1, 1000), 50.0, ("dns",)
    ),
    "DNS_RATE_LIMIT_BURST": Spec(
        "dns", "decimal", _number(float, 1, 5000), 500.0, ("dns",)
    ),
    "DNS_PREAUTH_RATE_LIMIT_RATE": Spec(
        "dns", "decimal", _number(float, 0.1, 100), 2.0, ("dns",)
    ),
    "DNS_PREAUTH_RATE_LIMIT_BURST": Spec(
        "dns", "decimal", _number(float, 1, 200), 20.0, ("dns",)
    ),
    "DNS_V2_PREDB_RATE_LIMIT_RATE": Spec(
        "dns", "decimal", _number(float, 100, 10000), 500.0, ("dns",)
    ),
    "DNS_V2_PREDB_RATE_LIMIT_BURST": Spec(
        "dns", "decimal", _number(float, 1000, 20000), 2000.0, ("dns",)
    ),
    "RUNNER_HEALTH_EXPECTED_HOSTS": Spec(
        "operations", "text", _host_list, "", ("core",)
    ),
    "SENTRY_ENVIRONMENT": Spec(
        "telemetry", "text", _identifier, "production", ("admin", "core", "dns"),
        live=False,
    ),
    "SENTRY_TRACES_SAMPLE_RATE": Spec(
        "telemetry", "decimal", _number(float, 0, 1), 0.1, ("admin", "core", "dns"),
        live=False,
    ),
}

# Keys the admin Settings model reads from .env; the others are read by Core
# or DNS from their own environment and are only shown here for reference.
_ADMIN_ENV = {
    "MEDIA_CATEGORY_MODEL",
    "MEDIA_CATEGORY_RPM",
    "MEDIA_CATEGORY_SEARCH_MODEL",
    "MEDIA_CATEGORY_SEARCH_BELOW",
    "MEDIA_CATEGORY_SEARCHES_PER_DAY",
    "ACCESS_TOKEN_EXPIRE_MINUTES",
    "RP_NAME",
    "ANDROID_PACKAGE_NAME",
    "ANDROID_RELEASE_CERT_SHA256",
    "ANDROID_PLAY_APP_SIGNING_CERT_SHA256",
    "OPS_PUBLIC_ORIGIN",
    "SCHOOL_TIMEZONE",
    "IOS_DNS_V2_ENABLED",
}

_saved: dict[str, Any] = {}


def env_value(key: str) -> Any | None:
    """The value this key has without a dashboard override, if .env sets it."""
    if key in _ADMIN_ENV:
        if key not in settings.model_fields_set:
            return None
        value = getattr(settings, key)
        return None if value in ("", None) else value
    raw = os.environ.get(key, "").strip()
    if not raw:
        return None
    try:
        return parse(key, _coerce(SPECS[key].kind, raw))
    except (TypeError, ValueError):
        return None


def _coerce(kind: str, raw: str) -> Any:
    if kind == "integer":
        return int(raw)
    if kind == "decimal":
        return float(raw)
    if kind == "boolean":
        return raw.lower() in ("1", "true", "yes", "on")
    return raw


def parse(key: str, value: Any) -> Any:
    return SPECS[key].parse(value)


def clean(stored: Any) -> dict[str, Any]:
    """Drop unknown keys and invalid values from a stored settings object."""
    if not isinstance(stored, dict):
        return {}
    result = {}
    for key, value in stored.items():
        if key not in SPECS:
            continue
        try:
            result[key] = parse(key, value)
        except (TypeError, ValueError):
            logger.error("Ignoring invalid saved server setting %s", key)
    return result


def get(key: str) -> Any:
    """Effective value: dashboard, then .env, then the built-in default."""
    if key in _saved:
        return _saved[key]
    value = env_value(key)
    return SPECS[key].default if value is None else value


def source(key: str) -> str:
    if key in _saved:
        return "dashboard"
    return "env" if env_value(key) is not None else "default"


def replace_cache(values: dict[str, Any]) -> None:
    global _saved
    _saved = clean(values)


async def load(session: AsyncSession) -> dict[str, Any]:
    row = await session.scalar(
        select(SystemSetting.value).where(SystemSetting.key == RUNTIME_SETTINGS_KEY)
    )
    return clean(row or {})


async def refresh(session_factory: async_sessionmaker[AsyncSession]) -> None:
    async with session_factory() as session:
        replace_cache(await load(session))


async def refresh_forever(session_factory: async_sessionmaker[AsyncSession]) -> None:
    while True:
        try:
            await refresh(session_factory)
        except asyncio.CancelledError:
            raise
        except Exception:  # noqa: BLE001 -- keep serving the last known values.
            logger.warning("Could not refresh server settings; keeping the last values")
        await asyncio.sleep(REFRESH_INTERVAL)
