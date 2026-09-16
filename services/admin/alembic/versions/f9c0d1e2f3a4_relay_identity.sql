CREATE TABLE IF NOT EXISTS ios_relay_identities (
 device_id uuid PRIMARY KEY REFERENCES devices(id) ON DELETE CASCADE,
 generation uuid NOT NULL,
 identity_id uuid NOT NULL UNIQUE,
 fingerprint text NOT NULL UNIQUE CHECK(fingerprint ~ '^[0-9a-f]{64}$'),
 certificate bytea NOT NULL,
 authorized_identity_id uuid NOT NULL,
 authorized_fingerprint text NOT NULL,
 authorized_generation uuid NOT NULL,
 authorized_not_after timestamptz NOT NULL,
 material_ciphertext bytea NOT NULL,
 material_key_version text NOT NULL,
 not_after timestamptz NOT NULL,
 created_at timestamptz NOT NULL DEFAULT now()
);
DO $commands$ BEGIN IF to_regclass('mdm_commands') IS NOT NULL THEN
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

END IF; END $commands$;
