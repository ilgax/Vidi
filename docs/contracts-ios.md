# iOS contracts

Stable identifiers are retained for code and regression-test references. Feature guides provide operational detail.

## Network Relay v1 (dedicated identity, always-running dataplane)

Relay is a separate trusted managed profile, `com.vidi.ios.relay`. Its dedicated
PKCS#12 client identity and Relay payload share the same profile. Bootstrap MDM,
bootstrap identity and iDNS v2 stay unchanged. iOS 17–25 is weaker/user-disableable;
26+ emits strict keys. Unknown OS waits for DeviceInformation.

H3 TCP CONNECT and MASQUE CONNECT-UDP use maintained Go libraries. H2 is deferred.
UDP/443 must work. Policy shares DNS's canonical evaluator; Network Activity uses
Relay aggregates without adding DNS queries. No TLS/content inspection occurs.

Core and NanoMDM retain encrypted pending Relay commands and scrub terminal bodies.
The Relay service is part of the normal production deployment and always runs its
real H3/QUIC listener. Only two operator policy controls decide which devices use
it: the global `ios_relay.fleet_enabled` runtime and each device's
`runtime_override` (`inherit | enabled | disabled`). Infrastructure readiness is
reported separately and never acts as a rollout switch or rewrites desired state.
No physical-iPad acceptance has been run. See the [identity, storage, lifecycle and
rollback contract](ios-network-relay.md).

## Existing iOS contracts

V2: NanoMDM receives expanded secrets; webhook verification accepts upstream Base64 HMAC.

V3: NanoMDM proxy certificate header uses URL-escaped PEM.

V4: Production proxy names and certificate paths match the configured PANEL_DOMAIN and MDM_DOMAIN.

V8: Generated mobileconfig XML escapes user-controlled text.

V18: NanoMDM state lives in a separate initialized PostgreSQL database.

V22: Every in-cluster NanoMDM client resolves the Compose service name `mdm`.

V24: Snapshot includes one validated PostgreSQL 16 physical base backup of the complete app + NanoMDM cluster, its backup manifest, checksums, and recovery config.

V43: NanoMDM webhooks return non-2xx when event processing fails so upstream retries the event.

V47: `/api/mdm/devportal/auth` proxies to Core.

V54: NanoMDM connects with a dedicated PostgreSQL role limited to its own database.

V55: NanoMDM initialization verifies the installed schema version and fails closed on unsupported mismatch.

V63: NanoMDM health verifies an authenticated API/storage operation, not only a listening TCP socket.

V64: NanoMDM image builds checkout an immutable audited commit SHA.

V66: Core reads NanoMDM webhook enrollment IDs from the nested event envelope and reads identity certificates through a dedicated read-only NanoMDM database role.

V221: NanoMDM database initialization independently waits up to 120 seconds for PostgreSQL readiness, then fails closed with a credential-free diagnostic instead of racing a recreated healthy dependency.

V223: Fresh DNS activity clears derived silent status and supplies actual recovery evidence for DNS absence incidents after the stability window. Failed iOS MDM lock construction, transport or enqueue remains pending reconciliation rather than success.

V227: Core correlates every handled NanoMDM webhook from its check-in/acknowledgement identity fields, including nested `ids.id` and UDID, and routes an acknowledgement with a command UUID or raw command report through command-result processing; missing identity/report data returns non-2xx without false success.

V228: Tracked iOS lock/profile enqueue deduplicates within `(device_id, purpose, profile_identifier)` under one transaction-scoped advisory lock, so concurrent requests cannot create or send duplicate pending commands.

V231: Core dispatches every acknowledged command result from the persisted `mdm_commands.request_type`; response plists need not contain `RequestType`, and a response value cannot redirect follow-up handling.

V232: An acknowledged `ProfileList` result must contain the top-level `ProfileList` array and Apple `PayloadIdentifier`, `PayloadDisplayName`, `PayloadUUID`, and `PayloadVersion` fields; missing or malformed `ProfileList` fails closed without clearing inventory or claiming an empty list.

V233: A command row is durably `pending` before NanoMDM enqueue; enqueue failure may transition only `pending` to `failed`, acknowledgement may win that race, and terminal `acknowledged`/`failed` rows cannot be overwritten by late updates.

V234: Apple `BatteryLevel` is persisted only as a finite fraction in `[0,1]`; `-1`, null, absent, and legacy integer-percent values are unknown, while the dashboard displays valid fractions as percentages.

V235: Apple `PayloadVersion` is observed metadata only; Vidi reconciliation compares a separate desired revision and treats missing/stale observations conservatively.

V237: A command result must match the tracked command's opaque NanoMDM enrollment identity, preferring pinned `ids.id` and rejecting missing or conflicting identity before any state or inventory mutation.

V241: NanoMDM v0.9.0 remains pinned and its management contract is verified as PUT raw-plist enqueue, Base64 raw webhook payload, nested `ids.id`/enrollment identity, APNs push behavior, and `NotNow` retry semantics; no POST enqueue fallback exists.

V251: The supported client policy remains iOS/iPadOS 16+. DNS v2 has no PayloadCertificateUUID dependency; MDM retains the PKCS#12 identity. Legacy DNS mTLS remains supported during migration. New v2 enrollments use dedicated-host HTTPS URL credentials and captive-aware Connect, without ServerAddresses.

V262: iOS DeviceInformation resolves `appleHardwareModels` from Apple `ProductName`; known mappings win, unknown non-generic ProductName is preserved, useful ModelName/generic fallbacks are ordered deterministically, and retail `Model` is last resort only.

V263: iOS bootstrap suppresses a missing DeviceInformation/ProfileList report only when the durable inventory exists or a queued, pending, or `NotNow` command is in flight; acknowledged and failed commands do not suppress retry.

V264: An mdm.Connect acknowledge event is a command result only when CommandUUID is non-empty after trimming; Idle/raw-only events remain heartbeat check-ins without command lookup.

V266: NanoMDM webhook source/proxy IP is never persisted as device `last_ip` or used for IP intelligence; canonical iOS network identity remains supplied by authenticated DoH check-ins.

V280: iOS generated enrollment/public links use the canonical Vidi origin (`VIDI_DOMAIN`) regardless of which frontend hostname served the dashboard. The NanoMDM URL embedded in MDM payloads continues to use `MDM_SERVER_URL`/`MDM_DOMAIN`, DNS v2 keeps `DNS_PUBLIC_URL`, and diagnostic/fix-issue public bases default to the canonical Vidi origin. This supersedes V4's single-`PANEL_DOMAIN` production naming while preserving the shared certificate SAN coverage for every hostname served by the listener.
