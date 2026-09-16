"""Gated iOS Relay desired state and replay-safe minute activity."""

from pathlib import Path

from alembic import op

revision = "f8b9c0d1e2f3"
down_revision = "f7a8b9c0d1e2"
branch_labels = None
depends_on = None


def upgrade():
    sql = Path(__file__).with_suffix(".sql").read_text(encoding="utf-8")
    op.execute(
        ("DO $relay_migration$ BEGIN\n" + sql + "\nEND $relay_migration$;").replace(
            ":", r"\:"
        )
    )


def downgrade():
    op.execute("DELETE FROM device_blackbox_events WHERE service='relay'")
    op.execute(
        "ALTER TABLE device_blackbox_events DROP CONSTRAINT device_blackbox_events_service_check"
    )
    op.execute(
        "ALTER TABLE device_blackbox_events ADD CONSTRAINT device_blackbox_events_service_check CHECK(service IN ('core','dns','mdm','admin','proxy','operations','android'))"
    )
    op.execute("DELETE FROM system_settings WHERE key='ios_relay'")
    for table in ("relay_activity", "relay_activity_receipts", "ios_relay_devices"):
        op.drop_table(table)
