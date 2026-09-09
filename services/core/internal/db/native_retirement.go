package db

// Native retirement revokes historical app capabilities and removes their queued
// command secrets. Keep the inert table shape for rollback binaries: dropping it
// would break the supported automatic rollback path and ledger replay.
const nativeRetirementSchema = `
DELETE FROM ios_native_clients;
UPDATE mdm_commands SET
 plist = '',
 state = CASE WHEN state IN ('queued','pending','not_now') THEN 'failed' ELSE state END,
 completed_at = COALESCE(completed_at, now()),
 error_message = CASE WHEN state IN ('queued','pending','not_now') THEN 'Native companion retired' ELSE error_message END
WHERE purpose IN ('ios:InstallNativeApp', 'ios:NativeAppConfiguration');
`
