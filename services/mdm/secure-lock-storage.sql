-- Fixed, narrow reader capability; it cannot cancel profiles or other commands.
CREATE OR REPLACE FUNCTION vidi_cancel_lock_command(enrollment text, command_id text) RETURNS boolean
 LANGUAGE plpgsql SECURITY DEFINER SET search_path=public,pg_temp AS $$
DECLARE changed boolean;
BEGIN
 DELETE FROM enrollment_queue q USING commands c
 WHERE q.id=enrollment AND q.command_uuid=command_id AND c.command_uuid=q.command_uuid AND c.request_type='DeviceLock';
 changed=FOUND;
 DELETE FROM command_results r USING commands c
 WHERE r.id=enrollment AND r.command_uuid=command_id AND c.command_uuid=r.command_uuid AND c.request_type='DeviceLock';
 DELETE FROM commands c WHERE c.command_uuid=command_id AND c.request_type='DeviceLock'
 AND NOT EXISTS(SELECT 1 FROM enrollment_queue q WHERE q.command_uuid=c.command_uuid);
 RETURN changed;
END;
$$;
REVOKE ALL ON FUNCTION vidi_cancel_lock_command(text,text) FROM PUBLIC;

-- Bound successful lock history per enrollment. Retain unresolved work and a
-- small terminal-result window for webhook recovery; unrelated commands keep
-- their existing retention. A lock without progress never creates more rows.
CREATE OR REPLACE FUNCTION vidi_trim_lock_history() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 IF NOT EXISTS(SELECT 1 FROM commands WHERE command_uuid=NEW.command_uuid AND request_type='DeviceLock') THEN RETURN NEW; END IF;
 DELETE FROM commands c WHERE c.command_uuid IN (
  SELECT history.command_uuid FROM commands history JOIN enrollment_queue q ON q.command_uuid=history.command_uuid
  LEFT JOIN command_results r ON r.command_uuid=q.command_uuid AND r.id=q.id
  WHERE q.id=NEW.id AND history.request_type='DeviceLock' AND (NOT q.active OR r.status IS NOT NULL AND r.status<>'NotNow')
  AND NOT EXISTS(SELECT 1 FROM enrollment_queue other WHERE other.command_uuid=history.command_uuid AND other.id<>NEW.id)
  ORDER BY history.created_at DESC,history.command_uuid DESC OFFSET 16);
 RETURN NEW;
END;
$$;
DROP TRIGGER IF EXISTS vidi_trim_lock_history ON enrollment_queue;
CREATE TRIGGER vidi_trim_lock_history AFTER INSERT ON enrollment_queue FOR EACH ROW EXECUTE FUNCTION vidi_trim_lock_history();
