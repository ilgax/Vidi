-- Operator-run after migrations; never run automatically. Provision a dedicated
-- LOGIN role separately, then: psql -v relay_role=vidi_relay -f relay-grants.sql
-- The role must not inherit broader application privileges.
-- The dedicated role also needs CONNECT on the application database; hardened
-- clusters may have revoked the PUBLIC default, which otherwise surfaces as
-- SQLSTATE 42501 during Relay authorization refresh.
SELECT format('GRANT CONNECT ON DATABASE %I TO %I', current_database(), :'relay_role') \gexec
GRANT USAGE ON SCHEMA public TO :"relay_role";
GRANT SELECT(id,student_id,platform,removed_at,ios_enrollment_generation) ON devices TO :"relay_role";
GRANT SELECT(id,created_by,role) ON users TO :"relay_role";
GRANT SELECT(id,domain,action,student_id,created_by,active,created_at) ON block_rules TO :"relay_role";
GRANT SELECT(id,category,enabled,student_id,created_by,updated_at) ON category_policies TO :"relay_role";
GRANT SELECT(device_id,payload) ON mdm_inventory TO :"relay_role";
GRANT SELECT(key,value) ON system_settings TO :"relay_role";
GRANT SELECT(device_id,authorized_generation,authorized_identity_id,authorized_fingerprint,authorized_not_after) ON ios_relay_identities TO :"relay_role";
GRANT SELECT ON ios_relay_devices TO :"relay_role";
GRANT INSERT(device_id,last_authenticated_at,policy_state),UPDATE(last_authenticated_at,policy_state) ON ios_relay_devices TO :"relay_role";
GRANT SELECT,INSERT,UPDATE,DELETE ON relay_activity,relay_activity_receipts TO :"relay_role";
GRANT INSERT(device_id,student_id,service,category,event_type,metadata) ON device_blackbox_events TO :"relay_role";
GRANT USAGE ON SEQUENCE device_blackbox_events_id_seq TO :"relay_role";
-- Deliberately absent: identity ciphertext, commands, issuer keys, runtime writes,
-- user credentials, enrollment tokens, DNS credentials/log writes, arbitrary DDL.
