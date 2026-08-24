import pytest
from pydantic import ValidationError

from app.config import Settings

VALID_SETTINGS = {
    "DATABASE_URL": "postgresql+asyncpg://vidi:safe-password@postgres:5432/vidi",
    "SECRET_KEY": "safe-secret-key",
    "DEV_PASSWORD": "safe-dev-password",
}
REQUIRED_SETTINGS = {
    **VALID_SETTINGS,
    "NANOMDM_WEBHOOK_KEY": "safe-webhook-key",
    "NANOMDM_API_KEY": "safe-api-key",
}


@pytest.mark.parametrize("field", VALID_SETTINGS)
def test_critical_settings_are_required(monkeypatch, field):
    for env_name in VALID_SETTINGS:
        monkeypatch.delenv(env_name, raising=False)

    values = {name: value for name, value in VALID_SETTINGS.items() if name != field}

    with pytest.raises(ValidationError):
        Settings(**values, _env_file=None, _secrets_dir=None)


@pytest.mark.parametrize("field", VALID_SETTINGS)
@pytest.mark.parametrize("unsafe_value", ["", "   ", "changethisinproduction"])
def test_critical_settings_reject_unsafe_values(field, unsafe_value):
    values = dict(VALID_SETTINGS)
    values[field] = unsafe_value

    with pytest.raises(ValidationError):
        Settings(**values, _env_file=None, _secrets_dir=None)


@pytest.mark.parametrize(
    "field",
    ("SECRET_KEY", "DEV_PASSWORD", "NANOMDM_WEBHOOK_KEY", "NANOMDM_API_KEY"),
)
def test_critical_secrets_require_at_least_eight_characters(field):
    values = {**REQUIRED_SETTINGS, field: "short"}

    with pytest.raises(ValidationError, match="at least 8 characters"):
        Settings(**values, _env_file=None, _secrets_dir=None)


def test_school_timezone_defaults_from_expected_country_tr():
    settings = Settings(
        **REQUIRED_SETTINGS,
        EXPECTED_COUNTRY="TR",
        SCHOOL_TIMEZONE="",
        _env_file=None,
        _secrets_dir=None,
    )

    assert settings.SCHOOL_TIMEZONE == "Europe/Istanbul"


def test_school_timezone_requires_valid_iana_timezone():
    with pytest.raises(ValidationError):
        Settings(
            **REQUIRED_SETTINGS,
            SCHOOL_TIMEZONE="Not/AZone",
            _env_file=None,
            _secrets_dir=None,
        )


def test_production_public_defaults_are_exact(monkeypatch):
    for field in ("RP_ID", "RP_ORIGIN", "CORS_ORIGINS", "MDM_SERVER_URL"):
        monkeypatch.delenv(field, raising=False)

    settings = Settings(
        **REQUIRED_SETTINGS,
        _env_file=None,
        _secrets_dir=None,
    )

    assert settings.RP_ID == "panel.umitylmz.com"
    assert settings.RP_ORIGIN == "https://panel.umitylmz.com"
    assert settings.CORS_ORIGINS == "https://panel.umitylmz.com"
    assert settings.MDM_SERVER_URL == "https://mdm.umitylmz.com"


def test_school_timezone_required_when_country_has_no_safe_default():
    with pytest.raises(ValidationError):
        Settings(
            **REQUIRED_SETTINGS,
            EXPECTED_COUNTRY="US",
            SCHOOL_TIMEZONE="",
            _env_file=None,
            _secrets_dir=None,
        )


def test_lock_image_storage_has_no_backup_bucket_fallback(monkeypatch):
    monkeypatch.delenv("LOCK_IMAGE_R2_BUCKET_NAME", raising=False)
    monkeypatch.delenv("LOCK_IMAGE_PUBLIC_BASE_URL", raising=False)

    settings = Settings(
        **REQUIRED_SETTINGS,
        _env_file=None,
        _secrets_dir=None,
    )

    assert settings.R2_BUCKET_NAME == "vidi-backups"
    assert settings.LOCK_IMAGE_R2_BUCKET_NAME is None
    assert settings.LOCK_IMAGE_PUBLIC_BASE_URL is None
