import importlib.util
import os
import uuid
from datetime import UTC, datetime
from pathlib import Path

import asyncpg
import pytest

from app.models.device import Device

MIGRATION = (
    Path(__file__).parents[1]
    / "alembic"
    / "versions"
    / "9b0c1d2e3f4a_device_enrollment_state.py"
)


def _load_migration():
    spec = importlib.util.spec_from_file_location("device_enrollment_migration", MIGRATION)
    assert spec is not None and spec.loader is not None
    migration = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(migration)
    return migration


def test_enrollment_state_is_derived_only_from_removed_at():
    enrolled = Device(removed_at=None)
    removed = Device(removed_at=datetime(2026, 8, 13, tzinfo=UTC))

    assert enrolled.enrollment_status == "enrolled"
    assert removed.enrollment_status == "removed"


def test_phase_one_migration_backfills_removed_rows_and_preserves_active_rows():
    source = MIGRATION.read_text(encoding="utf-8")

    assert 'sa.Column("removed_at"' in source
    assert "WHERE d.status = 'removed'" in source
    assert "a.resolved_at IS NULL" in source
    assert "ORDER BY a.triggered_at ASC, a.id ASC" in source
    assert "ORDER BY a.triggered_at DESC, a.id DESC" in source
    assert "MIN(a.triggered_at)" not in source
    assert "d.last_management_checkin" in source
    assert "d.last_checkin" in source
    assert "d.enrolled_at" in source
    assert "CURRENT_TIMESTAMP" in source
    assert "d.removed_at IS NULL" in source
    assert "status = CASE WHEN removed_at IS NULL THEN 'active' ELSE 'removed' END" in source
    # Phase 1 must retain the physical legacy column for rollback.
    assert 'op.drop_column("devices", "status")' not in source
    assert "rollback-only compatibility" in source


@pytest.mark.asyncio
async def test_phase_one_backfill_uses_current_lifecycle_priority():
    dsn = os.getenv("VIDI_TEST_POSTGRES_URL")
    if not dsn:
        pytest.skip("VIDI_TEST_POSTGRES_URL is not set")
    if dsn.startswith("postgresql+asyncpg://"):
        dsn = "postgresql://" + dsn.removeprefix("postgresql+asyncpg://")

    conn = await asyncpg.connect(dsn)
    try:
        await conn.execute(
            """
            CREATE TEMP TABLE devices (
                id UUID PRIMARY KEY,
                status TEXT NOT NULL,
                removed_at TIMESTAMPTZ,
                last_management_checkin TIMESTAMPTZ,
                last_checkin TIMESTAMPTZ,
                enrolled_at TIMESTAMPTZ NOT NULL
            );
            CREATE TEMP TABLE alerts (
                id UUID PRIMARY KEY,
                device_id UUID NOT NULL,
                type TEXT NOT NULL,
                triggered_at TIMESTAMPTZ NOT NULL,
                resolved_at TIMESTAMPTZ
            );
            """
        )

        active_id = uuid.uuid4()
        ordinary_removed_id = uuid.uuid4()
        lifecycle_removed_id = uuid.uuid4()
        fallback_removed_id = uuid.uuid4()
        await conn.executemany(
            """
            INSERT INTO devices (
                id, status, removed_at, last_management_checkin,
                last_checkin, enrolled_at
            ) VALUES ($1, $2, NULL, $3, $4, $5)
            """,
            [
                (
                    active_id,
                    "active",
                    None,
                    None,
                    datetime(2026, 1, 1, tzinfo=UTC),
                ),
                (
                    ordinary_removed_id,
                    "removed",
                    None,
                    None,
                    datetime(2025, 1, 1, tzinfo=UTC),
                ),
                (
                    lifecycle_removed_id,
                    "removed",
                    None,
                    None,
                    datetime(2025, 1, 1, tzinfo=UTC),
                ),
                (
                    fallback_removed_id,
                    "removed",
                    datetime(2026, 5, 1, tzinfo=UTC),
                    datetime(2026, 6, 1, tzinfo=UTC),
                    datetime(2025, 1, 1, tzinfo=UTC),
                ),
            ],
        )
        await conn.executemany(
            """
            INSERT INTO alerts (id, device_id, type, triggered_at, resolved_at)
            VALUES ($1, $2, 'removed', $3, $4)
            """,
            [
                (
                    uuid.uuid4(),
                    ordinary_removed_id,
                    datetime(2026, 2, 1, tzinfo=UTC),
                    datetime(2026, 2, 2, tzinfo=UTC),
                ),
                # Old resolved lifecycle removal.
                (
                    uuid.uuid4(),
                    lifecycle_removed_id,
                    datetime(2026, 2, 1, tzinfo=UTC),
                    datetime(2026, 2, 2, tzinfo=UTC),
                ),
                # Current lifecycle has duplicate unresolved alerts; oldest wins.
                (
                    uuid.uuid4(),
                    lifecycle_removed_id,
                    datetime(2026, 5, 2, tzinfo=UTC),
                    None,
                ),
                (
                    uuid.uuid4(),
                    lifecycle_removed_id,
                    datetime(2026, 5, 3, tzinfo=UTC),
                    None,
                ),
            ],
        )

        migration = _load_migration()
        await conn.execute(migration.BACKFILL_SQL)
        rows = await conn.fetch(
            "SELECT id, removed_at FROM devices ORDER BY enrolled_at, id"
        )
        values = {row["id"]: row["removed_at"] for row in rows}

        assert values[active_id] is None
        assert values[ordinary_removed_id] == datetime(2026, 2, 1, tzinfo=UTC)
        assert values[lifecycle_removed_id] == datetime(2026, 5, 2, tzinfo=UTC)
        assert values[fallback_removed_id] == datetime(2026, 5, 1, tzinfo=UTC)
    finally:
        await conn.close()
