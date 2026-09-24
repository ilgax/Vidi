"""Indexes for bounded cross-device Activity reads.

Revision ID: e6f7a8b9c0d1
Revises: 9a5b2c3d4e60
"""

from alembic import op

revision = "e6f7a8b9c0d1"
down_revision = "9a5b2c3d4e60"
branch_labels = None
depends_on = None

INDEXES = {
    "ix_relay_activity_device_last_seen": (
        "relay_activity",
        "device_id, last_seen DESC",
    ),
    "ix_relay_activity_last_seen": ("relay_activity", "last_seen DESC"),
    "ix_app_block_attempts_attempted": ("app_block_attempts", "attempted_at DESC"),
    "ix_android_user_switch_background": (
        "android_user_switch_events",
        "background_at DESC",
    ),
}


def upgrade():
    # DNS already has the Timescale time index; Media already has time indexes.
    # Avoid locking collection writes while indexing other retained histories.
    with op.get_context().autocommit_block():
        for name, (table, columns) in INDEXES.items():
            op.execute(
                f"CREATE INDEX CONCURRENTLY IF NOT EXISTS {name} ON {table} ({columns})"
            )


def downgrade():
    with op.get_context().autocommit_block():
        for name in reversed(INDEXES):
            op.execute(f"DROP INDEX CONCURRENTLY IF EXISTS {name}")
