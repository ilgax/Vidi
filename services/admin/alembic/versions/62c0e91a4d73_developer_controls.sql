CREATE TABLE dev_auth_policy (
    singleton boolean PRIMARY KEY DEFAULT true CHECK (singleton),
    factors jsonb NOT NULL DEFAULT '["passkey"]',
    updated_at timestamptz NOT NULL DEFAULT now(),
    updated_by uuid REFERENCES users(id) ON DELETE SET NULL
);
INSERT INTO dev_auth_policy(singleton) VALUES (true);

CREATE TABLE dev_auth_transactions (
    id text PRIMARY KEY,
    device_id uuid NOT NULL REFERENCES devices(id) ON DELETE CASCADE,
    policy_snapshot jsonb NOT NULL,
    current_factor_index integer NOT NULL DEFAULT 0 CHECK (current_factor_index >= 0),
    completed_factors jsonb NOT NULL DEFAULT '[]',
    actor_id uuid REFERENCES users(id) ON DELETE SET NULL,
    attempts integer NOT NULL DEFAULT 0,
    created_at timestamptz NOT NULL DEFAULT now(),
    expires_at timestamptz NOT NULL,
    status text NOT NULL DEFAULT 'pending' CHECK (status IN ('pending','completed','failed'))
);
CREATE INDEX dev_auth_transactions_expiry ON dev_auth_transactions(expires_at);
CREATE TABLE dev_portal_sessions (
    token_hash text PRIMARY KEY,
    purpose text NOT NULL DEFAULT 'android_dev_portal' CHECK (purpose = 'android_dev_portal'),
    device_id uuid NOT NULL REFERENCES devices(id) ON DELETE CASCADE,
    transaction_id text NOT NULL UNIQUE REFERENCES dev_auth_transactions(id) ON DELETE CASCADE,
    expires_at timestamptz NOT NULL
);
CREATE TABLE dev_control_elevations (
    token_hash text PRIMARY KEY,
    purpose text NOT NULL DEFAULT 'remote_dev_controls' CHECK (purpose = 'remote_dev_controls'),
    user_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    auth_version integer NOT NULL,
    login_hash text NOT NULL,
    expires_at timestamptz NOT NULL
);
CREATE TABLE dev_device_state (
    device_id uuid PRIMARY KEY REFERENCES devices(id) ON DELETE CASCADE,
    revision bigint NOT NULL DEFAULT 1 CHECK (revision > 0),
    desired jsonb NOT NULL DEFAULT '{"dev_mode":false,"bypass_blocking":false,"stealth_mode":false,"hidden_packages":[]}',
    updated_at timestamptz NOT NULL DEFAULT now(),
    updated_by uuid REFERENCES users(id) ON DELETE SET NULL,
    applied_revision bigint NOT NULL DEFAULT 0 CHECK (applied_revision >= 0 AND applied_revision <= revision),
    actual jsonb,
    reported_at timestamptz,
    apply_error text NOT NULL DEFAULT ''
);
CREATE TABLE dev_control_audit (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    actor_id uuid,
    device_id uuid,
    source text NOT NULL,
    setting text NOT NULL,
    previous_value jsonb NOT NULL,
    new_value jsonb NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now()
);

-- Blocking is only an authorization gate: revoke capabilities and attempts,
-- preserving the complete settings row and audit history. Only permanent device
-- removal resets overrides. Both transitions serialize with auth/state handlers
-- through the device row, so unblocking cannot revive old authorization.
CREATE FUNCTION reset_blocked_developer_state() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE old_state jsonb;
        reset_state jsonb := '{"dev_mode":false,"bypass_blocking":false,"stealth_mode":false,"hidden_packages":[]}';
BEGIN
    IF (NEW.dev_portal_blocked AND NOT OLD.dev_portal_blocked)
       OR (NEW.removed_at IS NOT NULL AND OLD.removed_at IS NULL) THEN
        DELETE FROM dev_portal_sessions WHERE device_id=NEW.id;
        UPDATE dev_auth_transactions SET status='failed' WHERE device_id=NEW.id AND status='pending';
    END IF;
    IF NEW.removed_at IS NOT NULL AND OLD.removed_at IS NULL THEN
        SELECT desired INTO old_state FROM dev_device_state WHERE device_id=NEW.id FOR UPDATE;
        IF FOUND THEN
            UPDATE dev_device_state SET revision=revision+1,desired=reset_state,
                updated_by=NULL,updated_at=now(),apply_error='' WHERE device_id=NEW.id;
            INSERT INTO dev_control_audit(device_id,source,setting,previous_value,new_value)
                SELECT NEW.id,'device_access_revoked',key,value,reset_state->key
                FROM jsonb_each(old_state) WHERE value IS DISTINCT FROM reset_state->key;
        END IF;
    END IF;
    RETURN NEW;
END $$;
CREATE TRIGGER device_developer_access_revoked AFTER UPDATE OF dev_portal_blocked,removed_at ON devices
FOR EACH ROW EXECUTE FUNCTION reset_blocked_developer_state();
