"""track management contact and DNS activity separately from each other

Revision ID: 8a9b0c1d2e3f
Revises: 7b8c9d0e1f2a
Create Date: 2026-08-12
"""

from collections.abc import Sequence

import sqlalchemy as sa
from alembic import op

revision: str = "8a9b0c1d2e3f"
down_revision: str | None = "7b8c9d0e1f2a"
branch_labels: str | Sequence[str] | None = None
depends_on: str | Sequence[str] | None = None


def upgrade() -> None:
    # Management/control contact (Android heartbeat, iOS MDM contact). This is
    # the single timestamp that drives the online/offline signal. The legacy
    # last_checkin column is retained but deprecated: nothing writes it after
    # this migration.
    op.add_column(
        "devices",
        sa.Column("last_management_checkin", sa.DateTime(timezone=True), nullable=True),
    )
    # Every accepted DNS query refreshes this independently of management
    # contact so a WiFi outage can never roll back DNS activity and DNS
    # traffic can never keep a device "online".
    op.add_column(
        "devices",
        sa.Column("last_dns_at", sa.DateTime(timezone=True), nullable=True),
    )
    # Best-effort backfill: legacy last_checkin was refreshed by both DNS
    # traffic and management contact. Repurposing it as management contact on
    # every row leans toward "online", which is the safe direction — this
    # migration never reactivates status='removed' rows.
    op.execute(
        sa.text(
            "UPDATE devices "
            "SET last_management_checkin = last_checkin "
            "WHERE last_management_checkin IS NULL AND last_checkin IS NOT NULL"
        )
    )


def downgrade() -> None:
    op.drop_column("devices", "last_dns_at")
    op.drop_column("devices", "last_management_checkin")
