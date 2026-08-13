from datetime import UTC, datetime
from pathlib import Path

from app.models.device import Device


MIGRATION = (
    Path(__file__).parents[1]
    / "alembic"
    / "versions"
    / "9b0c1d2e3f4a_device_enrollment_state.py"
)


def test_enrollment_state_is_derived_only_from_removed_at():
    enrolled = Device(removed_at=None)
    removed = Device(removed_at=datetime(2026, 8, 13, tzinfo=UTC))

    assert enrolled.enrollment_status == "enrolled"
    assert removed.enrollment_status == "removed"


def test_phase_one_migration_backfills_removed_rows_and_preserves_active_rows():
    source = MIGRATION.read_text(encoding="utf-8")

    assert 'sa.Column("removed_at"' in source
    assert "WHERE d.status = 'removed'" in source
    assert "MIN(a.triggered_at)" in source
    assert "d.last_management_checkin" in source
    assert "d.last_checkin" in source
    assert "d.enrolled_at" in source
    assert "CURRENT_TIMESTAMP" in source
    assert "d.removed_at IS NULL" in source
    # Phase 1 must retain the physical legacy column for rollback.
    assert 'op.drop_column("devices", "status")' not in source
    assert "rollback-only compatibility" in source
