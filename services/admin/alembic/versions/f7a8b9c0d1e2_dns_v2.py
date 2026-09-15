"""Hash-only DNS v2 authentication, with deterministic enrollment reservations.

Existing device and enrollment snapshots are deliberately untouched.
"""

import sqlalchemy as sa
from alembic import op

revision = "f7a8b9c0d1e2"
down_revision = "f6b7c8d9e0a1"
branch_labels = None
depends_on = None


def upgrade():
    # Enforce new writes without rewriting or validating historical evidence.
    op.execute(
        "ALTER TABLE device_blackbox_events ADD CONSTRAINT blackbox_dns_url_redaction CHECK (metadata::text !~* '/dns-query/') NOT VALID"
    )
    for table in ("enrollment_tokens", "devices"):
        op.add_column(
            table, sa.Column("dns_credential_hash", sa.LargeBinary(), nullable=True)
        )
        op.add_column(
            table,
            sa.Column(
                "dns_credential_created_at", sa.DateTime(timezone=True), nullable=True
            ),
        )
        op.create_check_constraint(
            f"ck_{table}_dns_hash",
            table,
            "dns_credential_hash IS NULL OR octet_length(dns_credential_hash)=32",
        )
    op.add_column(
        "enrollment_tokens",
        sa.Column("dns_credential_nonce", sa.LargeBinary(), nullable=True),
    )
    op.create_check_constraint(
        "ck_enrollment_dns_nonce",
        "enrollment_tokens",
        "dns_credential_nonce IS NULL OR octet_length(dns_credential_nonce)=32",
    )
    op.add_column(
        "devices",
        sa.Column(
            "dns_credential_last_used_at", sa.DateTime(timezone=True), nullable=True
        ),
    )


def downgrade():
    op.drop_constraint("blackbox_dns_url_redaction", "device_blackbox_events")
    op.drop_column("devices", "dns_credential_last_used_at")
    op.drop_constraint("ck_enrollment_dns_nonce", "enrollment_tokens")
    op.drop_column("enrollment_tokens", "dns_credential_nonce")
    for table in ("devices", "enrollment_tokens"):
        op.drop_constraint(f"ck_{table}_dns_hash", table)
        op.drop_column(table, "dns_credential_created_at")
        op.drop_column(table, "dns_credential_hash")
