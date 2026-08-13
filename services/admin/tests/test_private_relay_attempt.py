from pathlib import Path

from app.models import Device


def test_private_relay_attempt_timestamp_model_and_migration_match() -> None:
    column = Device.__table__.columns["last_private_relay_attempt_at"]
    assert column.nullable is True
    assert column.type.timezone is True

    migration = (
        Path(__file__).parents[1]
        / "alembic"
        / "versions"
        / "a1b2c3d4e5f6_private_relay_attempt.py"
    ).read_text(encoding="utf-8")
    assert '"last_private_relay_attempt_at"' in migration
    assert "sa.DateTime(timezone=True)" in migration
    assert 'op.drop_column("devices", "last_private_relay_attempt_at")' in migration
