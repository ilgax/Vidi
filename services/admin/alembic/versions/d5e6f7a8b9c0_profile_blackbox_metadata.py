"""Allow the existing profile-integrity producers' three safe scalar fields."""
from pathlib import Path

from alembic import op

revision = "d5e6f7a8b9c0"
down_revision = "c4d5e6f7a8b9"
branch_labels = None
depends_on = None


def upgrade():
    op.execute(Path(__file__).with_suffix(".sql").read_text().replace(":", r"\:"))


def downgrade():
    # Additive compatibility metadata must remain while either Core version is
    # running. Removing the validator keys would break already deployed writers.
    pass
