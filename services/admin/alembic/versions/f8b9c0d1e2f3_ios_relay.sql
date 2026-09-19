-- Secret-free desired state and bounded minute activity. No bootstrap changes.
CREATE TABLE ios_relay_devices (
 device_id uuid PRIMARY KEY REFERENCES devices(id) ON DELETE CASCADE,
 runtime_override text NOT NULL DEFAULT 'inherit' CHECK(runtime_override IN ('inherit','enabled','disabled')),
 desired_hash text NOT NULL DEFAULT '', desired_uuid text NOT NULL DEFAULT '',
 mode text NOT NULL DEFAULT 'awaiting_device_information',
 profile_state text NOT NULL DEFAULT 'unknown',
 resolved_at timestamptz, last_authenticated_at timestamptz,
 policy_state text NOT NULL DEFAULT 'unknown' CHECK(policy_state IN ('unknown','healthy','last_known_good','fail_open'))
);
CREATE TABLE relay_activity_receipts (
 batch_id uuid PRIMARY KEY, payload_hash bytea NOT NULL CHECK(octet_length(payload_hash)=32),
 created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX relay_receipts_retention ON relay_activity_receipts(created_at);
CREATE TABLE relay_activity (
 device_id uuid NOT NULL REFERENCES devices(id) ON DELETE CASCADE,
 bucket_start timestamptz NOT NULL,
 hostname text NOT NULL DEFAULT '' CHECK(length(hostname)<=253 AND hostname !~ '[/?:@#[:space:]]'),
 destination_ip text NOT NULL DEFAULT '' CHECK(destination_ip='' OR destination_ip::inet IS NOT NULL),
 transport text NOT NULL CHECK(transport IN ('tcp','udp')),
 decision text NOT NULL CHECK(decision IN ('allow','deny')),
 reason text NOT NULL CHECK(reason IN ('allow','manual','category','private_relay','policy_unavailable','category_unavailable','ip_only','unclassified')),
 first_seen timestamptz NOT NULL, last_seen timestamptz NOT NULL,
 connections bigint NOT NULL CHECK(connections>=0), blocked bigint NOT NULL CHECK(blocked>=0),
 uploaded bigint NOT NULL CHECK(uploaded>=0), downloaded bigint NOT NULL CHECK(downloaded>=0),
 flow_milliseconds bigint NOT NULL CHECK(flow_milliseconds>=0),
 PRIMARY KEY(device_id,bucket_start,hostname,destination_ip,transport,decision,reason)
);
CREATE INDEX relay_activity_retention ON relay_activity(bucket_start);
INSERT INTO system_settings(key,value) VALUES('ios_relay','{"fleet_enabled":false,"additional_excluded_domains":[],"endpoint":"https://relay.vidi.ilgax.dev/.well-known/masque/udp/{target_host}/{target_port}/"}') ON CONFLICT(key) DO NOTHING;
ALTER TABLE device_blackbox_events DROP CONSTRAINT device_blackbox_events_service_check;
ALTER TABLE device_blackbox_events ADD CONSTRAINT device_blackbox_events_service_check CHECK(service IN ('core','dns','mdm','admin','proxy','operations','android','relay'));
