-- Metadata is deliberately flat and allowlisted. No arbitrary dumps, nested
-- objects, credentials, certificates, user-controlled messages or domains.
ALTER TABLE devices ADD COLUMN IF NOT EXISTS panel_ref uuid NOT NULL DEFAULT gen_random_uuid();
CREATE UNIQUE INDEX IF NOT EXISTS ix_devices_panel_ref ON devices(panel_ref);
CREATE INDEX IF NOT EXISTS enrollment_pre_device ON enrollment_tokens(pre_device_id);
CREATE INDEX IF NOT EXISTS blackbox_audit_target_time ON audit_events(target_type,target_id,created_at DESC);
CREATE FUNCTION blackbox_metadata_valid(value jsonb) RETURNS boolean
LANGUAGE sql IMMUTABLE AS $$
 SELECT jsonb_typeof(value) = 'object' AND octet_length(value::text) <= 8192
 AND NOT EXISTS (
   SELECT 1 FROM jsonb_each(CASE WHEN jsonb_typeof(value)='object' THEN value ELSE '{}'::jsonb END) e
   WHERE e.key <> ALL(ARRAY['previous','current','platform','last_management_checkin',
     'last_dns_at','removed_at','reported_at','vpn','dns_protection','always_on_vpn',
     'vpn_permission','other_vpn','device_admin','usage_access','overlay_permission',
     'notification_access','revision','error_category','status','method','path',
     'request_id','message_id','command_uuid','enrollment_token_id','incident_id',
     'source_record_id','request_type','http_status','retry_count','ip_type',
     'action','active','days_of_week','start_time','end_time','timezone','operation',
     'consent','always_on_state','conflict','previous_asn','current_asn','domain','identity_linked'])
   OR jsonb_typeof(e.value) NOT IN ('string','number','boolean','null')
   OR length(e.value::text) > 256
   OR e.value::text ~* '(-----BEGIN|Bearer |PRIVATE KEY|password=|api_key=|authorization=)'
 )
$$;

