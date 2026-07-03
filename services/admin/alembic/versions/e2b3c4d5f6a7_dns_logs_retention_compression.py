"""add timescaledb retention and compression policies for dns_logs

Revision ID: e2b3c4d5f6a7
Revises: d1a2b3c4e5f6
Create Date: 2026-07-03

Adds:
- Compression policy: compress chunks older than 7 days (~90% disk savings)
- Retention policy: drop chunks older than 30 days (prevents unbounded growth)

Without these policies the dns_logs hypertable grows forever, ballooning
both disk usage and pg_dump backup size.
"""

from alembic import op

revision = "e2b3c4d5f6a7"
down_revision = "d1a2b3c4e5f6"
branch_labels = None
depends_on = None


def upgrade() -> None:
    # Compress chunks older than 7 days. TimescaleDB compresses segment-by
    # which dramatically reduces storage for the repetitive dns_logs data.
    op.execute(
        "ALTER TABLE dns_logs SET ("
        "  timescaledb.compress,"
        "  timescaledb.compress_segmentby = 'device_id',"
        "  timescaledb.compress_orderby = 'queried_at DESC'"
        ")"
    )
    op.execute(
        "SELECT add_compression_policy('dns_logs', INTERVAL '7 days',"
        " if_not_exists => TRUE)"
    )

    # Drop raw chunks older than 30 days. Compressed chunks within the
    # retention window remain queryable (TimescaleDB decompresses on read).
    op.execute(
        "SELECT add_retention_policy('dns_logs', INTERVAL '30 days',"
        " if_not_exists => TRUE)"
    )


def downgrade() -> None:
    op.execute("SELECT remove_retention_policy('dns_logs', if_exists => TRUE)")
    op.execute("SELECT remove_compression_policy('dns_logs', if_exists => TRUE)")
    op.execute("ALTER TABLE dns_logs SET (timescaledb.compress = false)")
