"""add dns monitoring recovery grace column

Revision ID: f0e1d2c3b4a5
Revises: 8a9b0c1d2e3f
Create Date: 2026-08-12

Adds devices.dns_monitoring_resumed_at, the deterministic server-side grace
for DNS-silence detection after a client recovers from emergency DNS
fallback. It is stamped only when persisted Android protection health
transitions dns_protection from "degraded" back to "monitored" (never on
every heartbeat), so asynchronous DNS logs that land after the transition
cannot be misread as DNS silence by the scoring/teacher paths.
"""

from collections.abc import Sequence

import sqlalchemy as sa
from alembic import op

revision: str = "f0e1d2c3b4a5"
down_revision: str | None = "8a9b0c1d2e3f"
branch_labels: str | Sequence[str] | None = None
depends_on: str | Sequence[str] | None = None


def upgrade() -> None:
    op.add_column(
        "devices",
        sa.Column("dns_monitoring_resumed_at", sa.DateTime(timezone=True), nullable=True),
    )


def downgrade() -> None:
    op.drop_column("devices", "dns_monitoring_resumed_at")
