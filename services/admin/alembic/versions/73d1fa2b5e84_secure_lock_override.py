"""Explicit authorization of one existing developer credential for offline locks."""

from alembic import op

revision = "73d1fa2b5e84"
down_revision = "62c0e91a4d73"
branch_labels = None
depends_on = None


def upgrade():
    op.execute("""CREATE TABLE secure_lock_override_authorization (
        singleton boolean PRIMARY KEY DEFAULT true CHECK (singleton),
        version bigint NOT NULL DEFAULT 0 CHECK (version >= 0),
        credential_id uuid REFERENCES passkey_credentials(id) ON DELETE SET NULL,
        updated_by uuid REFERENCES users(id) ON DELETE SET NULL,
        updated_at timestamptz NOT NULL DEFAULT now()
    )""")
    op.execute(
        "INSERT INTO secure_lock_override_authorization(singleton) VALUES (true)"
    )
    # Deletion/demotion must advance the synchronization version too. A delayed
    # older heartbeat must never reinstall the pre-revocation authorization.
    op.execute("""CREATE FUNCTION advance_secure_lock_authorization() RETURNS trigger
        LANGUAGE plpgsql AS $$ BEGIN
        NEW.version := OLD.version + 1;
        NEW.updated_at := now();
        RETURN NEW;
        END $$""")
    op.execute("""CREATE TRIGGER secure_lock_authorization_changed BEFORE UPDATE
        ON secure_lock_override_authorization FOR EACH ROW
        EXECUTE FUNCTION advance_secure_lock_authorization()""")
    op.execute("""CREATE FUNCTION revoke_secure_lock_developer() RETURNS trigger
        LANGUAGE plpgsql AS $$ BEGIN
        IF NEW.role <> 'dev' OR NOT NEW.is_active THEN
          UPDATE secure_lock_override_authorization SET credential_id = NULL
          WHERE credential_id IN (SELECT id FROM passkey_credentials WHERE user_id = NEW.id);
        END IF;
        RETURN NEW;
        END $$""")
    op.execute("""CREATE TRIGGER secure_lock_developer_changed AFTER UPDATE OF role,is_active
        ON users FOR EACH ROW EXECUTE FUNCTION revoke_secure_lock_developer()""")
    op.execute("""CREATE TABLE secure_lock_override_events (
        device_id uuid NOT NULL,
        enrollment_generation uuid NOT NULL,
        client_event_id uuid NOT NULL,
        lock_revision bigint NOT NULL CHECK (lock_revision >= 0),
        credential_reference uuid NOT NULL,
        authorization_version bigint NOT NULL CHECK (authorization_version >= 0),
        occurred_at timestamptz NOT NULL,
        received_at timestamptz NOT NULL DEFAULT now(),
        PRIMARY KEY(device_id,enrollment_generation,client_event_id)
    )""")


def downgrade():
    op.execute("DROP TABLE secure_lock_override_events")
    op.execute("DROP TRIGGER secure_lock_developer_changed ON users")
    op.execute("DROP FUNCTION revoke_secure_lock_developer()")
    op.execute("DROP TABLE secure_lock_override_authorization")
    op.execute("DROP FUNCTION advance_secure_lock_authorization()")
