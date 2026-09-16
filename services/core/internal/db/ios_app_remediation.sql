-- Episodes survive command retries and completed episodes are never recycled.
CREATE TABLE ios_app_remediation_devices (
 device_id UUID PRIMARY KEY REFERENCES devices(id) ON DELETE CASCADE,
 runtime_override TEXT NOT NULL DEFAULT 'inherit' CHECK(runtime_override IN ('inherit','enabled','disabled'))
);
CREATE TABLE ios_app_remediations (
 id UUID PRIMARY KEY,
 device_id UUID NOT NULL,
 generation UUID NOT NULL,
 bundle_id TEXT NOT NULL,
 state TEXT NOT NULL DEFAULT 'confirming' CHECK(state IN ('confirming','confirmed','management_requested','awaiting_user','managed','removal_ready','removal_requested','verifying_removal','removed','rejected','exhausted','canceled','failed')),
 rejection_count INTEGER NOT NULL DEFAULT 0 CHECK(rejection_count>=0),
 automatic_attempts_exhausted BOOLEAN NOT NULL DEFAULT false,
 manual_attempt BOOLEAN NOT NULL DEFAULT false,
 next_retry_at TIMESTAMPTZ,
 confirmation_at TIMESTAMPTZ,
 confirmation_command_uuid UUID,
 takeover_command_uuid UUID,
 removal_command_uuid UUID,
 current_command_uuid UUID,
 last_managed_state TEXT NOT NULL DEFAULT '',
 reason TEXT NOT NULL DEFAULT '',
 started_at TIMESTAMPTZ NOT NULL DEFAULT clock_timestamp(),
 updated_at TIMESTAMPTZ NOT NULL DEFAULT clock_timestamp(),
 reconcile_at TIMESTAMPTZ NOT NULL DEFAULT now(),
 completed_at TIMESTAMPTZ,
 canceled_at TIMESTAMPTZ,
 notified_at TIMESTAMPTZ,
 FOREIGN KEY(device_id,generation) REFERENCES ios_compliance_enrollments(device_id,generation) ON DELETE CASCADE
);
CREATE UNIQUE INDEX ios_app_remediation_authority ON ios_app_remediations(device_id,generation,bundle_id) WHERE completed_at IS NULL;
CREATE INDEX ios_app_remediation_due ON ios_app_remediations(reconcile_at) WHERE completed_at IS NULL;
CREATE INDEX ios_app_remediation_history ON ios_app_remediations(device_id,generation,bundle_id,started_at DESC);
CREATE TABLE ios_app_remediation_commands (
 command_uuid UUID PRIMARY KEY,
 episode_id UUID NOT NULL REFERENCES ios_app_remediations(id) ON DELETE CASCADE,
 kind TEXT NOT NULL CHECK(kind IN ('confirm','takeover','status','removal_confirm','remove','verify')),
 prepared_at TIMESTAMPTZ NOT NULL DEFAULT clock_timestamp(),
 dispatched_at TIMESTAMPTZ,
 delivered_at TIMESTAMPTZ,
 processed_at TIMESTAMPTZ,
 retired_at TIMESTAMPTZ
);

CREATE INDEX ios_app_remediation_command_episode ON ios_app_remediation_commands(episode_id);

-- Capture only transitions, never worker heartbeats or arbitrary Apple payloads.
CREATE FUNCTION ios_app_remediation_blackbox() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE event_name TEXT;
BEGIN
 IF TG_OP='UPDATE' AND NEW.state=OLD.state AND NEW.rejection_count=OLD.rejection_count THEN RETURN NEW; END IF;
 IF to_regclass('device_blackbox_events') IS NULL THEN RETURN NEW; END IF;
 event_name := CASE
 WHEN TG_OP='UPDATE' AND NEW.manual_attempt AND OLD.state IN ('exhausted','failed') AND NEW.state='confirming' THEN 'manual_retry_requested'
 WHEN NEW.state='confirmed' THEN 'eligible_app_confirmed'
 WHEN NEW.state='exhausted' AND NOT OLD.automatic_attempts_exhausted THEN 'automatic_attempts_exhausted'
 WHEN TG_OP='UPDATE' AND NEW.rejection_count>OLD.rejection_count THEN 'management_rejected'
 WHEN NEW.state='managed' THEN 'management_obtained'
 WHEN NEW.state='removed' THEN 'removal_confirmed'
 WHEN NEW.state='canceled' THEN 'canceled'
 ELSE NEW.state END;
 INSERT INTO device_blackbox_events(device_id,student_id,service,category,event_type,source_record_type,source_record_id,metadata)
 SELECT NEW.device_id,d.student_id,'core','enforcement','app_remediation.'||event_name,'ios_app_remediations',NEW.id::text,
 jsonb_build_object('status',NEW.state,'retry_count',NEW.rejection_count,'error_category',NEW.reason)
 FROM devices d WHERE d.id=NEW.device_id;
 RETURN NEW;
END $$;
CREATE TRIGGER ios_app_remediation_blackbox AFTER INSERT OR UPDATE ON ios_app_remediations FOR EACH ROW EXECUTE FUNCTION ios_app_remediation_blackbox();

CREATE FUNCTION ios_app_remediation_delivery_blackbox() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 IF OLD.delivered_at IS NULL AND NEW.delivered_at IS NOT NULL AND NEW.kind IN ('takeover','remove') AND to_regclass('device_blackbox_events') IS NOT NULL THEN
 INSERT INTO device_blackbox_events(device_id,student_id,service,category,event_type,source_record_type,source_record_id,metadata)
 SELECT r.device_id,d.student_id,'mdm','enforcement','app_remediation.'||NEW.kind||'_dispatched','ios_app_remediations',r.id::text,
 jsonb_build_object('command_uuid',NEW.command_uuid::text)
 FROM ios_app_remediations r JOIN devices d ON d.id=r.device_id WHERE r.id=NEW.episode_id;
 END IF;
 RETURN NEW;
END $$;
CREATE TRIGGER ios_app_remediation_delivery_blackbox AFTER UPDATE ON ios_app_remediation_commands FOR EACH ROW EXECUTE FUNCTION ios_app_remediation_delivery_blackbox();
