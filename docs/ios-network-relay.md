# Vidi iOS Network Relay v1 — authentication-gated draft

**PR #46 remains draft. No real-device profile installation, production deployment,
DNS provisioning or physical-iPad acceptance has occurred.** Base: iDNS v2 PR #45.

## Authentication pending Apple answer — production gate

Apple Developer Support is being asked whether `PayloadCertificateUUID` in an
MDM-installed Relay profile can reference the PKCS#12 identity in Vidi's separate,
manually installed bootstrap profile. This branch assumes neither answer.

- **If YES:** reuse that identity only after physical-iPad confirmation; do not add
  SCEP unnecessarily.
- **If NO:** add a same-profile device-generated identity, probably SCEP. Review
  ephemeral challenges and private-key handling before enabling delivery.
- No persistent bearer credential is generated, accepted or stored. The former
  bearer-profile candidate has been removed. There are no new device secrets in
  Core, `mdm_commands`, NanoMDM, teacher APIs, Blackbox or Operations.
- `dataplane.Authenticator` returns only a canonical authenticated Vidi device UUID.
  The executable selects `UnconfiguredAuthenticator`; test adapters exist only in
  `_test.go`. No environment setting selects a fake or anonymous adapter.
- Core's `relayconfig.DeliveryReady=false`, the registry builder, and command gates
  reject Relay installs before Vidi persistence **and** NanoMDM delivery/retries.
  `/readyz` returns 503 and the production executable does not bind UDP/8443.
  Fleet enable and explicit canary overrides cannot bypass these gates.

Completing authentication requires a reviewed adapter (certificate chain/device
binding, bounded revocation cache, removed-device rejection, rotation), a trusted
profile identity builder, and physical acceptance. The Core install branch stays
blocked until these are connected together. Do not merely flip the constant.
Existing raw NanoMDM command storage must not receive long-lived private keys,
bearer secrets or permanent SCEP challenges. Profile candidates contain no auth
material and are contract-test artifacts, never downloadable/installable profiles.

## H3-only release decision

V1 intentionally uses **HTTP/3 + QUIC + MASQUE**, including TCP CONNECT and
CONNECT-UDP. HTTP/2 fallback is a future compatibility enhancement, **not a release
blocker**. No Rust service is introduced. V1 requires working QUIC/UDP 443;
networks blocking it may not support V1. The accepted operational response is to
disable that canary and remove its Relay profile. H2 should be added if real
school/home network evidence justifies it, using the same auth/policy/activity
interfaces and a maintained transport adapter.

