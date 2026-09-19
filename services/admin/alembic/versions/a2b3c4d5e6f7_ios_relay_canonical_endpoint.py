"""Move the gated iOS Relay default endpoint to the canonical Vidi hostname.

The initial Relay migration seeded the retired ``relay.umitylmz.com`` endpoint
with ``ON CONFLICT DO NOTHING``. An already-migrated production database keeps
that row even though no Relay profile was ever installed, so this additive
migration rewrites exactly that retired default. Custom or already-canonical
values of any shape are never overwritten, and the existing fail-closed
endpoint validation remains the runtime authority.
"""

from alembic import op
from sqlalchemy import text

revision = "a2b3c4d5e6f7"
down_revision = "f9c0d1e2f3a4"
branch_labels = None
depends_on = None

RETIRED_ENDPOINT = (
    "https://relay.umitylmz.com/.well-known/masque/udp/"
    "{target_host}/{target_port}/"
)
CANONICAL_ENDPOINT = (
    "https://relay.vidi.ilgax.dev/.well-known/masque/udp/"
    "{target_host}/{target_port}/"
)


def _retarget(old_endpoint: str, new_endpoint: str) -> None:
    # Narrow, key-scoped rewrite: only the exact value transitions.
    op.execute(
        text(
            "UPDATE system_settings "
            "SET value = jsonb_set(value::jsonb, '{endpoint}', "
            "to_jsonb(CAST(:new_endpoint AS text)))::json, updated_at = now() "
            "WHERE key = 'ios_relay' AND value->>'endpoint' = :old_endpoint"
        ).bindparams(new_endpoint=new_endpoint, old_endpoint=old_endpoint)
    )


def upgrade() -> None:
    _retarget(RETIRED_ENDPOINT, CANONICAL_ENDPOINT)


def downgrade() -> None:
    _retarget(CANONICAL_ENDPOINT, RETIRED_ENDPOINT)