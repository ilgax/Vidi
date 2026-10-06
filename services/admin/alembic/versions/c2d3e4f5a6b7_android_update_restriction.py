"""Developer-set restriction for Android devices that must update Vidi."""

import sqlalchemy as sa
from alembic import op

revision = "c2d3e4f5a6b7"
down_revision = "a1c2e3f4b5d6"
branch_labels = None
depends_on = None


def upgrade() -> None:
    # The build a restricted device must reach. DNS answers only the update
    # path until the device reports it; Core then clears the column.
    op.add_column(
        "devices",
        sa.Column("update_restricted_version_code", sa.BigInteger(), nullable=True),
    )
    op.create_check_constraint(
        "ck_devices_update_restricted_version_code",
        "devices",
        "update_restricted_version_code IS NULL OR update_restricted_version_code > 0",
    )


def downgrade() -> None:
    op.drop_constraint(
        "ck_devices_update_restricted_version_code", "devices", type_="check"
    )
    op.drop_column("devices", "update_restricted_version_code")
