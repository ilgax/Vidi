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

    assert settings.RP_ID == "panel.example.com"
    assert settings.RP_ORIGIN == "https://panel.example.com"
    assert settings.CORS_ORIGINS == (
        "https://vidi.example.com,https://panel.example.com"
    )
    assert settings.MDM_SERVER_URL == "https://mdm.example.com"


def test_school_timezone_required_when_country_has_no_safe_default():
    with pytest.raises(ValidationError):
        Settings(
            **REQUIRED_SETTINGS,
            EXPECTED_COUNTRY="US",
            SCHOOL_TIMEZONE="",
            _env_file=None,
            _secrets_dir=None,
        )


def test_cloudinary_lock_image_settings_are_unset_by_default(monkeypatch):
    for field in (
        "CLOUDINARY_CLOUD_NAME",
        "CLOUDINARY_API_KEY",
        "CLOUDINARY_API_SECRET",
    ):
        monkeypatch.delenv(field, raising=False)

    settings = Settings(
        **REQUIRED_SETTINGS,
        _env_file=None,
        _secrets_dir=None,
    )

    assert settings.R2_BUCKET_NAME == "vidi-backups"
    assert settings.CLOUDINARY_CLOUD_NAME is None
    assert settings.CLOUDINARY_API_KEY is None
    assert settings.CLOUDINARY_API_SECRET is None


@pytest.mark.parametrize(
    ("field", "value"),
    [
        ("ADMIN_DB_POOL_SIZE", 0),
        ("ADMIN_DB_POOL_SIZE", -1),
        ("ADMIN_DB_MAX_OVERFLOW", -1),
        ("ADMIN_DB_MAX_OVERFLOW", "invalid"),
    ],
)
def test_database_pool_rejects_unbounded_or_invalid_settings(field, value):
    with pytest.raises(ValidationError):
        Settings(
            **REQUIRED_SETTINGS, **{field: value}, _env_file=None, _secrets_dir=None
        )


def test_database_pool_accepts_explicit_budget_from_environment(monkeypatch):
    monkeypatch.setenv("ADMIN_DB_POOL_SIZE", "3")
    monkeypatch.setenv("ADMIN_DB_MAX_OVERFLOW", "0")
    settings = Settings(**REQUIRED_SETTINGS, _env_file=None, _secrets_dir=None)
    assert settings.ADMIN_DB_POOL_SIZE == 3
    assert settings.ADMIN_DB_MAX_OVERFLOW == 0
