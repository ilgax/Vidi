"""Persistent developer authentication and desired/actual Android state.

Revision ID: 62c0e91a4d73
Revises: e6f7a8b9c0d1
"""

from pathlib import Path

from alembic import op

revision = "62c0e91a4d73"
down_revision = "e6f7a8b9c0d1"
branch_labels = None
depends_on = None


def upgrade():
    sql = Path(__file__).with_suffix(".sql").read_text()
    tables, function = sql.split("CREATE FUNCTION", 1)
    function, trigger = function.split("CREATE TRIGGER", 1)
    # asyncpg accepts one prepared statement at a time. Preserve the complete
    # PL/pgSQL body, including its internal semicolons and literal JSON colons.
    for statement in tables.split(";"):
        if statement.strip():
            op.execute(statement.replace(":", r"\:"))
    op.execute(("CREATE FUNCTION" + function).replace(":", r"\:"))
    op.execute("CREATE TRIGGER" + trigger)


def downgrade():
    op.execute("DROP TRIGGER device_developer_access_revoked ON devices")
    op.execute("DROP FUNCTION reset_blocked_developer_state()")
    for table in (
        "dev_control_audit",
        "dev_device_state",
        "dev_control_elevations",
        "dev_portal_sessions",
        "dev_auth_transactions",
        "dev_auth_policy",
    ):
        op.execute(f"DROP TABLE {table}")
