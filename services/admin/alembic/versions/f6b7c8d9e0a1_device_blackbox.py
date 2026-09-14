"""Append-oriented device diagnostic flight recorder.

Revision ID: f6b7c8d9e0a1
Revises: f6c7d8e9a0b1
"""

from pathlib import Path

from alembic import op

revision = "f6b7c8d9e0a1"
down_revision = "f6c7d8e9a0b1"
branch_labels = None
depends_on = None


def upgrade():
    # asyncpg prepares one statement at a time. One transactional DO block also
    # keeps function bodies intact without a fragile semicolon splitter.
    sql = Path(__file__).with_suffix(".sql").read_text(encoding="utf-8")
    op.execute("DO $blackbox_migration$ BEGIN\n" + sql + "\nEND $blackbox_migration$;")


def downgrade():
    op.execute("DROP TRIGGER IF EXISTS blackbox_schedule ON schedules")
    op.execute("DROP TRIGGER IF EXISTS blackbox_block_rule ON block_rules")
    op.execute("DROP FUNCTION IF EXISTS record_blackbox_policy()")
    op.execute("DROP TRIGGER IF EXISTS device_blackbox_transition ON devices")
    op.execute("DROP TRIGGER IF EXISTS purge_device_blackbox ON devices")
    op.execute("DROP FUNCTION IF EXISTS purge_device_blackbox()")
    op.execute("DROP FUNCTION IF EXISTS record_device_blackbox_transition()")
    op.execute("DROP TABLE IF EXISTS device_blackbox_events")
    op.execute("DROP FUNCTION IF EXISTS protect_blackbox_event()")
    op.execute("DROP FUNCTION IF EXISTS blackbox_metadata_valid(jsonb)")
