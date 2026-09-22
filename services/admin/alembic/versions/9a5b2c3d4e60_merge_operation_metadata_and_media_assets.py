"""Join additive operation metadata and independently landed media artwork."""

revision = "9a5b2c3d4e60"
down_revision = ("d5e6f7a8b9c0", "7f2a9c1e6b84")
branch_labels = None
depends_on = None


def upgrade() -> None:
    # Both parent migrations remain intact; no accepted work or media is changed.
    pass


def downgrade() -> None:
    pass
