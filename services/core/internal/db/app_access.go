package db

// AppAccessSchema is additive and uses the Core transactional migration ledger.
const AppAccessSchema = `
CREATE TABLE IF NOT EXISTS app_access_requests (
 id uuid PRIMARY KEY, student_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
 device_id uuid NOT NULL REFERENCES devices(id) ON DELETE CASCADE,
 responsible_teacher_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
 package_name text NOT NULL CHECK(length(package_name) BETWEEN 1 AND 255),
 app_label text NOT NULL, reason text NOT NULL CHECK(reason IN ('schoolwork','teacher','break','other')),
 student_message text NOT NULL DEFAULT '' CHECK(length(student_message)<=280),
 requested_duration text NOT NULL CHECK(requested_duration IN ('10m','30m','1h','day')),
 created_at timestamptz NOT NULL, expires_at timestamptz NOT NULL CHECK(expires_at>created_at),
 status text NOT NULL CHECK(status IN ('pending','approved','denied','expired','cancelled')),
 resolved_at timestamptz, resolved_by uuid REFERENCES users(id) ON DELETE SET NULL,
 incident_id uuid REFERENCES incidents(id) ON DELETE SET NULL,
 CHECK ((status='pending')=(resolved_at IS NULL)),
 UNIQUE(id,student_id,device_id,package_name)
);
CREATE UNIQUE INDEX IF NOT EXISTS uq_app_access_pending ON app_access_requests(student_id,device_id,package_name) WHERE status='pending';
CREATE INDEX IF NOT EXISTS ix_app_access_device ON app_access_requests(device_id,created_at DESC);
CREATE INDEX IF NOT EXISTS ix_app_access_pending_expiry ON app_access_requests(expires_at) WHERE status='pending';
CREATE INDEX IF NOT EXISTS ix_app_access_student ON app_access_requests(student_id,created_at DESC);
CREATE TABLE IF NOT EXISTS app_access_grants (
 id uuid PRIMARY KEY, request_id uuid NOT NULL UNIQUE,
 student_id uuid NOT NULL, device_id uuid NOT NULL, package_name text NOT NULL,
 approved_by uuid REFERENCES users(id) ON DELETE SET NULL,
 granted_at timestamptz NOT NULL, expires_at timestamptz NOT NULL CHECK(expires_at>granted_at),
 revoked_at timestamptz, expired_at timestamptz,
 FOREIGN KEY(request_id,student_id,device_id,package_name) REFERENCES app_access_requests(id,student_id,device_id,package_name) ON DELETE CASCADE
);
CREATE INDEX IF NOT EXISTS ix_app_access_active ON app_access_grants(device_id,package_name,expires_at) WHERE revoked_at IS NULL AND expired_at IS NULL;
CREATE INDEX IF NOT EXISTS ix_app_access_grant_expiry ON app_access_grants(expires_at) WHERE revoked_at IS NULL AND expired_at IS NULL;
`
