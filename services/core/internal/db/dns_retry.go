package db

// DNSRetrySchema is appended to the existing transactional Core migration
// ledger. One durable teacher-requested DNS retry per device; terminal states
// are recovered/still_degraded/expired.
const DNSRetrySchema = `CREATE TABLE IF NOT EXISTS dns_retry_requests (
        id UUID PRIMARY KEY,
        device_id UUID NOT NULL REFERENCES devices(id) ON DELETE CASCADE,
        requested_by UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
        status TEXT NOT NULL CHECK (status IN ('requested', 'received', 'checking', 'recovered', 'still_degraded', 'expired')),
        requested_at TIMESTAMPTZ NOT NULL,
        expires_at TIMESTAMPTZ NOT NULL CHECK (expires_at > requested_at),
        received_at TIMESTAMPTZ,
        completed_at TIMESTAMPTZ,
        CHECK ((completed_at IS NULL) = (status IN ('requested', 'received', 'checking')))
    );
    CREATE UNIQUE INDEX IF NOT EXISTS uq_dns_retry_pending_device ON dns_retry_requests(device_id) WHERE completed_at IS NULL;
    CREATE INDEX IF NOT EXISTS ix_dns_retry_device_requested ON dns_retry_requests(device_id, requested_at DESC);`

// DNSRetryCheckFailedSchema extends the DNS retry status constraint with the
// terminal check_failed result. It is a separate step so environments that
// already applied android_dns_retry_20260919 gain the new status without
// re-running or editing the original migration. check_failed means the forced
// probe was rejected by Vidi (auth/policy/missing identity): emergency
// fallback is disabled, but this is not DNS recovery.
const DNSRetryCheckFailedSchema = `ALTER TABLE dns_retry_requests DROP CONSTRAINT IF EXISTS dns_retry_requests_status_check;
ALTER TABLE dns_retry_requests ADD CONSTRAINT dns_retry_requests_status_check CHECK (status IN ('requested', 'received', 'checking', 'recovered', 'still_degraded', 'check_failed', 'expired'));`
