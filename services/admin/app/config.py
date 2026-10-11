from pathlib import Path
from zoneinfo import ZoneInfo, ZoneInfoNotFoundError

from pydantic import Field, ValidationInfo, field_validator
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
    # Per process: retain a small idle pool and allow bounded request bursts.
    ADMIN_DB_POOL_SIZE: int = Field(default=5, ge=1)
    ADMIN_DB_MAX_OVERFLOW: int = Field(default=5, ge=0)
    SECRET_KEY: str = ""
    ALGORITHM: str = "HS256"
    ACCESS_TOKEN_EXPIRE_MINUTES: int = 10080
    IPAPI_KEY: str = ""
    DEV_PASSWORD: str = ""
    EXPECTED_COUNTRY: str = (
        "TR"  # ISO 3166-1 alpha-2 — selects the default school timezone
    )
    SCHOOL_TIMEZONE: str = ""

    # Shared secret for DNS plugin ↔ backend communication
    DNS_API_KEY: str = ""
    # Domain the DNS proxy is served from — used to build the DoH URL in profiles
    # e.g. dns.example.com  (no scheme, no path)
    DNS_DOMAIN: str = "localhost:8053"
    # Full URL of the DNS plugin metrics endpoint (used by /api/dev/metrics)
    DNS_PLUGIN_URL: str = "http://dns:8053"
    # Internal URL for the Go Core service
    CORE_API_URL: str = "http://core:8002"
    # Relay's internal monitor listener (readiness and upstream DNS checks)
    RELAY_MONITOR_URL: str = "http://relay:8090"
    # Shared secret for authenticated Admin -> Core lifecycle callbacks.
    INTERNAL_API_KEY: str = ""
    # Public address only; the independent console owns its credentials and sessions.
    OPS_PUBLIC_ORIGIN: str = ""

    R2_BUCKET_NAME: str = "vidi-backups"
    R2_ACCESS_KEY_ID: str | None = None
    R2_SECRET_ACCESS_KEY: str | None = None
    R2_ENDPOINT: str | None = None

    # Server-side Cloudinary credentials for authenticated lock-image uploads.
    # These are intentionally separate from the backup-only R2 settings above.
    CLOUDINARY_CLOUD_NAME: str | None = None
    CLOUDINARY_API_KEY: str | None = None
    CLOUDINARY_API_SECRET: str | None = None

    # Media Activity categories. Music apps are tagged music and other apps
    # other; YouTube items are classified by the model only when both are set,
    # which sends their titles, creators and thumbnails to Google's Gemini API.
    GEMINI_API_KEY: str = ""
    MEDIA_CATEGORY_MODEL: str = ""
    # Requests per minute sent to Gemini; keep under the key's free-tier limit
    # (AI Studio > Rate limits). Requests are sent one at a time.
    MEDIA_CATEGORY_RPM: int = Field(default=10, ge=1)
    # Answers less sure than SEARCH_BELOW percent are asked again of a model
    # with Google Search grounding (free on Gemini 2.5 Flash-Lite, 500/day
    # shared with 2.5 Flash). SEARCH_BELOW=0 turns searching off.
    MEDIA_CATEGORY_SEARCH_MODEL: str = "gemini-2.5-flash-lite"
    MEDIA_CATEGORY_SEARCH_BELOW: int = Field(default=60, ge=0, le=100)
    MEDIA_CATEGORY_SEARCHES_PER_DAY: int = Field(default=400, ge=1)

    # WebAuthn / Passkey settings
    # RP_ID must match the domain the dashboard is served from (no port, no protocol)
    RP_ID: str = "panel.example.com"
    RP_NAME: str = "Vidi"
    # RP_ORIGIN must match the exact origin the dashboard runs on (including port in dev)
    RP_ORIGIN: str = "https://panel.example.com"
    # Android Credential Manager authenticates app WebAuthn ceremonies with an
    # android:apk-key-hash origin derived from the APK signing certificate.
    ANDROID_PACKAGE_NAME: str = "dev.ilgax.vidi"
    ANDROID_RELEASE_CERT_SHA256: str = ""
    # Play re-signs Store installs with its app-signing key, so a Play build
    # carries a different certificate than the direct-download APK.
    ANDROID_PLAY_APP_SIGNING_CERT_SHA256: str = ""

    # Browser trust for HTTP API and WebSocket access — comma-separated exact
    # origins. The canonical Vidi origin and the alternate personalized frontend
    # origin are both accepted; the fallback is the passkey RP origin.
    CORS_ORIGINS: str = "https://vidi.example.com,https://panel.example.com"

    # ── Firebase Cloud Messaging ──────────────────────────────────────────────
    # Either paste the entire JSON string into FCM_CREDENTIALS_JSON
    # OR provide an absolute path to the JSON file in FCM_CREDENTIALS_PATH.
    FCM_CREDENTIALS_JSON: str = ""
    FCM_CREDENTIALS_PATH: str = "/app/secrets/fcm_credentials.json"

    # ── NanoMDM / Apple MDM ───────────────────────────────────────────────────
    # Public URL of the NanoMDM server — embedded into .mobileconfig profiles.
    # Must be reachable by student iPads (i.e. the production domain).
    MDM_SERVER_URL: str = "https://mdm.example.com"
    DNS_PUBLIC_URL: str = ""
    IOS_DNS_V2_ENABLED: bool = False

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
