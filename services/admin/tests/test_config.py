import pytest
from pydantic import ValidationError

from app.config import Settings


VALID_SETTINGS = {
    "DATABASE_URL": "postgresql+asyncpg://vidi:safe-password@postgres:5432/vidi",
    "SECRET_KEY": "safe-secret-key",
    "DEV_PASSWORD": "safe-dev-password",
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
