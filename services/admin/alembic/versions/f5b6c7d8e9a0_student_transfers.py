"""Durable student ownership transfer and reconciliation ledger.

Revision ID: f5b6c7d8e9a0
Revises: f4a5b6c7d8e9
"""

import sqlalchemy as sa
from alembic import op
from sqlalchemy.dialects.postgresql import JSONB

revision = "f5b6c7d8e9a0"
down_revision = "f4a5b6c7d8e9"
branch_labels = None
depends_on = None


def upgrade():
    # Authorship must survive source-teacher purge after an ownership transfer.
    # Student/device foreign keys still own the records' data lifecycle.
    op.execute(
        "ALTER TABLE enrollment_tokens DROP CONSTRAINT IF EXISTS enrollment_tokens_created_by_fkey"
    )
    op.execute(
        "ALTER TABLE screen_time_requests DROP CONSTRAINT IF EXISTS screen_time_requests_requested_by_fkey"
    )
    op.create_table(
        "student_transfers",
        sa.Column("id", sa.UUID(), primary_key=True),
        sa.Column("actor_id", sa.UUID(), nullable=False),
        sa.Column("student_id", sa.UUID(), nullable=False),
        sa.Column("source_id", sa.UUID(), nullable=False),
        sa.Column("destination_id", sa.UUID(), nullable=False),
        sa.Column("fingerprint", sa.Text(), nullable=False),
        sa.Column("details", JSONB(), nullable=False),
        sa.Column(
            "created_at",
            sa.DateTime(timezone=True),
            server_default=sa.func.now(),
            nullable=False,
        ),
        sa.Column("reconciled_at", sa.DateTime(timezone=True), nullable=True),
        if_not_exists=True,
    )
    op.create_index(
        "ix_student_transfers_student_id",
        "student_transfers",
        ["student_id"],
        if_not_exists=True,
    )


def downgrade():
    # Retain ownership/audit facts and pending reconciliation during application rollback.
    pass
