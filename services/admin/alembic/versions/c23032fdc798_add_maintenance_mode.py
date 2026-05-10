"""add maintenance mode

Revision ID: c23032fdc798
Revises: k2f7g8h9i0j1
Create Date: 2026-05-10 17:50:00.000000

"""
from typing import Sequence, Optional
from alembic import op
import sqlalchemy as sa

# revision identifiers, used by Alembic.
revision: str = 'c23032fdc798'
down_revision: Optional[str] = 'k2f7g8h9i0j1'
branch_labels: Optional[Sequence[str]] = None
depends_on: Optional[Sequence[str]] = None

def upgrade() -> None:
    # Create a system_settings table to store global flags
    op.create_table(
        'system_settings',
        sa.Column('key', sa.String(length=50), primary_key=True),
        sa.Column('value', sa.JSON(), nullable=False),
        sa.Column('updated_at', sa.DateTime(timezone=True), server_default=sa.func.now(), onupdate=sa.func.now())
    )
    # Insert default maintenance mode setting
    op.execute("INSERT INTO system_settings (key, value) VALUES ('maintenance_mode', 'false')")

def downgrade() -> None:
    op.drop_table('system_settings')
