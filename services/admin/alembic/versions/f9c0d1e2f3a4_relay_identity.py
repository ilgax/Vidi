"""Dedicated encrypted Relay identities and terminal command scrubbing."""

from pathlib import Path

from alembic import op

revision = "f9c0d1e2f3a4"
down_revision = "f8b9c0d1e2f3"
branch_labels = None
depends_on = None


def upgrade():
    # Execute each dollar-quoted function intact through the driver.
    sql = Path(__file__).with_suffix(".sql").read_text()
    op.execute(
        ("DO $relay_identity$ BEGIN\n" + sql + "\nEND $relay_identity$;").replace(
            ":", r"\:"
        )
    )


def downgrade():
    # Remove managed Relay profiles BEFORE downgrade. Identity loss revokes Relay
    # access; never recover private keys into plaintext during rollback.
    op.execute("""DO $downgrade$ BEGIN
      IF to_regclass('mdm_commands') IS NOT NULL THEN
        UPDATE mdm_commands SET state='failed',plist='',error_message='relay_rollback' WHERE purpose='ios:RelayProfile' AND request_type='InstallProfile';
        DROP TRIGGER IF EXISTS scrub_completed_relay_command ON mdm_commands;
        ALTER TABLE mdm_commands DROP COLUMN IF EXISTS relay_identity_id, DROP COLUMN IF EXISTS relay_desired_hash;
      END IF;
      DROP FUNCTION IF EXISTS scrub_completed_relay_command();
    END $downgrade$;""")
    op.drop_table("ios_relay_identities")
