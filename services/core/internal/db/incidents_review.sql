-- Corrections are additive for installations that already applied Alerts v2.
CREATE TABLE IF NOT EXISTS incident_switch_projection (
 device_id uuid NOT NULL, client_event_id uuid NOT NULL,
 incident_id uuid REFERENCES incidents(id) ON DELETE SET NULL,
 pending boolean NOT NULL DEFAULT true, updated_at timestamptz NOT NULL DEFAULT now(),
 PRIMARY KEY(device_id,client_event_id),
 FOREIGN KEY(device_id,client_event_id) REFERENCES android_user_switch_events(device_id,client_event_id) ON DELETE CASCADE
);
CREATE INDEX IF NOT EXISTS incident_switch_pending ON incident_switch_projection(updated_at) WHERE pending;
ALTER TABLE incident_deliveries ADD COLUMN IF NOT EXISTS completed_at timestamptz;
ALTER TABLE incident_deliveries ADD COLUMN IF NOT EXISTS outcome text NOT NULL DEFAULT 'pending'
 CHECK(outcome IN ('pending','delivered','undeliverable','no_recipient'));
UPDATE incident_deliveries SET completed_at=delivered_at,outcome='delivered' WHERE delivered_at IS NOT NULL AND completed_at IS NULL;
-- Old generic failures need a fresh, classified attempt; they are not proof of an outage.
UPDATE incident_deliveries SET last_error_code='legacy_unclassified',next_attempt_at=now()
 WHERE completed_at IS NULL AND last_error_code='provider_failure';
CREATE INDEX IF NOT EXISTS incident_delivery_ready ON incident_deliveries(next_attempt_at) WHERE completed_at IS NULL;
CREATE TABLE IF NOT EXISTS incident_delivery_rejections (
 delivery_id bigint NOT NULL REFERENCES incident_deliveries(id) ON DELETE CASCADE,
 token_hash text NOT NULL, registration_version text NOT NULL, rejected_at timestamptz NOT NULL DEFAULT now(),
 PRIMARY KEY(delivery_id,token_hash,registration_version)
);
