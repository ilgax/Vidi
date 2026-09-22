-- Public identity and correlation only. Domain rows remain the lifecycle owner.
CREATE TABLE device_operations (
 operation_id TEXT PRIMARY KEY DEFAULT ('op_' || replace(gen_random_uuid()::text,'-','')) CHECK(operation_id ~ '^op_[0-9a-f]{32}$'),
 device_id UUID NOT NULL REFERENCES devices(id) ON DELETE CASCADE,
 kind TEXT NOT NULL CHECK(kind IN ('screen_time','vpn_recovery','dns_retry','ios_inventory','ios_status','ios_profile_repair','lock')),
 screen_time_id UUID UNIQUE REFERENCES screen_time_requests(id) ON DELETE CASCADE,
 vpn_recovery_id UUID UNIQUE REFERENCES vpn_recovery_requests(id) ON DELETE CASCADE,
 dns_retry_id UUID UNIQUE REFERENCES dns_retry_requests(id) ON DELETE CASCADE,
 mdm_command_id UUID UNIQUE REFERENCES mdm_commands(command_uuid) ON DELETE CASCADE,
 lock_revision BIGINT,
 lock_source_id UUID UNIQUE,
 desired_locked BOOLEAN,
 enrollment_generation UUID,
 enrolled_at TIMESTAMPTZ,
 accepted_at TIMESTAMPTZ,
 updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
 version BIGINT NOT NULL DEFAULT 1 CHECK(version>0),
 CHECK(num_nonnulls(screen_time_id,vpn_recovery_id,dns_retry_id,mdm_command_id,lock_revision)=1),
 UNIQUE(device_id,lock_revision)
);
CREATE INDEX device_operations_recent ON device_operations(device_id,accepted_at DESC,operation_id);
CREATE TABLE device_operation_receipts (
 actor_id UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
 effective_id UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
 actor_role TEXT NOT NULL,
 effective_role TEXT NOT NULL,
 client_request_id UUID NOT NULL,
 device_id UUID REFERENCES devices(id) ON DELETE CASCADE,
 kind TEXT NOT NULL,
 intent_digest BYTEA NOT NULL CHECK(octet_length(intent_digest)=32),
 enrollment_context TEXT NOT NULL,
 operation_id TEXT REFERENCES device_operations(operation_id) ON DELETE CASCADE,
 requested_count INTEGER NOT NULL DEFAULT 0,
 pending_count INTEGER NOT NULL DEFAULT 0,
 failed_count INTEGER NOT NULL DEFAULT 0,
 response_status INTEGER NOT NULL CHECK(response_status BETWEEN 200 AND 299),
 created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
 expires_at TIMESTAMPTZ NOT NULL DEFAULT now()+interval '24 hours',
 PRIMARY KEY(actor_id,effective_id,actor_role,effective_role,client_request_id)
);
CREATE INDEX device_operation_receipts_expiry ON device_operation_receipts(expires_at);
-- A status refresh genuinely has up to two source commands; no child lifecycle.
CREATE TABLE device_operation_commands (
 operation_id TEXT NOT NULL REFERENCES device_operations(operation_id) ON DELETE CASCADE,
 command_uuid UUID NOT NULL REFERENCES mdm_commands(command_uuid) ON DELETE CASCADE,
 PRIMARY KEY(operation_id,command_uuid)
);
-- Correlation receipts contain no inventory entries. Their life follows the command.
CREATE TABLE mdm_inventory_receipts (
 command_uuid UUID PRIMARY KEY REFERENCES mdm_commands(command_uuid) ON DELETE CASCADE,
 device_id UUID NOT NULL REFERENCES devices(id) ON DELETE CASCADE,
 generation UUID NOT NULL,
 resource TEXT NOT NULL CHECK(resource IN ('installed_apps','device_information','profile_list','profile_evidence')),
 revision TEXT NOT NULL UNIQUE DEFAULT ('inv_' || replace(gen_random_uuid()::text,'-','')),
 captured_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
ALTER TABLE mdm_installed_app_inventory ADD COLUMN command_uuid UUID;
ALTER TABLE mdm_installed_app_inventory ADD COLUMN generation UUID;
ALTER TABLE mdm_inventory ADD COLUMN command_uuid UUID;
ALTER TABLE mdm_inventory ADD COLUMN generation UUID;

CREATE FUNCTION device_operation_source() RETURNS trigger LANGUAGE plpgsql AS $$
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
CREATE TRIGGER device_operation_source AFTER INSERT OR UPDATE ON screen_time_requests FOR EACH ROW EXECUTE FUNCTION device_operation_source();
CREATE TRIGGER device_operation_source AFTER INSERT OR UPDATE ON vpn_recovery_requests FOR EACH ROW EXECUTE FUNCTION device_operation_source();
CREATE TRIGGER device_operation_source AFTER INSERT OR UPDATE ON dns_retry_requests FOR EACH ROW EXECUTE FUNCTION device_operation_source();
CREATE TRIGGER device_operation_source AFTER INSERT OR UPDATE ON mdm_commands FOR EACH ROW EXECUTE FUNCTION device_operation_source();

CREATE FUNCTION device_operation_lock() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 -- Match the existing ownership-transfer request retirement contract: an ended
 -- enrollment cannot receive or complete old Android requests. This does not
 -- alter lock intent, collection cadence, cooldowns, or any request's TTL.
 IF (OLD.removed_at IS NULL AND NEW.removed_at IS NOT NULL) OR NEW.enrolled_at IS DISTINCT FROM OLD.enrolled_at THEN
  UPDATE screen_time_requests SET status='expired',completed_at=now(),failure_code='enrollment_ended' WHERE device_id=NEW.id AND status='pending';
  UPDATE vpn_recovery_requests SET status='expired',completed_at=now() WHERE device_id=NEW.id AND completed_at IS NULL;
  UPDATE dns_retry_requests SET status='expired',completed_at=now() WHERE device_id=NEW.id AND completed_at IS NULL;
 END IF;
 IF NEW.enrolled_at IS DISTINCT FROM OLD.enrolled_at OR NEW.ios_enrollment_generation IS DISTINCT FROM OLD.ios_enrollment_generation THEN
  UPDATE device_operations SET version=version+1,updated_at=now() WHERE device_id=NEW.id;
 END IF;
 IF NEW.lock_revision IS DISTINCT FROM OLD.lock_revision THEN
  INSERT INTO device_operations(device_id,kind,lock_revision,lock_source_id,desired_locked,enrollment_generation,enrolled_at,accepted_at)
  VALUES(NEW.id,'lock',NEW.lock_revision,gen_random_uuid(),NEW.locked_until IS NOT NULL,NEW.ios_enrollment_generation,NEW.enrolled_at,now()) ON CONFLICT DO NOTHING;
  UPDATE device_operations SET version=version+1,updated_at=now() WHERE device_id=NEW.id AND kind='lock' AND lock_revision=OLD.lock_revision;
  DELETE FROM device_operations WHERE device_id=NEW.id AND kind='lock' AND lock_revision<NEW.lock_revision-100;
 ELSIF (NEW.protection_health->'secure_lock') IS DISTINCT FROM (OLD.protection_health->'secure_lock') OR NEW.removed_at IS DISTINCT FROM OLD.removed_at THEN
  UPDATE device_operations SET version=version+1,updated_at=now() WHERE device_id=NEW.id AND kind='lock' AND lock_revision=NEW.lock_revision;
 END IF;
 RETURN NEW;
END $$;
CREATE TRIGGER device_operation_lock AFTER UPDATE ON devices FOR EACH ROW EXECUTE FUNCTION device_operation_lock();

CREATE FUNCTION device_operation_inventory() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 UPDATE device_operations SET version=version+1,updated_at=now() WHERE mdm_command_id=NEW.command_uuid OR operation_id IN (SELECT operation_id FROM device_operation_commands WHERE command_uuid=NEW.command_uuid);
 RETURN NEW;
END $$;
CREATE TRIGGER device_operation_inventory AFTER INSERT ON mdm_inventory_receipts FOR EACH ROW EXECUTE FUNCTION device_operation_inventory();

-- Metadata-only discovery. No command is sent, and no historical transition is invented.
INSERT INTO device_operations(device_id,kind,screen_time_id,enrollment_generation,enrolled_at,accepted_at,updated_at)
 SELECT r.device_id,'screen_time',r.id,d.ios_enrollment_generation,CASE WHEN r.requested_at>=d.enrolled_at THEN d.enrolled_at END,r.requested_at,COALESCE(r.completed_at,r.requested_at) FROM screen_time_requests r JOIN devices d ON d.id=r.device_id ON CONFLICT DO NOTHING;
INSERT INTO device_operations(device_id,kind,vpn_recovery_id,enrollment_generation,enrolled_at,accepted_at,updated_at)
 SELECT r.device_id,'vpn_recovery',r.id,d.ios_enrollment_generation,CASE WHEN r.requested_at>=d.enrolled_at THEN d.enrolled_at END,r.requested_at,COALESCE(r.completed_at,r.received_at,r.requested_at) FROM vpn_recovery_requests r JOIN devices d ON d.id=r.device_id ON CONFLICT DO NOTHING;
INSERT INTO device_operations(device_id,kind,dns_retry_id,enrollment_generation,enrolled_at,accepted_at,updated_at)
 SELECT r.device_id,'dns_retry',r.id,d.ios_enrollment_generation,CASE WHEN r.requested_at>=d.enrolled_at THEN d.enrolled_at END,r.requested_at,COALESCE(r.completed_at,r.received_at,r.requested_at) FROM dns_retry_requests r JOIN devices d ON d.id=r.device_id ON CONFLICT DO NOTHING;
INSERT INTO device_operations(device_id,kind,mdm_command_id,enrollment_generation,enrolled_at,accepted_at,updated_at)
 SELECT c.device_id,CASE WHEN c.purpose='ios:InstalledAppList' THEN 'ios_inventory' WHEN c.purpose IN ('ios:ProfileList','ios:DeviceInformation') THEN 'ios_status' ELSE 'ios_profile_repair' END,c.command_uuid,
 CASE WHEN c.profile_generation IS NOT NULL THEN c.profile_generation WHEN c.created_at>=d.enrolled_at THEN d.ios_enrollment_generation END,CASE WHEN c.created_at>=d.enrolled_at THEN d.enrolled_at END,c.created_at,COALESCE(c.completed_at,c.created_at)
 FROM mdm_commands c JOIN devices d ON d.id=c.device_id
 WHERE (c.purpose='ios:InstalledAppList' AND c.request_type='InstalledApplicationList') OR c.purpose IN ('ios:ProfileList','ios:DeviceInformation') OR (c.request_type IN ('InstallProfile','RemoveProfile') AND c.profile_identifier LIKE 'com.vidi.%' AND c.purpose NOT IN ('ios:AppCompliance','ios:AppRemediation')) ON CONFLICT DO NOTHING;
INSERT INTO device_operations(device_id,kind,lock_revision,lock_source_id,desired_locked,enrollment_generation,enrolled_at)
 SELECT id,'lock',lock_revision,gen_random_uuid(),locked_until IS NOT NULL,ios_enrollment_generation,enrolled_at FROM devices WHERE lock_revision>0 ON CONFLICT DO NOTHING;

-- PostgreSQL delivers NOTIFY only after commit. This is a lossy hint, not an outbox.
CREATE FUNCTION device_operation_notification() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 PERFORM pg_notify('vidi_device_operation',json_build_object('operation_id',NEW.operation_id,'device_id',NEW.device_id,'version',NEW.version)::text);
 RETURN NEW;
END $$;
CREATE TRIGGER device_operation_notification AFTER INSERT OR UPDATE OF version ON device_operations FOR EACH ROW EXECUTE FUNCTION device_operation_notification();

-- Dispatch metadata belongs to existing read commands, not the public registry.
ALTER TABLE mdm_commands ADD COLUMN read_dispatch_lease_until TIMESTAMPTZ;
ALTER TABLE mdm_commands ADD COLUMN read_dispatch_after TIMESTAMPTZ NOT NULL DEFAULT now();
ALTER TABLE mdm_commands ADD COLUMN read_dispatch_attempts INTEGER NOT NULL DEFAULT 0;

ALTER TABLE mdm_commands ADD COLUMN read_dispatch_claim UUID;

-- A command-specific evidence receipt survives replacement of the current profile
-- inventory. It is deleted with its source command and contains no profile body.
CREATE FUNCTION device_operation_profile_evidence() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 INSERT INTO mdm_inventory_receipts(command_uuid,device_id,generation,resource,captured_at)
 SELECT c.command_uuid,NEW.device_id,NEW.generation,'profile_evidence',NEW.observed_at
 FROM mdm_commands c JOIN ios_relay_devices r ON r.device_id=c.device_id
 WHERE c.device_id=NEW.device_id AND c.profile_generation=NEW.generation
 AND c.profile_identifier=NEW.identifier AND c.state='acknowledged'
 AND NEW.observed_at>c.acknowledged_at AND c.relay_desired_hash=r.desired_hash
 AND ((c.request_type='InstallProfile' AND NEW.state='current') OR (c.request_type='RemoveProfile' AND NEW.state='intentionally_absent'))
 ON CONFLICT DO NOTHING;
 RETURN NEW;
END $$;
CREATE TRIGGER device_operation_profile_evidence AFTER INSERT OR UPDATE ON ios_profile_integrity FOR EACH ROW EXECUTE FUNCTION device_operation_profile_evidence();
CREATE FUNCTION device_operation_profile_snapshot() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 IF NEW.command_uuid IS NOT NULL AND NEW.generation IS NOT NULL THEN
  INSERT INTO mdm_inventory_receipts(command_uuid,device_id,generation,resource,captured_at)
  VALUES(NEW.command_uuid,NEW.device_id,NEW.generation,'profile_list',NEW.captured_at) ON CONFLICT DO NOTHING;
 END IF;
 RETURN NEW;
END $$;
CREATE TRIGGER device_operation_profile_snapshot AFTER INSERT OR UPDATE ON mdm_profile_list_inventory FOR EACH ROW EXECUTE FUNCTION device_operation_profile_snapshot();
INSERT INTO mdm_inventory_receipts(command_uuid,device_id,generation,resource,captured_at)
 SELECT command_uuid,device_id,generation,'profile_list',captured_at FROM mdm_profile_list_inventory
 WHERE command_uuid IS NOT NULL AND generation IS NOT NULL ON CONFLICT DO NOTHING;


CREATE FUNCTION device_operation_profile_revision() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 IF NEW.desired_hash IS DISTINCT FROM OLD.desired_hash THEN
  UPDATE device_operations o SET version=version+1,updated_at=now() FROM mdm_commands c
  WHERE o.mdm_command_id=c.command_uuid AND o.device_id=NEW.device_id AND o.kind='ios_profile_repair' AND c.relay_desired_hash IS DISTINCT FROM NEW.desired_hash;
 END IF;
 RETURN NEW;
END $$;
CREATE TRIGGER device_operation_profile_revision AFTER UPDATE ON ios_relay_devices FOR EACH ROW EXECUTE FUNCTION device_operation_profile_revision();