CREATE TABLE device_blackbox_events (
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 device_id uuid NOT NULL,
 student_id uuid REFERENCES users(id) ON DELETE CASCADE,
 occurred_at timestamptz NOT NULL DEFAULT now(),
 service text NOT NULL CHECK (service IN ('core','dns','mdm','admin','proxy','operations','android')),
 category text NOT NULL CHECK (category IN ('enrollment','management','dns','network','policy','enforcement','lifecycle')),
 event_type text NOT NULL CHECK (event_type ~ '^[a-z][a-z0-9_.]{0,79}$'),
 severity text NOT NULL DEFAULT 'info' CHECK (severity IN ('info','warning','error')),
 source_record_type text NOT NULL DEFAULT 'devices' CHECK (source_record_type ~ '^[a-z_]{1,64}$'),
 source_record_id text CHECK (length(source_record_id) <= 128),
 metadata jsonb NOT NULL DEFAULT '{}' CHECK (blackbox_metadata_valid(metadata)),
 created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX ix_blackbox_device_time ON device_blackbox_events(device_id, occurred_at DESC, id DESC);
CREATE INDEX ix_blackbox_retention ON device_blackbox_events(occurred_at, id);

CREATE FUNCTION record_device_blackbox_transition() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE kind text; category_name text; info jsonb;
BEGIN
 IF TG_OP = 'INSERT' THEN
   INSERT INTO device_blackbox_events(device_id,student_id,category,event_type,service,source_record_id,metadata)
   VALUES(NEW.id,NEW.student_id,'enrollment','device.finalized','core',NEW.id::text,jsonb_build_object('platform',NEW.platform));
   RETURN NEW;
 END IF;
 FOR kind, category_name, info IN
   SELECT 'enrollment.changed','lifecycle',jsonb_build_object('removed_at',NEW.removed_at)
     WHERE NEW.removed_at IS DISTINCT FROM OLD.removed_at
   UNION ALL SELECT 'management.ready','management',jsonb_build_object('last_management_checkin',NEW.last_management_checkin)
     WHERE NEW.management_ready_at IS DISTINCT FROM OLD.management_ready_at
   UNION ALL SELECT 'management.contact','management',jsonb_build_object('last_management_checkin',NEW.last_management_checkin)
     WHERE NEW.last_management_checkin IS NOT NULL AND (OLD.last_management_checkin IS NULL OR floor(extract(epoch FROM NEW.last_management_checkin)/300) > floor(extract(epoch FROM OLD.last_management_checkin)/300))
   UNION ALL SELECT 'network.changed','network',jsonb_build_object('previous',OLD.last_ip,'current',NEW.last_ip,'ip_type',NEW.last_ip_type,'previous_asn',OLD.last_asn,'current_asn',NEW.last_asn)
     WHERE (NEW.last_ip,NEW.last_asn,NEW.last_ip_type) IS DISTINCT FROM (OLD.last_ip,OLD.last_asn,OLD.last_ip_type)
   UNION ALL SELECT 'policy.changed','policy',jsonb_build_object('revision',NEW.app_block_policy_revision)
     WHERE NEW.app_block_policy_revision IS DISTINCT FROM OLD.app_block_policy_revision
   UNION ALL SELECT 'enforcement.changed','enforcement',
     jsonb_build_object('reported_at',NEW.protection_health_reported_at,
       'vpn',NEW.protection_health->>'vpn','dns_protection',NEW.protection_health->>'dns_protection',
       'device_admin',NEW.protection_health->>'device_admin','usage_access',NEW.protection_health->>'usage_access',
       'overlay_permission',NEW.protection_health->>'overlay_permission','notification_access',NEW.protection_health->>'notification_access')
     WHERE (NEW.protection_health->>'vpn',NEW.protection_health->>'dns_protection',NEW.protection_health->>'device_admin',NEW.protection_health->>'usage_access',NEW.protection_health->>'overlay_permission',NEW.protection_health->>'notification_access')
       IS DISTINCT FROM (OLD.protection_health->>'vpn',OLD.protection_health->>'dns_protection',OLD.protection_health->>'device_admin',OLD.protection_health->>'usage_access',OLD.protection_health->>'overlay_permission',OLD.protection_health->>'notification_access')
   UNION ALL SELECT 'vpn.state_changed','enforcement',jsonb_build_object(
     'reported_at',NEW.protection_health_reported_at,
     'consent',NEW.protection_health#>>'{vpn_recovery,consent}',
     'always_on_state',NEW.protection_health#>>'{vpn_recovery,always_on_state}',
     'conflict',NEW.protection_health#>>'{vpn_recovery,possible_vpn_conflict}')
     WHERE (NEW.protection_health#>>'{vpn_recovery,consent}',NEW.protection_health#>>'{vpn_recovery,always_on_state}',NEW.protection_health#>>'{vpn_recovery,possible_vpn_conflict}')
       IS DISTINCT FROM (OLD.protection_health#>>'{vpn_recovery,consent}',OLD.protection_health#>>'{vpn_recovery,always_on_state}',OLD.protection_health#>>'{vpn_recovery,possible_vpn_conflict}')
 LOOP
   INSERT INTO device_blackbox_events(device_id,student_id,category,event_type,service,source_record_id,metadata)
   VALUES(NEW.id,NEW.student_id,category_name,kind,'core',NEW.id::text,info);
 END LOOP;
 RETURN NEW;
END $$;
CREATE TRIGGER device_blackbox_transition AFTER INSERT OR UPDATE OF removed_at, management_ready_at,
 last_management_checkin, last_ip, last_asn, last_ip_type, app_block_policy_revision, protection_health ON devices
 FOR EACH ROW EXECUTE FUNCTION record_device_blackbox_transition();

CREATE FUNCTION protect_blackbox_event() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 RAISE EXCEPTION 'Blackbox events are append-only';
END $$;
CREATE TRIGGER immutable_blackbox_event BEFORE UPDATE ON device_blackbox_events
FOR EACH ROW EXECUTE FUNCTION protect_blackbox_event();

CREATE FUNCTION purge_device_blackbox() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 DELETE FROM device_blackbox_events WHERE device_id=OLD.id;
 RETURN OLD;
END $$;
CREATE TRIGGER purge_device_blackbox BEFORE DELETE ON devices
FOR EACH ROW EXECUTE FUNCTION purge_device_blackbox();

-- Policy changes are low-volume. Retain the affected device relationship even
-- after the policy is deleted; source IDs link to the authoritative record.
CREATE FUNCTION record_blackbox_policy() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE row_data jsonb; info jsonb; owner uuid; student uuid;
BEGIN
 IF TG_OP='UPDATE' AND to_jsonb(NEW)=to_jsonb(OLD) THEN RETURN NEW; END IF;
 row_data := CASE WHEN TG_OP='DELETE' THEN to_jsonb(OLD) ELSE to_jsonb(NEW) END;
 student := (row_data->>'student_id')::uuid;
 owner := (row_data->>'created_by')::uuid;
 info := jsonb_build_object('operation',lower(TG_OP));
 IF TG_TABLE_NAME='schedules' THEN
   info := info || jsonb_build_object('days_of_week',row_data->>'days_of_week',
     'start_time',row_data->>'start_time','end_time',row_data->>'end_time',
     'timezone',left(row_data->>'timezone',120));
 ELSE
   info := info || jsonb_build_object('action',row_data->>'action','active',row_data->'active','domain',left(row_data->>'domain',250));
 END IF;
 INSERT INTO device_blackbox_events(device_id,student_id,service,category,event_type,source_record_type,source_record_id,metadata)
 SELECT d.id,d.student_id,'admin','policy',TG_TABLE_NAME||'.'||lower(TG_OP),TG_TABLE_NAME,row_data->>'id',info
 FROM devices d JOIN users s ON s.id=d.student_id
 WHERE d.student_id=student OR (student IS NULL AND s.created_by=owner);
 RETURN CASE WHEN TG_OP='DELETE' THEN OLD ELSE NEW END;
END $$;
CREATE TRIGGER blackbox_schedule AFTER INSERT OR UPDATE OR DELETE ON schedules
FOR EACH ROW EXECUTE FUNCTION record_blackbox_policy();
CREATE TRIGGER blackbox_block_rule AFTER INSERT OR UPDATE OR DELETE ON block_rules
FOR EACH ROW EXECUTE FUNCTION record_blackbox_policy();
