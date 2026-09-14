"""Runtime DNS defaults and immutable enrollment snapshots.

Revision ID: f6c7d8e9a0b1
Revises: f5b6c7d8e9a0
"""

import os

import sqlalchemy as sa
from alembic import op
from sqlalchemy.dialects.postgresql import JSONB

revision = "f6c7d8e9a0b1"
down_revision = "f5b6c7d8e9a0"
branch_labels = None
depends_on = None


def upgrade():
    # Frozen migration constants must not import evolving application defaults.
    config = {
        "payload_scope": "System",
        "dns_protocol": "HTTPS",
        "include_server_url": True,
        "server_addresses": ["23.94.105.198"],
        "include_identity": True,
        "on_demand_action": "Connect",
        "supplemental_match_domains": None,
        "allow_failover": None,
    }
    base = os.environ.get("MDM_SERVER_URL") or "https://" + os.environ.get(
        "MDM_DOMAIN", "mdm.example.com"
    )
    snapshot = {**config, "server_url": base.rstrip("/") + "/dns-query"}
    op.add_column(
        "enrollment_tokens", sa.Column("target_platform", sa.Text(), nullable=True)
    )
    op.add_column(
        "enrollment_tokens", sa.Column("ios_dns_config", JSONB(), nullable=True)
    )
    op.add_column(
        "enrollment_tokens", sa.Column("ios_dns_source", sa.Text(), nullable=True)
    )
    op.add_column("devices", sa.Column("ios_dns_config", JSONB(), nullable=True))
    settings = sa.table(
        "system_settings", sa.column("key"), sa.column("value", sa.JSON())
    )
    op.execute(settings.insert().values(key="ios_dns_payload", value=config))
    tokens = sa.table(
        "enrollment_tokens",
        sa.column("ios_dns_config", JSONB()),
        sa.column("ios_dns_source"),
    )
    # NULL target denotes only grandfathered tokens, never a new API choice.
    op.execute(tokens.update().values(ios_dns_config=snapshot, ios_dns_source="legacy"))
    op.create_check_constraint(
        "ck_enrollment_platform_dns",
        "enrollment_tokens",
        """
        ((target_platform IS NULL AND ios_dns_source = 'legacy' AND jsonb_typeof(ios_dns_config) = 'object')
        OR (target_platform = 'android' AND ios_dns_config IS NULL AND ios_dns_source IS NULL)
        OR (target_platform = 'ios' AND jsonb_typeof(ios_dns_config) = 'object' AND ios_dns_source IN ('default', 'custom'))) IS TRUE
    """,
    )
    op.execute("""
        CREATE FUNCTION protect_enrollment_dns_snapshot() RETURNS trigger LANGUAGE plpgsql AS $$
        BEGIN
            IF NEW.target_platform IS DISTINCT FROM OLD.target_platform
               OR NEW.ios_dns_config IS DISTINCT FROM OLD.ios_dns_config
               OR NEW.ios_dns_source IS DISTINCT FROM OLD.ios_dns_source THEN
                RAISE EXCEPTION 'enrollment platform and DNS snapshot are immutable';
            END IF;
            RETURN NEW;
        END $$
    """)
    op.execute("""CREATE TRIGGER enrollment_dns_snapshot_immutable BEFORE UPDATE ON enrollment_tokens
                  FOR EACH ROW EXECUTE FUNCTION protect_enrollment_dns_snapshot()""")


def downgrade():
    op.execute("DROP TRIGGER enrollment_dns_snapshot_immutable ON enrollment_tokens")
    op.execute("DROP FUNCTION protect_enrollment_dns_snapshot()")
    op.drop_constraint("ck_enrollment_platform_dns", "enrollment_tokens")
    for column in ("ios_dns_source", "ios_dns_config", "target_platform"):
        op.drop_column("enrollment_tokens", column)
    op.drop_column("devices", "ios_dns_config")
    op.execute(sa.text("DELETE FROM system_settings WHERE key = 'ios_dns_payload'"))
