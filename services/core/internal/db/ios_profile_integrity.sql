-- Safe metadata only. Existing evidence is deliberately not promoted to a new epoch.
ALTER TABLE enrollment_tokens ADD COLUMN ios_bootstrap_manifest JSONB;
ALTER TABLE mdm_commands ADD COLUMN profile_generation UUID;
ALTER TABLE mdm_commands ADD COLUMN profile_processed_at TIMESTAMPTZ;
ALTER TABLE mdm_profile_list_inventory ADD COLUMN generation UUID;
ALTER TABLE mdm_profile_list_inventory ADD COLUMN command_uuid UUID;
ALTER TABLE mdm_profiles ADD COLUMN manifest_metadata JSONB;
CREATE TABLE ios_bootstrap_profile_expectations (
 device_id UUID NOT NULL REFERENCES devices(id) ON DELETE CASCADE,
 enrollment_generation UUID NOT NULL,
 manifest JSONB NOT NULL,
 format_version INTEGER NOT NULL DEFAULT 1 CHECK(format_version=1),
 created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
 PRIMARY KEY(device_id,enrollment_generation)
);
CREATE TABLE ios_profile_integrity (
 device_id UUID NOT NULL REFERENCES devices(id) ON DELETE CASCADE,
 generation UUID NOT NULL,
 identifier TEXT NOT NULL,
 ownership TEXT NOT NULL CHECK(ownership IN ('managed','bootstrap')),
 state TEXT NOT NULL CHECK(state IN ('current','missing','outdated','drifted','intentionally_absent','unknown')),
 observed_at TIMESTAMPTZ NOT NULL,
 first_drift_at TIMESTAMPTZ,
 last_drift_at TIMESTAMPTZ,
 dimensions JSONB NOT NULL DEFAULT '{}',
 repair_command_uuid UUID,
 PRIMARY KEY(device_id,generation,identifier)
);
CREATE TABLE ios_profile_repair_devices (
 device_id UUID PRIMARY KEY REFERENCES devices(id) ON DELETE CASCADE,
 runtime_override TEXT NOT NULL DEFAULT 'inherit' CHECK(runtime_override IN ('inherit','enabled','disabled'))
);
CREATE FUNCTION ios_profile_command_generation() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 IF NEW.request_type IN ('ProfileList','InstallProfile','RemoveProfile') THEN
  SELECT ios_enrollment_generation INTO NEW.profile_generation FROM devices WHERE id=NEW.device_id;
 END IF;
 RETURN NEW;
END $$;
CREATE TRIGGER ios_profile_command_generation BEFORE INSERT ON mdm_commands FOR EACH ROW EXECUTE FUNCTION ios_profile_command_generation();
CREATE FUNCTION ios_profile_integrity_event() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE event_name TEXT;
BEGIN
 IF TG_OP='UPDATE' AND NEW.state=OLD.state AND NEW.first_drift_at IS NOT DISTINCT FROM OLD.first_drift_at THEN RETURN NEW; END IF;
 IF to_regclass('device_blackbox_events') IS NULL THEN RETURN NEW; END IF;
 IF NEW.state IN ('missing','outdated','drifted') AND (TG_OP='INSERT' OR OLD.first_drift_at IS NULL) THEN
  event_name:=CASE WHEN NEW.ownership='bootstrap' THEN 'bootstrap_changed' ELSE 'drift_detected' END;
 ELSIF TG_OP='UPDATE' AND OLD.first_drift_at IS NOT NULL AND NEW.state IN ('current','intentionally_absent') THEN
  event_name:=CASE WHEN OLD.repair_command_uuid IS NOT NULL THEN 'repair_verified' ELSE 'recovered' END;
 ELSE RETURN NEW;
 END IF;
 INSERT INTO device_blackbox_events(device_id,student_id,service,category,event_type,metadata)
 SELECT NEW.device_id,student_id,'core','management','profile_integrity.'||event_name,
 jsonb_build_object('profile_identifier',NEW.identifier,'ownership',NEW.ownership,'status',NEW.state,'generation',NEW.generation)
 FROM devices WHERE id=NEW.device_id;
 RETURN NEW;
END $$;
CREATE TRIGGER ios_profile_integrity_event AFTER INSERT OR UPDATE ON ios_profile_integrity FOR EACH ROW EXECUTE FUNCTION ios_profile_integrity_event();
CREATE FUNCTION ios_bootstrap_expectation_created() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 IF NEW.platform='ios' AND (TG_OP='INSERT' OR NEW.ios_enrollment_generation IS DISTINCT FROM OLD.ios_enrollment_generation) THEN
  UPDATE mdm_commands SET state='failed',completed_at=now(),error_message='profile_enrollment_ended' WHERE device_id=NEW.id AND request_type IN ('ProfileList','InstallProfile','RemoveProfile') AND profile_generation IS DISTINCT FROM NEW.ios_enrollment_generation AND state IN ('queued','pending','not_now');
  INSERT INTO ios_bootstrap_profile_expectations(device_id,enrollment_generation,manifest)
  SELECT NEW.id,NEW.ios_enrollment_generation,ios_bootstrap_manifest FROM enrollment_tokens
  WHERE pre_device_id=NEW.id AND ios_bootstrap_manifest IS NOT NULL ORDER BY created_at DESC LIMIT 1
  ON CONFLICT DO NOTHING;
 END IF;
 RETURN NEW;
END $$;
CREATE TRIGGER ios_bootstrap_expectation_created AFTER INSERT OR UPDATE ON devices FOR EACH ROW EXECUTE FUNCTION ios_bootstrap_expectation_created();
-- Command transition logging shares the command transaction and is duplicate-safe.
CREATE FUNCTION ios_profile_repair_event() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE event_name TEXT;
BEGIN
 IF NEW.profile_identifier<>'com.vidi.ios.relay' OR NEW.request_type<>'InstallProfile' THEN RETURN NEW; END IF;
 IF TG_OP='INSERT' THEN
  UPDATE ios_profile_integrity SET repair_command_uuid=NEW.command_uuid WHERE device_id=NEW.device_id AND generation=NEW.profile_generation AND identifier=NEW.profile_identifier AND first_drift_at IS NOT NULL;
  IF NOT FOUND THEN RETURN NEW; END IF;
  event_name:='repair_requested';
 ELSIF NEW.state IS DISTINCT FROM OLD.state AND NEW.state IN ('acknowledged','failed') THEN
  IF NOT EXISTS(SELECT 1 FROM ios_profile_integrity WHERE repair_command_uuid=NEW.command_uuid) THEN RETURN NEW; END IF;
  event_name:=CASE WHEN NEW.state='acknowledged' THEN 'repair_command_acknowledged' ELSE 'repair_failed' END;
 ELSE RETURN NEW;
 END IF;
 INSERT INTO device_blackbox_events(device_id,student_id,service,category,event_type,metadata)
 SELECT NEW.device_id,student_id,'core','management','profile_integrity.'||event_name,
 jsonb_build_object('profile_identifier',NEW.profile_identifier,'ownership','managed','command_uuid',NEW.command_uuid,'generation',NEW.profile_generation)
 FROM devices WHERE id=NEW.device_id;
 RETURN NEW;
END $$;
CREATE TRIGGER ios_profile_repair_event AFTER INSERT OR UPDATE ON mdm_commands FOR EACH ROW EXECUTE FUNCTION ios_profile_repair_event();
