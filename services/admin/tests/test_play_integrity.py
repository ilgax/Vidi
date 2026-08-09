from pathlib import Path

from app.models import Device
from app.models.device import Device as DeviceModel


def _integrity_migration_text() -> str:
    path = (
        Path(__file__).resolve().parents[1]
        / "alembic"
        / "versions"
        / "5f6a7b8c9d0e_play_integrity.py"
    )
    return path.read_text(encoding="utf-8")


def test_integrity_migration_adds_all_columns() -> None:
    migration = _integrity_migration_text()
    for column in (
        "integrity_state",
        "integrity_verdict_json",
        "integrity_last_attempted_at",
        "integrity_last_success_at",
        "integrity_last_error_category",
        "integrity_last_error_message",
    ):
        assert f'"{column}"' in migration
    assert "def downgrade()" in migration
    for column in (
        "integrity_last_error_message",
        "integrity_last_error_category",
        "integrity_last_success_at",
        "integrity_last_attempted_at",
        "integrity_verdict_json",
        "integrity_state",
    ):
        assert f'op.drop_column("devices", "{column}")' in migration


def test_integrity_model_matches_migration() -> None:
    assert Device is DeviceModel
    columns = set(DeviceModel.__table__.columns.keys())
    assert {
        "integrity_state",
        "integrity_verdict_json",
        "integrity_last_attempted_at",
        "integrity_last_success_at",
        "integrity_last_error_category",
        "integrity_last_error_message",
    } <= columns
