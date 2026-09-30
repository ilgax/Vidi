-- Additive schema. Legacy alerts remain intact and are fenced at activation.
ALTER TABLE devices ADD COLUMN IF NOT EXISTS incident_removal_source text;
CREATE TABLE IF NOT EXISTS incident_control (
 singleton boolean PRIMARY KEY DEFAULT true CHECK(singleton), enabled boolean NOT NULL DEFAULT false,
 enabled_at timestamptz
);
INSERT INTO incident_control(singleton) VALUES(true) ON CONFLICT DO NOTHING;
CREATE TABLE IF NOT EXISTS incidents (
 id uuid PRIMARY KEY, dedup_key text NOT NULL, type text NOT NULL,
 audience text NOT NULL CHECK(audience IN ('teacher','dev','both')),
 component text NOT NULL DEFAULT '', student_id uuid REFERENCES users(id) ON DELETE CASCADE,
 device_id uuid REFERENCES devices(id) ON DELETE SET NULL,
 teacher_severity text CHECK(teacher_severity IN ('info','warning','critical')),
 dev_severity text CHECK(dev_severity IN ('warning','critical')),
 state text NOT NULL CHECK(state IN ('detected','recovering','active','resolved')),
 requires_attention boolean NOT NULL DEFAULT false,
 first_seen_at timestamptz NOT NULL, last_seen_at timestamptz NOT NULL,
 healthy_since timestamptz, resolved_at timestamptz, monitored_since timestamptz,
 occurrence_count integer NOT NULL DEFAULT 1 CHECK(occurrence_count > 0),
 recovery_count integer NOT NULL DEFAULT 0 CHECK(recovery_count >= 0),
 impacted boolean NOT NULL DEFAULT false, confirmed boolean NOT NULL DEFAULT false,
 suppressed boolean NOT NULL DEFAULT false, suppression_reason text NOT NULL DEFAULT '',
 root_id uuid REFERENCES incidents(id) ON DELETE SET NULL,
 details jsonb NOT NULL DEFAULT '{}', version bigint NOT NULL DEFAULT 1,
 CHECK ((state = 'resolved') = (resolved_at IS NOT NULL)),
 CHECK ((audience = 'dev' AND teacher_severity IS NULL) OR (audience IN ('teacher','both') AND teacher_severity IS NOT NULL)),
 CHECK ((audience = 'teacher' AND dev_severity IS NULL) OR (audience IN ('dev','both') AND dev_severity IS NOT NULL))
);
CREATE UNIQUE INDEX IF NOT EXISTS incident_open_key ON incidents(dedup_key) WHERE resolved_at IS NULL;
CREATE INDEX IF NOT EXISTS incident_student_history ON incidents(student_id,last_seen_at DESC,id);
CREATE INDEX IF NOT EXISTS incident_type_device ON incidents(device_id,type) WHERE resolved_at IS NULL;
CREATE INDEX IF NOT EXISTS incident_attention ON incidents(audience,teacher_severity) WHERE resolved_at IS NULL;
CREATE INDEX IF NOT EXISTS incident_retention ON incidents(resolved_at) WHERE resolved_at IS NOT NULL;
CREATE INDEX IF NOT EXISTS incident_root ON incidents(root_id) WHERE root_id IS NOT NULL;
CREATE TABLE IF NOT EXISTS incident_observation_receipts (
 source_key text PRIMARY KEY, incident_id uuid REFERENCES incidents(id) ON DELETE SET NULL,
 observed_at timestamptz NOT NULL
);
CREATE INDEX IF NOT EXISTS incident_receipt_retention ON incident_observation_receipts(observed_at);
CREATE TABLE IF NOT EXISTS incident_events (
 id bigserial PRIMARY KEY, incident_id uuid NOT NULL REFERENCES incidents(id) ON DELETE CASCADE,
 kind text NOT NULL, occurred_at timestamptz NOT NULL, details jsonb NOT NULL DEFAULT '{}',
 teacher_visible boolean NOT NULL DEFAULT true
);
CREATE INDEX IF NOT EXISTS incident_event_timeline ON incident_events(incident_id,id);
CREATE TABLE IF NOT EXISTS incident_affected (
 incident_id uuid NOT NULL REFERENCES incidents(id) ON DELETE CASCADE,
 device_id uuid NOT NULL REFERENCES devices(id) ON DELETE CASCADE,
 student_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
 first_seen_at timestamptz NOT NULL, recovered_at timestamptz, impacted boolean NOT NULL DEFAULT true,
 PRIMARY KEY(incident_id,device_id)
);
CREATE INDEX IF NOT EXISTS incident_affected_owner ON incident_affected(student_id,incident_id);
CREATE TABLE IF NOT EXISTS incident_acknowledgements (
 incident_id uuid NOT NULL REFERENCES incidents(id) ON DELETE CASCADE,
 user_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
 acknowledged_at timestamptz NOT NULL, PRIMARY KEY(incident_id,user_id)
);
-- A teacher can delete an acknowledged incident from their own list. It comes
-- back if the problem happens again (occurrence_count moves past this value).
ALTER TABLE incident_acknowledgements ADD COLUMN IF NOT EXISTS dismissed_occurrence_count integer;
CREATE TABLE IF NOT EXISTS incident_mutes (
 student_id uuid PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
 user_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
 until_at timestamptz NOT NULL, until_monitoring boolean NOT NULL DEFAULT false,
 created_at timestamptz NOT NULL DEFAULT now()
);
CREATE TABLE IF NOT EXISTS incident_preferences (
 user_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE, type text NOT NULL,
 settings jsonb NOT NULL, PRIMARY KEY(user_id,type)
);
CREATE TABLE IF NOT EXISTS incident_user_locales (
 user_id uuid PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
 locale text NOT NULL CHECK(locale IN ('en','tr'))
);
CREATE TABLE IF NOT EXISTS incident_deliveries (
 id bigserial PRIMARY KEY, incident_id uuid NOT NULL REFERENCES incidents(id) ON DELETE CASCADE,
 user_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE, audience text NOT NULL,
 reason text NOT NULL, version bigint NOT NULL, created_at timestamptz NOT NULL DEFAULT now(),
 delivered_at timestamptz, next_attempt_at timestamptz NOT NULL DEFAULT now(),
 attempts integer NOT NULL DEFAULT 0, last_error_code text,
 UNIQUE(incident_id,user_id,audience,reason,version)
);
CREATE INDEX IF NOT EXISTS incident_delivery_pending ON incident_deliveries(next_attempt_at) WHERE delivered_at IS NULL;
CREATE TABLE IF NOT EXISTS incident_delivery_tokens (
 delivery_id bigint NOT NULL REFERENCES incident_deliveries(id) ON DELETE CASCADE,
 token_hash text NOT NULL, delivered_at timestamptz NOT NULL DEFAULT now(), PRIMARY KEY(delivery_id,token_hash)
);
CREATE TABLE IF NOT EXISTS incident_recovery_receipts (
 job_id uuid NOT NULL REFERENCES repair_jobs(id) ON DELETE CASCADE,
 state text NOT NULL, PRIMARY KEY(job_id,state)
);
-- Old Core/Admin versions may still issue their old SQL during rollout. Returning
-- NULL is intentional: their INSERT RETURNING sees no row and cannot push it.
CREATE OR REPLACE FUNCTION fence_legacy_alerts() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 IF EXISTS(SELECT 1 FROM incident_control WHERE enabled) THEN RETURN NULL; END IF;
 RETURN NEW;
END $$;
DROP TRIGGER IF EXISTS alerts_v2_fence ON alerts;
CREATE TRIGGER alerts_v2_fence BEFORE INSERT OR UPDATE ON alerts FOR EACH ROW EXECUTE FUNCTION fence_legacy_alerts();
