-- The production Admin blackbox predates profile-integrity's safe scalar keys.
-- Keep its strict validator; extend only these three metadata keys.
CREATE OR REPLACE FUNCTION blackbox_metadata_valid(value jsonb) RETURNS boolean
LANGUAGE sql IMMUTABLE AS $$
 SELECT jsonb_typeof(value)='object' AND octet_length(value::text)<=8192
 AND NOT EXISTS (SELECT 1 FROM jsonb_each(CASE WHEN jsonb_typeof(value)='object' THEN value ELSE '{}'::jsonb END) e
 WHERE e.key <> ALL(ARRAY['previous','current','platform','last_management_checkin','last_dns_at','removed_at','reported_at','vpn','dns_protection','always_on_vpn','vpn_permission','other_vpn','device_admin','usage_access','overlay_permission','notification_access','revision','error_category','status','method','path','request_id','message_id','command_uuid','enrollment_token_id','incident_id','source_record_id','request_type','http_status','retry_count','ip_type','action','active','days_of_week','start_time','end_time','timezone','operation','consent','always_on_state','conflict','previous_asn','current_asn','domain','identity_linked','profile_identifier','ownership','generation'])
 OR jsonb_typeof(e.value) NOT IN ('string','number','boolean','null') OR length(e.value::text)>256
 OR e.value::text ~* '(-----BEGIN|Bearer |PRIVATE KEY|password=|api_key=|authorization=)')
$$;
