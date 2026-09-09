package db

// VPNResilienceSchema is appended to the existing transactional Core migration ledger.
const VPNResilienceSchema = `CREATE TABLE IF NOT EXISTS vpn_recovery_requests (
        id UUID PRIMARY KEY,
        device_id UUID NOT NULL REFERENCES devices(id) ON DELETE CASCADE,
        requested_by UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
        status TEXT NOT NULL CHECK (status IN ('requested', 'received', 'recovering', 'succeeded', 'already_running',
            'consent_required', 'background_start_restricted', 'monitoring_not_expected', 'expired', 'failed')),
        requested_at TIMESTAMPTZ NOT NULL,
        expires_at TIMESTAMPTZ NOT NULL CHECK (expires_at > requested_at),
        received_at TIMESTAMPTZ,
        completed_at TIMESTAMPTZ,
        CHECK ((completed_at IS NULL) = (status IN ('requested', 'received', 'recovering')))
    );
    CREATE UNIQUE INDEX IF NOT EXISTS uq_vpn_recovery_pending_device ON vpn_recovery_requests(device_id) WHERE completed_at IS NULL;
    CREATE INDEX IF NOT EXISTS ix_vpn_recovery_device_requested ON vpn_recovery_requests(device_id, requested_at DESC);
    CREATE UNIQUE INDEX IF NOT EXISTS uq_vpn_resilience_incident ON alerts(device_id, type)
        WHERE resolved_at IS NULL AND type IN ('vpn_repeated_interruptions', 'vpn_always_on_disabled');`
