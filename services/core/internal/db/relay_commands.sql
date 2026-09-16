ALTER TABLE mdm_commands ADD COLUMN IF NOT EXISTS relay_desired_hash text;
ALTER TABLE mdm_commands ADD COLUMN IF NOT EXISTS relay_identity_id uuid;
CREATE OR REPLACE FUNCTION scrub_completed_relay_command() RETURNS trigger AS $scrub$
BEGIN
 IF (NEW.purpose='ios:RelayProfile' OR NEW.profile_identifier='com.vidi.ios.relay') AND NEW.request_type='InstallProfile' THEN
  IF NEW.state IN ('acknowledged','failed') THEN
   NEW.plist='';
   IF NEW.state='acknowledged' THEN
    UPDATE ios_relay_identities SET authorized_identity_id=identity_id,authorized_fingerprint=fingerprint,
     authorized_generation=generation,authorized_not_after=not_after
     WHERE device_id=NEW.device_id AND identity_id=NEW.relay_identity_id;
   END IF;
   IF NEW.error_message IS NOT NULL AND NEW.error_message<>'' THEN NEW.error_message='relay_command_failed'; END IF;
  ELSIF NEW.plist NOT LIKE '<?xml version="1.0" encoding="UTF-8"?>' || chr(10) || '<!--vidi-relay-sealed-v1-->' || chr(10) || '%' THEN
   RAISE EXCEPTION 'Relay InstallProfile requires encrypted storage';
  END IF;
 END IF;
 RETURN NEW;
END;
$scrub$ LANGUAGE plpgsql;
DROP TRIGGER IF EXISTS scrub_completed_relay_command ON mdm_commands;
CREATE TRIGGER scrub_completed_relay_command BEFORE INSERT OR UPDATE ON mdm_commands FOR EACH ROW EXECUTE FUNCTION scrub_completed_relay_command();
