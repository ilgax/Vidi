"""enable timescaledb and convert dns_logs to hypertable

Revision ID: k2f7g8h9i0j1
Revises: j1e6f7g8h9i0
Create Date: 2026-05-10 12:00:00.000000

"""
from alembic import op
import sqlalchemy as sa


# revision identifiers, used by Alembic.
revision = 'k2f7g8h9i0j1'
down_revision = 'j1e6f7g8h9i0'
branch_labels = None
depends_on = None


def upgrade() -> None:
    # 1. Create extension (requires superuser or TimescaleDB image defaults)
    op.execute("CREATE EXTENSION IF NOT EXISTS timescaledb CASCADE;")
    
    # 2. Convert dns_logs to hypertable
    # Note: create_hypertable expects the table to be empty or migrate existing data.
    # Since we are early in development, migrating data is fine.
    op.execute("SELECT create_hypertable('dns_logs', 'queried_at', if_not_exists => TRUE);")
    
    # 3. Enable compression
    op.execute("""
        ALTER TABLE dns_logs SET (
            timescaledb.compress,
            timescaledb.compress_segmentby = 'device_id'
        );
    """)
    
    # 4. Add compression policy (compress older than 7 days)
    op.execute("SELECT add_compression_policy('dns_logs', INTERVAL '7 days', if_not_exists => TRUE);")


def downgrade() -> None:
    # Dropping a hypertable or removing extension is destructive.
    # For downgrade, we just log that it's manual or skip extension drop.
    pass
