-- Persistent iOS Secure Lock (repeated, revision-fenced DeviceLock).
-- Applied after device_operations; redefines only the trigger function body.
CREATE OR REPLACE FUNCTION device_operation_source() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE family TEXT; source_id UUID; accepted TIMESTAMPTZ;
BEGIN
 IF TG_TABLE_NAME='screen_time_requests' THEN family:='screen_time'; source_id:=NEW.id; accepted:=NEW.requested_at;
 ELSIF TG_TABLE_NAME='vpn_recovery_requests' THEN family:='vpn_recovery'; source_id:=NEW.id; accepted:=NEW.requested_at;
 ELSIF TG_TABLE_NAME='dns_retry_requests' THEN family:='dns_retry'; source_id:=NEW.id; accepted:=NEW.requested_at;
 ELSE
  source_id:=NEW.command_uuid; accepted:=NEW.created_at;
  family:=CASE
   WHEN NEW.purpose='ios:InstalledAppList' AND NEW.request_type='InstalledApplicationList' THEN 'ios_inventory'
   WHEN NEW.purpose IN ('ios:ProfileList','ios:DeviceInformation') THEN 'ios_status'
   WHEN NEW.request_type IN ('InstallProfile','RemoveProfile') AND NEW.profile_identifier LIKE 'com.vidi.%' AND NEW.purpose NOT IN ('ios:AppCompliance','ios:AppRemediation') THEN 'ios_profile_repair'
   ELSE NULL END;
  IF family IS NULL THEN
   -- Persistent iOS Secure Lock repeats DeviceLock every few seconds. Once a
   -- revision has device acknowledgement evidence, its public child no longer
   -- changes, so repetitions must not notify every dashboard subscriber.
   IF TG_OP='UPDATE' AND NEW.purpose='ios:DeviceLock' AND EXISTS(
    SELECT 1 FROM device_operation_commands mine JOIN device_operation_commands sibling ON sibling.operation_id=mine.operation_id
    JOIN mdm_commands other ON other.command_uuid=sibling.command_uuid
    WHERE mine.command_uuid=source_id AND other.command_uuid<>source_id AND other.purpose='ios:DeviceLock' AND other.state='acknowledged') THEN
    RETURN NEW;
   END IF;
   IF TG_OP='UPDATE' AND (NEW.state,NEW.completed_at,NEW.acknowledged_at) IS DISTINCT FROM (OLD.state,OLD.completed_at,OLD.acknowledged_at) THEN
    UPDATE device_operations SET version=version+1,updated_at=now() WHERE operation_id IN (SELECT operation_id FROM device_operation_commands WHERE command_uuid=source_id);
   END IF;
   RETURN NEW;
  END IF;
 END IF;
 IF TG_OP='INSERT' THEN
  INSERT INTO device_operations(device_id,kind,screen_time_id,vpn_recovery_id,dns_retry_id,mdm_command_id,enrollment_generation,enrolled_at,accepted_at,updated_at)
  SELECT NEW.device_id,family,
   CASE WHEN family='screen_time' THEN source_id END,CASE WHEN family='vpn_recovery' THEN source_id END,CASE WHEN family='dns_retry' THEN source_id END,
   CASE WHEN TG_TABLE_NAME='mdm_commands' THEN source_id END,COALESCE((to_jsonb(NEW)->>'profile_generation')::uuid,d.ios_enrollment_generation),CASE WHEN accepted>=d.enrolled_at THEN d.enrolled_at END,accepted,accepted
  FROM devices d WHERE d.id=NEW.device_id ON CONFLICT DO NOTHING;
 ELSIF TG_TABLE_NAME='mdm_commands' THEN
  IF (NEW.state,NEW.completed_at,NEW.acknowledged_at,NEW.profile_processed_at) IS DISTINCT FROM (OLD.state,OLD.completed_at,OLD.acknowledged_at,OLD.profile_processed_at) THEN
   UPDATE device_operations SET version=version+1,updated_at=now() WHERE mdm_command_id=source_id OR operation_id IN (SELECT operation_id FROM device_operation_commands WHERE command_uuid=source_id);
  END IF;
 ELSE
  -- These rows have no heartbeat fields. An identical result is not a milestone.
  IF to_jsonb(NEW) IS DISTINCT FROM to_jsonb(OLD) THEN
   UPDATE device_operations SET version=version+1,updated_at=now() WHERE screen_time_id=source_id OR vpn_recovery_id=source_id OR dns_retry_id=source_id;
  END IF;
 END IF;
 RETURN NEW;
END $$;

-- Unrevisioned DeviceLock rows from the retired one-shot internal endpoint can
-- never be authorized for delivery. End them as cancellations, not failures.
UPDATE mdm_commands c SET state='failed',error_message='lock_intent_ended',completed_at=now()
 WHERE c.purpose='ios:DeviceLock' AND c.state IN ('queued','pending','not_now')
 AND NOT EXISTS(SELECT 1 FROM device_operations o WHERE o.device_id=c.device_id AND o.kind='lock' AND o.lock_revision=c.desired_revision);
