"""add performance indexes

Revision ID: a8f3c2e1d0b9
Revises: cac59d3a4b71
Create Date: 2026-05-24 16:06:22

Adds indexes that were missing from the initial migration, causing full
table scans on hot query paths:

- alerts.device_id: used by hasUnresolvedAlert() every monitor cycle
- block_rules.student_id: used by refreshBlocks() UNION JOIN
- block_rules.created_by: used by refreshBlocks() second UNION branch
- devices.student_id: used by refreshBlocks() JOIN
"""

from alembic import op

# revision identifiers, used by Alembic.
revision = "a8f3c2e1d0b9"
down_revision = "cac59d3a4b71"
branch_labels = None
depends_on = None


def upgrade() -> None:
    # Queried every monitor cycle per device to check for existing alerts
    op.create_index("ix_alerts_device_id", "alerts", ["device_id"])

    # Used by the DNS proxy's refreshBlocks() UNION JOIN (runs every minute)
    op.create_index("ix_block_rules_student_id", "block_rules", ["student_id"])
    op.create_index("ix_block_rules_created_by", "block_rules", ["created_by"])

    # Used by the refreshBlocks() JOIN to resolve device → student
    op.create_index("ix_devices_student_id", "devices", ["student_id"])


def downgrade() -> None:
    op.drop_index("ix_devices_student_id", table_name="devices")
    op.drop_index("ix_block_rules_created_by", table_name="block_rules")
    op.drop_index("ix_block_rules_student_id", table_name="block_rules")
    op.drop_index("ix_alerts_device_id", table_name="alerts")