The [Apple schema](https://github.com/apple/device-management/blob/release/mdm/profiles/com.apple.relay.managed.yaml)
permits an H3-only relay URL supporting both TCP and UDP, supports unsupervised iOS
17+, and adds `UIToggleEnabled` / `AllowDNSFailover` in 26. A URI template is allowed.
The builder emits only `HTTP3RelayURL`, no `MatchDomains` or `MatchFQDNs`, and one
Relay entry: whole-device eligible traffic with exclusions, not domain selection.

## Implemented components

| Component | Behavior |
| --- | --- |
| `services/relay/internal/dataplane` | Actual TLS/H3 listener, TCP CONNECT, maintained MASQUE CONNECT-UDP, IPv4/IPv6 destination dialing, cancellation, half-close, idle/lifetime limits, graceful shutdown |
| Authentication | Modular canonical identity interface; unconfigured production adapter and test fakes; production not ready |
| `services/dns/policy` | Shared canonical decision evaluator, priority and SQL; DNS keeps existing loading and iDNS v2 behavior |
| Relay policy snapshot | Background minute refresh in a repeatable-read transaction; immutable bounded snapshots; last known good on failure; allow with explicit degradation when no snapshot/index is usable |
| Accounting | Atomic byte deltas, periodic sampling, minute buckets, bounded nonblocking queue, replay-safe asynchronous SQL ingestion, visible loss counters |
| Core/runtime | Developer fleet setting/exclusions and device overrides; authoritative DeviceInformation; registered desired-profile hashes; ProfileList presence; install planning gated; independent removal |
| Device Detail | EN/TR Relay state and developer controls; teacher read-only; Relay Network Activity, hourly traffic and top destinations; honest empty/gated states |
| Diagnostics | Safe sampled structured events; Blackbox desired/ack/removal/auth/policy transitions; optional Operations log source |
| Alerts v2 | Developer-facing profile/policy incidents and 6h/18h absence, suppressed while authentication is unconfigured; no short-idle alerts |

### Device/profile/runtime semantics

The bootstrap remains MDM + its PKCS#12 + iDNS v2. Relay's stable separate profile
identifier is `com.vidi.ios.relay`; replacement/removal never targets the bootstrap.

Authoritative OS unknown waits; below 17 is unsupported; 17–25 is weaker and
user-disableable; 26+ emits both strict flags false. A DeviceInformation OS upgrade
changes the deterministic per-device SHA-256 revision and derived PayloadUUID.
ProfileList proves presence/version only. Runtime, OS and profile reports feed the
same trusted registry; no teacher/developer arbitrary-profile upload API exists.

`inherit | enabled | disabled` is developer-only. The underlying default contract
is enabled on supported OSes. The migration explicitly initializes fleet rollout
**disabled** so `enabled` selects canaries and `inherit` stays off until fleet
activation. Teacher ownership is checked under the existing request ownership gate.

Mandatory suffix exclusions are `umitylmz.com`, `push.apple.com`, `captive.apple.com`.
Vidi's root covers current/future subdomains. Runtime additions normalize lowercase
ASCII/A-label names, strip a terminal dot, deduplicate and cap at 32/4096 input bytes.
URLs, paths, IP literals, wildcards, single labels and broad apple.com/icloud.com
exclusions are rejected. Runtime endpoint configuration is deliberately restricted
to the audited dedicated hostname/template; changing the host or protocol requires
reviewed deployment/configuration validation, not arbitrary URL injection.

APIs, all behind the existing teacher authentication/ownership middleware:

- `GET/PUT /api/teacher/relay/config` — developer only.
- `GET /api/teacher/devices/{id}/relay` — owner teacher or developer.
- `PUT /api/teacher/devices/{id}/relay` — developer override only.
- `GET /api/teacher/devices/{id}/network-activity` — owner teacher or developer;
  latest 24h, at most 2,000 destination-minute groups, explicit truncation flag.

Reconciliation uses the existing queued-command store and NanoMDM pipeline, with
transactional advisory locks shared by runtime updates and per-device decisions,
and a common Relay install/remove dedup scope. Removal requires fresh ProfileList;
stale installed evidence triggers a new ProfileList. Override writes also request
ProfileList. A bounded worker visits 100 iOS devices/minute; device overrides and
DeviceInformation/ProfileList acknowledgements reconcile immediately. Large fleet
changes can therefore take multiple passes. Queued/not-now commands are not
silently treated as completed.

### Policy and failure behavior

Domain/category SQL uses the same student/teacher ownership joins and developer
priority as DNS. Newest same-priority rule wins. Explicit suffix rules precede
category rules; current `active` rules reflect the existing scheduling/temporary
policy mechanism. Relay does not implement a new policy language.

Snapshots are capped at 50,000 devices/500,000 rules. Refresh/backend failure keeps
last known good policy. No usable snapshot allows forwarding and reports
`fail_open`; unavailable classification preserves explicit decisions and allows
otherwise unevaluable traffic. Direct-IP targets stay IP-only; there is no reverse
DNS or DNS-inferred hostname enforcement. DNS enrichment remains a separate signal.

No CONNECT waits for Core, Admin, PostgreSQL or telemetry. Destination DNS/dialing
is necessary forwarding work with a 10-second budget. Backend/policy failure is
fail-open; **Relay process/host/network outage cannot be made fail-open by this
server** and may break eligible device traffic until profile removal. Control-plane
exclusions are the recovery path and require physical testing.

### Transport and accounting bounds

Pinned `quic-go v0.60.0` and `masque-go v0.4.0` own QUIC, H3 DATA/datagram/capsule
framing. TCP uses the maintained H3 stream API. MASQUE's concrete UDP socket API
is adapted with two loopback UDP sockets per flow so we can count successful
writes and cancel all work. No framing is reimplemented. This adds socket/copy
cost; loopback correctness is tested, production throughput sizing is not claimed.

Limits: 2,048 concurrent flows, 128 per authenticated device, 512 QUIC sessions,
8 KiB request headers, no 0-RTT, 5-minute idle timeout, 24-hour flow lifetime.
QUIC receive windows cap at 256 KiB/stream and 1 MiB/session; UDP sockets request
32 KiB buffers. Container log rotation caps three 10 MiB files.
Private/loopback/link-local/multicast destination ranges are denied in production;
only embedded tests enable private loopback destinations. MASQUE's current UDP
payload limit is 1,500 bytes. The UDP bridge is internal and never public.

Every second we sample byte deltas; every ten seconds we flush minute buckets in
batches of at most 256. 16,384 live buckets, 32 queued batches and bounded tracked
flows prevent unbounded telemetry state. A full queue/map drops metadata without
blocking forwarding. `flow_milliseconds` is cumulative open-flow time, which may
exceed a wall-clock minute with concurrent flows; it is not attention/screen time.
Byte deltas straddling minutes are apportioned over the sample interval, conserving
totals. Long-lived connections contribute repeatedly, with connection count only
at opening. Idle sockets do not renew authenticated-activity evidence.

PostgreSQL receipts and aggregate updates share one transaction. Replaying a UUID
with the same content is a no-op; different content is rejected. Batches older than
24 hours are rejected, receipts retained seven days, aggregates thirty days.
Chunked hourly cleanup has a time budget. Database errors retry a batch three
times, then drop it with counters/events. There is no durable raw-flow spool;
process crashes can lose queued telemetry. This is intentionally observable
best-effort accounting, not a billing ledger.

### Privacy, Network Activity and health

No TLS MITM, fake CA, HTTP body/path/query/cookie/title/message/payload collection.
Only canonical device, destination hostname when authoritative, destination IP,
TCP/UDP, allow/deny/reason, timestamps and byte/flow totals are aggregated. Auth
failures have **no claimed device identity**. Library unstructured stream-error
logs are suppressed; Vidi emits sampled safe diagnostics and unlabelled counters.

Relay activity never unions `dns_logs`. The device page makes Relay the Network
Activity source when actual rows exist; DNS charts remain explicitly supporting
diagnostics. Existing DNS history is retained. DNS absence does not fabricate a
Relay failure: independent DNS/MDM timestamps and 6h/18h windows distinguish likely
offline devices from network investigations. Status says investigation, not proven
transport failure, when only absence is known. Profile presence never means healthy.

The gated Alerts v2 detector uses source timestamps for recovery and absence.
Authentication failures are service-level counters/events until a trusted identity
exists. There is no per-device incident attributed to an unverified header/CN.
Blackbox records low-volume transitions; allowed/blocked flow diagnoses are sampled
service logs. Raw packets/requests are never persisted.

## Deployment prerequisites and topology audit

Existing nginx owns TCP/443 for Panel, MDM and DoH. Its ordinary HTTP reverse-proxy
locations do not provide transparent MASQUE H3 or CONNECT-UDP. **Relay never goes
through those locations.** Only the secret-free `/api/teacher/relay` control route
is added to Core's existing proxy route. Panel/MDM/DNS networking stays intact.

`deploy/relay.compose.yml` is an opt-in standalone contract, not included by release
or production Compose automation. It maps an explicitly selected public IP's
UDP/443 directly to Relay UDP/8443 and exposes monitoring on loopback TCP/18090.
The local audit Compose has monitoring only. Both remain auth-gated.

Before a later reviewed rollout:

1. Resolve Apple's identity answer and implement/verify the adapter and profile
   delivery path. Keep PR draft until that work is complete.
2. Apply Alembic `f8b9c0d1e2f3`; provision a dedicated PostgreSQL role with policy
   SELECT, aggregate/receipt INSERT/UPDATE/DELETE, device-state INSERT/UPDATE and
   Blackbox INSERT/sequence privileges. Database policy is authoritative but never
   on the forwarding path. Include its maximum three connections in pool budgets.
3. Provision `relay.umitylmz.com` A/AAAA records only after an approved deployment.
   Verify UDP/443 reachability and the chosen interface. Existing TCP/443 may stay
   on nginx; do not redirect TCP management/DNS to Relay.
4. Provision a publicly trusted certificate for relay.umitylmz.com, preferably via
   the existing certificate process or DNS-01. Mount `fullchain.pem`/`privkey.pem`
   read-only under `/run/relay-tls`, readable by UID 65532 without broad key access.
   Plan renewal and graceful restart; the server does not intercept destination TLS.
5. Set `RELAY_DATABASE_URL`, `RELAY_PUBLIC_IP`, `RELAY_TLS_DIRECTORY` for the optional
   deployment contract. No device auth credential is supplied by environment.
6. Monitor `/livez` (process), `/readyz` (listener + trusted authentication), and
   `/metrics`: ready, active flows, accepted/denied/auth rejects, bytes, telemetry
   loss, policy degradation, oversized UDP drops. Alert on ready/listener outage
   only after rollout is expected; policy degradation and telemetry loss are
   distinct. Use explicit optional Operations `relay` log capture with the Relay
   Compose file present in the configured invocation; absence from an unactivated
   fleet is not a failed mandatory host service.
7. Leave fleet disabled, enable one device, and run the matrix below. Progress to
   further canaries/fleet only on evidence. A flag alone never opens today's gate.

## Physical iPad acceptance matrix

**Every row is NOT RUN.** Automated loopback tests are not iPad evidence. Record
tester, date, device/OS, network, profile hash, observed behavior and safe diagnostics
for each row, on both a 26+ strict device and an iPadOS 18 weaker device where applicable.

| Group | Required cases | Status |
| --- | --- | --- |
| OS | 26+ toggle hidden/disabled; 18 toggle remains user-controlled | NOT RUN |
| Upgrade | pre-26 → 26 DeviceInformation triggers automatic strict replacement | NOT RUN |
| Networks | school Wi-Fi; home/different Wi-Fi; hotspot; captive portal | NOT RUN |
| Lifecycle | sleep/wake; reboot; prolonged idle; reconnect | NOT RUN |
| Addressing | IPv4; IPv6; authoritative hostname; direct-IP TCP and UDP | NOT RUN |
| Transports | QUIC/HTTP3; long-lived TCP; UDP; UDP 443 blocked → accepted H3-only limitation; disable canary and recover | NOT RUN |
| Accounting | streaming/messaging over 45 minutes produces periodic byte buckets | NOT RUN |
| VPN bypass | WireGuard; Proton VPN; Cloudflare WARP; IKEv2; OpenVPN where available | NOT RUN |
| Other bypass | custom/secure DNS; pre-26 toggle; attempt to remove management | NOT RUN |
| Override | disable one iPadOS 18 device; re-enable; other devices unchanged | NOT RUN |
| Policy | teacher/developer precedence; student scope; current schedules/temporary policy | NOT RUN |
| Outages | policy backend; telemetry/Core/DB; Relay process/host; revocation/identity rotation after adapter selection | NOT RUN |
| Broken Relay recovery | APNs delivery; MDM work; Vidi root/subdomains reachable directly | NOT RUN |
| Broken Relay removal | receive RemoveProfile/reconciliation; captive detection works sufficiently to recover | NOT RUN |

Unsupervised Device Enrollment cannot make MDM unremovable. iOS 17–25 cannot hide
the user Relay toggle. Eligible traffic coverage, interactions with VPNs, direct-IP
handling, exclusion recovery and custom DNS must be measured; none is claimed
bypass-proof or physically accepted by this branch.

## Exact rollback/removal path

No device has been installed by this branch. Stopping a local monitor is safe.
After eventual approved activation:

1. Set the affected device override to `disabled` through Device Detail or the
   developer PUT endpoint. Keep the service running for other devices. Fleet
   `fleet_enabled=false` disables **inherit** devices; explicitly enabled canaries
   must also be disabled individually.
2. Core reconciles only `RemoveProfile(Identifier=com.vidi.ios.relay)`, deduplicated
   with pending Relay work. If ProfileList is stale it requests fresh inventory.
   The stable direct exclusions let APNs/MDM deliver recovery while Relay is broken.
3. Verify the RemoveProfile acknowledgement **and** subsequent fresh ProfileList
   absence. Offline devices remain pending. Never remove/reinstall the bootstrap.
4. Once all intended profiles are absent, revoke their selected Relay identities
   according to the future adapter's reviewed lifecycle. Drain/stop the service
   only when outstanding devices have a verified recovery path.
5. Application rollback should leave additive tables in place while devices are
   being removed. Alembic downgrade drops Relay aggregate/receipt/state tables and
   its settings and Relay Blackbox events; it does not touch iDNS/device enrollment.
   Back up aggregate data if retention is needed. No downgrade runs automatically.

Future identity delivery must also fence/cancel superseded queued installs before
activation. Today every install is rejected before either command store, so no
secret-bearing queued Relay install can survive a rollback.

## Verification

See [verification record](ios-network-relay-verification.md) for executed checks,
limits and remaining physical/authentication acceptance. Automated loopback tests
are not evidence of Apple identity delivery or unsupervised bypass resistance.
