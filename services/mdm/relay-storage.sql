-- Narrow lifecycle hook: metadata/correlation survive; NotNow retains ciphertext.
-- No decryption keys or private material ever enter PostgreSQL functions.
CREATE OR REPLACE FUNCTION vidi_scrub_relay_command() RETURNS trigger AS $$
BEGIN
 IF NEW.status IN ('Acknowledged','Error','CommandFormatError') THEN
  UPDATE commands SET command='<?xml version="1.0"?><plist version="1.0"><dict><key>VidiRelayScrubbed</key><true/></dict></plist>'
   WHERE command_uuid=NEW.command_uuid
    AND command LIKE '<?xml version="1.0" encoding="UTF-8"?>' || chr(10) || '<!--vidi-relay-sealed-v1-->' || chr(10) || '%';
 END IF;
 RETURN NEW;
END;
$$ LANGUAGE plpgsql;
DROP TRIGGER IF EXISTS vidi_relay_command_cleanup ON command_results;
CREATE TRIGGER vidi_relay_command_cleanup AFTER INSERT OR UPDATE ON command_results
 FOR EACH ROW EXECUTE FUNCTION vidi_scrub_relay_command();
CREATE OR REPLACE VIEW vidi_relay_queue AS
 SELECT q.id,c.command_uuid,q.active,r.status FROM enrollment_queue q
 JOIN commands c ON c.command_uuid=q.command_uuid
 LEFT JOIN command_results r ON r.id=q.id AND r.command_uuid=q.command_uuid
 WHERE c.request_type='InstallProfile' AND (c.command LIKE '<?xml version="1.0" encoding="UTF-8"?>' || chr(10) || '<!--vidi-relay-sealed-v1-->' || chr(10) || '%' OR c.command LIKE '%<key>VidiRelayScrubbed</key>%');
-- Narrow cancellation capability, with fixed search_path against object shadowing.
CREATE OR REPLACE FUNCTION vidi_cancel_relay_command(enrollment text, command_id text) RETURNS boolean
 LANGUAGE plpgsql SECURITY DEFINER SET search_path=public,pg_temp AS $$
DECLARE changed boolean;
BEGIN
 UPDATE enrollment_queue q SET active=false FROM commands c
 WHERE q.id=enrollment AND q.command_uuid=command_id AND c.command_uuid=q.command_uuid
 AND c.request_type='InstallProfile'
 AND c.command LIKE '<?xml version="1.0" encoding="UTF-8"?>' || chr(10) || '<!--vidi-relay-sealed-v1-->' || chr(10) || '%';
 changed=FOUND;
 IF changed THEN
  UPDATE commands SET command='<?xml version="1.0"?><plist version="1.0"><dict><key>VidiRelayScrubbed</key><true/></dict></plist>' WHERE command_uuid=command_id;
 END IF;
 RETURN changed;
END;
$$;
REVOKE ALL ON FUNCTION vidi_cancel_relay_command(text,text) FROM PUBLIC;
