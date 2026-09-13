package db

// TransferHistorySchema retains historical requesting actors after a teacher is
// purged; the device FK continues to own VPN recovery record lifetime.
const TransferHistorySchema = `ALTER TABLE vpn_recovery_requests DROP CONSTRAINT IF EXISTS vpn_recovery_requests_requested_by_fkey;`
