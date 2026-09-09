"""Add the local iOS enrollment epoch before Admin loads the Device mapper.

Revision ID: d2e3f4a5b6c7
Revises: c1d2e3f4a5b6
"""

from collections.abc import Sequence

from alembic import op

revision: str = "d2e3f4a5b6c7"
down_revision: str | None = "c1d2e3f4a5b6"
branch_labels: str | Sequence[str] | None = None
depends_on: str | Sequence[str] | None = None


def upgrade() -> None:
    op.execute(
        "ALTER TABLE devices ADD COLUMN IF NOT EXISTS ios_enrollment_generation UUID"
    )


def downgrade() -> None:
    # Core owns epoch initialization, triggers and source history. Retaining
    # this additive nullable column keeps mixed-version rollback safe.
    pass
