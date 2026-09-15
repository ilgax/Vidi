CREATE INDEX IF NOT EXISTS incident_device_history ON incidents(device_id,last_seen_at DESC,id);
CREATE INDEX IF NOT EXISTS incident_event_time ON incident_events(incident_id,occurred_at DESC,id DESC);
CREATE INDEX IF NOT EXISTS mdm_command_history ON mdm_commands(device_id,created_at DESC,id);

CREATE OR REPLACE FUNCTION protect_incident_decision() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 IF OLD.kind='decision_snapshot' THEN
  RAISE EXCEPTION 'Incident decision snapshots are immutable';
 END IF;
 RETURN NEW;
END $$;
DROP TRIGGER IF EXISTS immutable_incident_decision ON incident_events;
CREATE TRIGGER immutable_incident_decision BEFORE UPDATE ON incident_events
FOR EACH ROW EXECUTE FUNCTION protect_incident_decision();
