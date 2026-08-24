from pathlib import Path
from zoneinfo import ZoneInfo, ZoneInfoNotFoundError

from pydantic import ValidationInfo, field_validator
from pydantic_settings import BaseSettings, SettingsConfigDict


def _secrets_dir_if_valid() -> str | None:
    """Enable Docker secrets only when at least one mapped entry is a file."""
    secrets_dir = Path("/run/secrets")
    if not secrets_dir.is_dir():
        return None

    # Avoid pydantic warnings when mounts are directories due a bad compose secret source.
    expected = ("DATABASE_URL", "SECRET_KEY", "FCM_CREDENTIALS_JSON")
    if any((secrets_dir / name).is_file() for name in expected):
        return str(secrets_dir)
    return None


COUNTRY_TIMEZONE_DEFAULTS = {
    "TR": "Europe/Istanbul",
}


class Settings(BaseSettings):
    DATABASE_URL: str = ""
    SECRET_KEY: str = ""
    ALGORITHM: str = "HS256"
    ACCESS_TOKEN_EXPIRE_MINUTES: int = 120
    IPAPI_KEY: str = ""
    DEV_PASSWORD: str = ""
    EXPECTED_COUNTRY: str = (
        "TR"  # ISO 3166-1 alpha-2 — alert if device IP resolves outside this country
    )
    SCHOOL_TIMEZONE: str = ""

    # Shared secret for DNS plugin ↔ backend communication
    DNS_API_KEY: str = ""
    # Domain the DNS proxy is served from — used to build the DoH URL in profiles
    # e.g. dns.xcyn.dev  (no scheme, no path)
    DNS_DOMAIN: str = "localhost:8053"
    # Full URL of the DNS plugin metrics endpoint (used by /api/dev/metrics)
    DNS_PLUGIN_URL: str = "http://dns:8053"
    # Internal URL for the Go Core service
    CORE_API_URL: str = "http://core:8002"
    # Shared secret for authenticated Admin -> Core lifecycle callbacks.
    INTERNAL_API_KEY: str = ""

    R2_BUCKET_NAME: str = "vidi-backups"
    R2_ACCESS_KEY_ID: str | None = None
    R2_SECRET_ACCESS_KEY: str | None = None
    R2_ENDPOINT: str | None = None
    # Deliberately do not fall back to R2_BUCKET_NAME: that bucket stores
    # private database backups and must never become the lock-image bucket.
    LOCK_IMAGE_R2_BUCKET_NAME: str | None = None
    # Public/custom-domain origin for the dedicated lock-image bucket, not the
    # R2 S3 API endpoint. Android receives URLs built from this setting.
    LOCK_IMAGE_PUBLIC_BASE_URL: str | None = None

    # WebAuthn / Passkey settings
    # RP_ID must match the domain the dashboard is served from (no port, no protocol)
    RP_ID: str = "panel.umitylmz.com"
    RP_NAME: str = "Vidi"
    # RP_ORIGIN must match the exact origin the dashboard runs on (including port in dev)
    RP_ORIGIN: str = "https://panel.umitylmz.com"

    # CORS allowed origins — comma-separated. Falls back to hardcoded defaults if empty.
    CORS_ORIGINS: str = "https://panel.umitylmz.com"

    # ── Suspicion scoring ─────────────────────────────────────────────────────
    # Each constant maps to one detection signal. Adjust in .env without touching code.
    SCORE_DATACENTER_ASN: int = 3  # IP type is datacenter, vpn, or tor
    SCORE_VPN_PROVIDER: int = (
        3  # known VPN provider flag (stacks on top of SCORE_DATACENTER_ASN)
    )
    SCORE_FOREIGN_COUNTRY: int = 4  # IP resolves outside EXPECTED_COUNTRY
    SCORE_FOREIGN_RESIDENTIAL: int = (
        2  # residential IP but foreign country (stacks with SCORE_FOREIGN_COUNTRY)
    )
    SCORE_DNS_SILENCE: int = 2  # no DNS logs during active schedule hours
    SCORE_PRIOR_ALERT: int = 1  # device already has an unresolved alert
    ALERT_THRESHOLD: int = 4  # minimum score to create an alert record
    FCM_THRESHOLD: int = 6  # minimum score to send an FCM push to the teacher
    HEARTBEAT_TIMEOUT_MINUTES: int = (
        30  # alert if no heartbeat during schedule (looser than grace_period)
    )
    SILENCE_GRACE_PERIOD: int = 20  # minutes without DNS logs before flagging "silent"

    # ── Firebase Cloud Messaging ──────────────────────────────────────────────
    # Either paste the entire JSON string into FCM_CREDENTIALS_JSON
    # OR provide an absolute path to the JSON file in FCM_CREDENTIALS_PATH.
    FCM_CREDENTIALS_JSON: str = ""
    FCM_CREDENTIALS_PATH: str = "/app/secrets/fcm_credentials.json"

    # ── NanoMDM / Apple MDM ───────────────────────────────────────────────────
    # Public URL of the NanoMDM server — embedded into .mobileconfig profiles.
    # Must be reachable by student iPads (i.e. the production domain).
    MDM_SERVER_URL: str = "https://mdm.umitylmz.com"

    # Shared secret used to authenticate NanoMDM webhook calls.
    # Pass as ?key=<value> on the webhook URL:
    #   -webhook-url http://backend:8000/api/mdm/event?key=<NANOMDM_WEBHOOK_KEY>
    NANOMDM_WEBHOOK_KEY: str = ""

    # NanoMDM management API key (the value passed to NanoMDM's -api flag).
    # Used by the backend to call NanoMDM's management API if needed.
    NANOMDM_API_KEY: str = ""

    # Internal URL for NanoMDM management API (used for sending APNS pushes)
    NANOMDM_API_URL: str = "http://mdm:9000"

    # Apple Push Notification service topic (e.g. com.apple.mgmt.External.<guid>)
    # Required for real-time MDM commands (lock/wipe) and reliable monitoring.
    MDM_PUSH_TOPIC: str = ""

    @field_validator(
        "DATABASE_URL",
        "SECRET_KEY",
        "DEV_PASSWORD",
        "NANOMDM_WEBHOOK_KEY",
        "NANOMDM_API_KEY",
    )
    @classmethod
    def reject_unsafe_critical_settings(cls, value: str, info: ValidationInfo) -> str:
        normalized = value.strip()
        field_name = info.field_name
        if not normalized:
            raise ValueError(f"{field_name} must not be blank")
        if field_name != "DATABASE_URL" and len(normalized) < 8:
            raise ValueError(f"{field_name} must be at least 8 characters")
        if "changethisinproduction" in normalized.lower():
            raise ValueError(f"{field_name} uses the insecure default value")
        return normalized

    @field_validator("SCHOOL_TIMEZONE")
    @classmethod
    def validate_school_timezone(cls, value: str, info: ValidationInfo) -> str:
        normalized = value.strip()
        if not normalized:
            country = str(info.data.get("EXPECTED_COUNTRY", "")).strip().upper()
            normalized = COUNTRY_TIMEZONE_DEFAULTS.get(country, "")
        if not normalized:
            raise ValueError(
                "SCHOOL_TIMEZONE must be set when EXPECTED_COUNTRY has no default timezone"
            )
        try:
            ZoneInfo(normalized)
        except ZoneInfoNotFoundError as exc:
            raise ValueError(
                f"SCHOOL_TIMEZONE is not a valid IANA timezone: {normalized}"
            ) from exc
        return normalized

    model_config = SettingsConfigDict(
        env_file=".env",
        env_file_encoding="utf-8",
        secrets_dir=_secrets_dir_if_valid(),
        validate_default=True,
    )


settings = Settings()
