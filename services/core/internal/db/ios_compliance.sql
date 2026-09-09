-- Core-owned, additive. Keys live in deployment configuration, never beside ciphertext.
ALTER TABLE devices ADD COLUMN IF NOT EXISTS ios_enrollment_generation UUID;
UPDATE devices SET ios_enrollment_generation=gen_random_uuid() WHERE platform='ios' AND ios_enrollment_generation IS NULL;

CREATE TABLE ios_compliance_enrollments (
 device_id UUID NOT NULL REFERENCES devices(id) ON DELETE CASCADE,
 generation UUID NOT NULL,
 seed_ciphertext BYTEA NOT NULL,
 seed_key_version TEXT NOT NULL,
 seed_fingerprint TEXT NOT NULL,
 visibility TEXT NOT NULL DEFAULT 'device',
 policy_fingerprint TEXT NOT NULL DEFAULT '',
 requested_apps JSONB NOT NULL DEFAULT '{}',
 reconcile_at TIMESTAMPTZ NOT NULL DEFAULT now(),
 last_hour BIGINT NOT NULL DEFAULT -1,
 slot_at TIMESTAMPTZ,
 slot_handled BOOLEAN NOT NULL DEFAULT false,
 was_monitored BOOLEAN NOT NULL DEFAULT false,
 follow_up BOOLEAN NOT NULL DEFAULT true,
 due_since TIMESTAMPTZ,
 last_success_at TIMESTAMPTZ,
 last_sequence BIGINT NOT NULL DEFAULT 0,
 freshness TEXT NOT NULL DEFAULT 'never_checked',
 ended_at TIMESTAMPTZ,
 PRIMARY KEY(device_id,generation),
 CHECK(visibility IN ('device','limited','unknown'))
);
CREATE INDEX ios_compliance_due ON ios_compliance_enrollments(reconcile_at) WHERE ended_at IS NULL;
CREATE TABLE ios_compliance_scans (
 sequence BIGSERIAL PRIMARY KEY,
 id UUID NOT NULL UNIQUE,
 device_id UUID NOT NULL,
 generation UUID NOT NULL,
 command_uuid UUID NOT NULL UNIQUE,
 requested_apps JSONB NOT NULL,
 policy_fingerprint TEXT NOT NULL,
 trigger TEXT NOT NULL,
 hourly_slot BIGINT,
 scheduled_at TIMESTAMPTZ NOT NULL,
 prepared_at TIMESTAMPTZ NOT NULL DEFAULT clock_timestamp(),
 dispatched_at TIMESTAMPTZ,
 response_at TIMESTAMPTZ,
 processed_at TIMESTAMPTZ,
 result JSONB,
 state TEXT NOT NULL DEFAULT 'prepared',
 technical_failure BOOLEAN NOT NULL DEFAULT false,
 retry_at TIMESTAMPTZ NOT NULL DEFAULT now(),
 lease_until TIMESTAMPTZ,
 attempts INTEGER NOT NULL DEFAULT 0,
 FOREIGN KEY(device_id,generation) REFERENCES ios_compliance_enrollments(device_id,generation) ON DELETE CASCADE,
 CHECK(state IN ('prepared','pending','not_now','accepted','failed','retired'))
);
CREATE UNIQUE INDEX ios_compliance_hour ON ios_compliance_scans(device_id,generation,hourly_slot) WHERE hourly_slot IS NOT NULL;
CREATE UNIQUE INDEX ios_compliance_outstanding ON ios_compliance_scans(device_id) WHERE state IN ('prepared','pending','not_now','accepted');
CREATE INDEX ios_compliance_dispatch ON ios_compliance_scans(retry_at) WHERE state IN ('prepared','pending','not_now');
CREATE INDEX ios_compliance_project ON ios_compliance_scans(sequence) WHERE response_at IS NOT NULL AND processed_at IS NULL;
CREATE INDEX ios_compliance_retention ON ios_compliance_scans(processed_at);
-- Presence and watermarks survive missing checks and scan/receipt pruning.
CREATE TABLE ios_compliance_apps (
 device_id UUID NOT NULL,
 generation UUID NOT NULL,
 bundle_id TEXT NOT NULL,
 display_name TEXT NOT NULL,
 observation TEXT NOT NULL DEFAULT 'unknown',
 first_detected_at TIMESTAMPTZ,
 last_detected_at TIMESTAMPTZ,
 observed_at TIMESTAMPTZ,
 source_sequence BIGINT NOT NULL DEFAULT 0,
 applicable_since TIMESTAMPTZ NOT NULL DEFAULT now(),
 applies BOOLEAN NOT NULL DEFAULT true,
 resolution_reason TEXT NOT NULL DEFAULT '',
 incident_id UUID REFERENCES incidents(id) ON DELETE SET NULL,
 PRIMARY KEY(device_id,generation,bundle_id),
 FOREIGN KEY(device_id,generation) REFERENCES ios_compliance_enrollments(device_id,generation) ON DELETE CASCADE,
 CHECK(observation IN ('unknown','present','absent','installing'))
);
CREATE INDEX ios_compliance_active_apps ON ios_compliance_apps(device_id,generation) WHERE applies;
-- Wake durable work in existing enrollment/policy transactions, including Admin.
CREATE FUNCTION ios_compliance_device_change() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 IF NEW.platform='ios' THEN
  IF TG_OP='INSERT' THEN
   NEW.ios_enrollment_generation=gen_random_uuid();
  ELSIF OLD.removed_at IS NOT NULL AND NEW.removed_at IS NULL THEN
   NEW.ios_enrollment_generation=gen_random_uuid();
  ELSIF NEW.ios_enrollment_generation IS NULL THEN
   NEW.ios_enrollment_generation=gen_random_uuid();
  END IF;
  IF TG_OP='UPDATE' THEN
   IF NEW.last_management_checkin IS DISTINCT FROM OLD.last_management_checkin
    AND (OLD.last_management_checkin IS NULL OR OLD.last_management_checkin<now()-interval '15 minutes') THEN
    UPDATE ios_compliance_scans SET retry_at=now() WHERE device_id=NEW.id AND state IN ('prepared','pending','not_now');
    UPDATE ios_compliance_enrollments SET reconcile_at=now(),
     follow_up=follow_up OR (due_since IS NOT NULL AND due_since<now()-interval '15 minutes')
     WHERE device_id=NEW.id AND ended_at IS NULL;
   END IF;
   IF OLD.app_block_policy_revision IS DISTINCT FROM NEW.app_block_policy_revision
    OR OLD.removed_at IS DISTINCT FROM NEW.removed_at
    OR OLD.management_ready_at IS DISTINCT FROM NEW.management_ready_at THEN
    UPDATE ios_compliance_enrollments SET reconcile_at=now(),follow_up=true WHERE device_id=NEW.id AND ended_at IS NULL;
   END IF;
  END IF;
 END IF;
 RETURN NEW;
END $$;
CREATE TRIGGER ios_compliance_device_change BEFORE INSERT OR UPDATE ON devices FOR EACH ROW EXECUTE FUNCTION ios_compliance_device_change();
