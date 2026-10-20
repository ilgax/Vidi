# iOS Network Relay

**Physical-iPad acceptance is partial.** On 2026-10-01 one iPadOS 26+ iPad in
production installed the Relay profile hands-free, sent traffic through Relay,
kept MDM management working and removed the profile when disabled (see
[Recorded results](#recorded-results)). Everything else in the acceptance matrix
is still NOT RUN. Production Relay infrastructure is provisioned (public
`relay.vidi.ilgax.dev` -> the dedicated listener address, dedicated issuer CA and
storage keyring, dataplane trust CA, least-privilege DB role/grants and a
dedicated Let's Encrypt certificate), and Relay is part of the normal production
deployment. Base: iDNS v2 PR #45.

## Final v1 authentication: dedicated same-profile PKCS#12

Relay uses a dedicated per-device P-256 client identity, issued by a dedicated
Relay issuing CA. The CA may be an isolated issuing intermediate; only its public
certificate is trusted by Relay. Its key is mounted only into Core and encrypted
backup recovery. It is never the bootstrap MDM issuer/keypair. The issuing CA
subject must be `CN=Vidi Relay Issuing CA`. No ACME client identity, SCEP, bearer
credential, bootstrap identity reuse, or cross-profile reference is involved.

The managed profile contains exactly the Relay PKCS#12 and Relay payload.
`Relays[0].PayloadCertificateUUID` references the PKCS#12 UUID in that same profile.
The outer identifier remains `com.vidi.ios.relay`. The bootstrap is unchanged.
The archive contains one client certificate and its private key, no CA trust
payload. macOS-only `AllowAllAppsAccess` / `KeyIsExtractable` keys are omitted, per
[Apple’s PKCS#12 schema](https://github.com/apple/device-management/blob/release/mdm/profiles/com.apple.security.pkcs12.yaml).
Certificates have digital-signature usage and **only client-auth EKU**, a Relay
namespace CN, and a URI SAN binding canonical device UUID, enrollment generation,
and identity UUID. The CN is deliberately not a UUID accepted by Core MDM enrollment. NanoMDM
also rejects the Relay CN/URI namespace before certificate verification or
enrollment association, including when its CA verifier would trust the chain.
Other services do not trust or register this identity. No API accepts it as an
API/dashboard/DNS credential.

Core locks the device/enrollment transaction before generating an identity. The
same revision reuses the exact encrypted archive across retries. Default validity
is 30 days, renewed with 7 days remaining. Developer runtime JSON accepts
`certificate_days` (7–90) and `renew_before_days` (1–14, strictly below validity).
Zero/unset uses defaults. Changed lifetime applies to subsequent issuance; changing
exclusions or OS revision reuses the active identity. Renewal changes the fingerprint
and desired hash. On renewal the existing certificate stays authorized until the
replacement InstallProfile is acknowledged. The acknowledgement atomically activates
the new fingerprint; the old certificate stops authorizing after snapshot refresh.
Only old public authorization metadata is retained during this transition, not its
private archive. Newly installed credentials may wait one refresh interval after
ACK before connecting; the direct management path remains available.

Relay verifies the client chain and strict binding, then looks up its SHA-256
fingerprint in the current authorization snapshot. Refresh reads active enrolled
iOS devices, authoritative supported OS, runtime enablement, current generation
and active identity. It refreshes every 15 seconds; an unavailable backend retains
that authorization for **at most 24 hours** (readiness turns red after two minutes). New CONNECTs and established flows
(rechecked at most five seconds later) stop authorizing after revocation/staleness.
TLS session tickets and 0-RTT are disabled. Repeated ordinary authenticated
connections are allowed. No client header, URL claim or CN alone establishes identity.

**Authentication fails closed.** This bounded revocation guarantee is separate
from policy failure: policy still retains last known good or allows when absent.
Listener health/readiness reflects authorization availability; policy and telemetry
workers never authorize an unauthenticated connection.

### Sensitive Core and NanoMDM command storage

`ios_relay_identities` stores public certificate metadata and AES-256-GCM encrypted
archive/password material. A dedicated versioned `RELAY_STORAGE_KEYRING_FILE`
contains `{"active":"v1","keys":{"v1":"<base64 32 random bytes>"}}`. Never reuse
DNS, compliance, backup, or other key material. Encryption authenticates purpose,
device, generation and identity. Missing retained versions fail safely; they do not
cause an unrelated replacement identity. Existing material is lazily rewrapped
under the active version without changing certificate or profile revision.

Core wraps the generated Apple InstallProfile in an authenticated encrypted XML
envelope bound to command UUID, enrollment ID and desired hash. **Both Core's
`mdm_commands.plist` and NanoMDM's `commands.command` contain ciphertext only while
pending.** Core's durable outbox checks NanoMDM metadata before retrying the same
UUID, preserving ambiguous HTTP outcomes and NotNow. A stale/disabled installation
is canceled before a removal is queued. No arbitrary profile upload API was added.

The pinned NanoMDM v0.9.0 patch covers its PostgreSQL queue adapter, a
sensitive-command dump guard and the Relay-only certificate rejection boundary. It validates/decrypts the envelope in memory only
for enqueue validation and actual device delivery. It refuses plaintext Relay
profiles. Its terminal-result trigger replaces only marked Relay command bodies
with a nonsecret tombstone; command UUID, queue/result correlation and outcomes
remain. NotNow retains the ciphertext. A restricted metadata view lets Core recover
lost ACK webhooks without reading command/result bodies. A security-definer function
can cancel only marked Relay installs; it cannot modify app-compliance or other
commands. Core's terminal-state trigger erases its encrypted body on ACK/failure.
Follow-up ProfileList must be newer than the ACK before presence is trusted.

The active encrypted identity is retained to regenerate a missing profile; hard
device deletion cascades it, and a new enrollment generation immediately invalidates
it. Certificate replacement overwrites the previous recoverable material. Database
backups contain ciphertext and may retain historical ciphertext until backup
retention expires. Retained key versions must cover live identities, pending
commands, and backups that must remain restorable. **Deleting one live row cannot
retroactively erase old encrypted backups.**

No API/export/Blackbox path selects the encrypted archive or private material.
Blackbox exposes command metadata only. Operations inventories paths/presence,
never reads these files. The optional control-plane overlay includes CA/keyring
files in the existing encrypted recovery backup; incomplete configured sets fail
backup creation. These files must not enter ordinary developer exports, logs,
container environment values, source control, crash dumps or plaintext support
bundles. Restore them privately before recovering encrypted pending commands.

## H3-only release decision

V1 intentionally uses **HTTP/3 + QUIC + MASQUE**, including TCP CONNECT and
CONNECT-UDP. HTTP/2 fallback is a future compatibility enhancement, **not a release
blocker**. No Rust service is introduced. V1 requires working QUIC/UDP 443;
networks blocking it may not support V1. The accepted operational response is to
disable that device override and remove its Relay profile. H2 should be added if real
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
| Authentication | Dedicated Relay mTLS; strict binding and bounded active-enrollment authorization; fleet disabled by default |
| `services/dns/policy` | Shared canonical decision evaluator, priority and SQL; DNS keeps existing loading and iDNS v2 behavior |
| Relay policy snapshot | Background minute refresh in a repeatable-read transaction; immutable bounded snapshots; last known good on failure; allow with explicit degradation when no snapshot/index is usable |
| Accounting | Atomic byte deltas, periodic sampling, minute buckets, bounded nonblocking queue, replay-safe asynchronous SQL ingestion, visible loss counters |
| Core/runtime | Developer fleet setting/exclusions and device overrides; authoritative DeviceInformation; registered desired-profile hashes; ProfileList presence; encrypted install/replace/remove; OS/identity revisions; independent removal |
| Device Detail | Operations (developer-only) device page: EN/TR Relay state and controls, Refresh, Relay Network Activity, hourly traffic and top destinations; honest empty/infrastructure states |
| Teacher views | No Relay panel. Activity (network summary and feed) includes Relay traffic for the teacher's own students; device protection status shows one `network` check derived from Relay health |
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
is enabled on supported OSes. The migration explicitly initializes the global
Relay runtime **disabled** so explicitly enabled devices are selected while
`inherit` stays off until global activation. Teacher ownership is checked under
the existing request ownership gate.

Mandatory suffix exclusions are `umitylmz.com`, `vidi.ilgax.dev`,
`push.apple.com`, `captive.apple.com`. Both Vidi roots cover current/future
subdomains: `umitylmz.com` still contains the personalized panel, MDM and DNS
services, and `vidi.ilgax.dev` contains canonical Vidi infrastructure,
Operations and the Relay itself, so management/recovery paths never recursively
depend on a healthy Relay. Runtime additions normalize lowercase ASCII/A-label
names, strip a terminal dot, deduplicate and cap at 32/4096 input bytes.
URLs, paths, IP literals, wildcards, single labels and broad apple.com/icloud.com
exclusions are rejected. Runtime endpoint configuration is deliberately restricted
to the audited dedicated hostname/template; changing the host or protocol requires
reviewed deployment/configuration validation, not arbitrary URL injection.

APIs, all behind the existing teacher authentication/ownership middleware. The
Relay-specific endpoints are developer-only (`relayDeviceAccess`); teachers get
Relay data only through the projections below:

- `GET/PUT /api/teacher/relay/config` — developer only.
- `GET /api/teacher/devices/{id}/relay` — developer only.
- `PUT /api/teacher/devices/{id}/relay` — developer override only.
- `GET /api/teacher/devices/{id}/network-activity` — developer only;
  latest 24h, at most 2,000 destination-minute groups, explicit truncation flag.

Teacher-visible projections:

- `GET /api/teacher/devices/{id}/protection` — owner teacher; a single `network`
  check (`active`, `checking`, `needs_attention`, `unavailable`) derived from
  Relay health and profile state, omitted when Relay is intentionally disabled.
  No hostnames, counters or failure reasons.
- Admin `GET /teacher/activity/network-summary` and the Activity feed — Relay
  traffic totals, top destinations and feed rows, limited to the teacher's
  students by the existing activity scope.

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

### Automatic removal when Relay is unusable

Core probes Relay's `/servingz` every 30 seconds (listener up, authorization
usable from a fresh or retained snapshot, public names resolvable). After 10
minutes of continuous failure it sets `system_settings["ios_relay_guard"]`
to suspended, which resolves every device as disabled, so the reconciler
removes `com.vidi.ios.relay` from all iPads; DNS filtering stays on. After
10 continuous healthy minutes it clears the flag and profiles are reinstalled
with the existing identity. The `relay_auto_suspended` developer incident
tracks the state. Removal is delivered over the direct management exclusions,
so it requires this server's MDM: a whole-host outage cannot trigger it.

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

While Relay carries traffic it resolves website names, so the iPad sends few
lookups to Vidi DNS. Core (`relay_dns_activity.go`) therefore copies each Relay
hostname into `dns_logs` and the live feed, at most once per device and site per
5 minutes and skipped when DNS already logged it, so teachers' DNS activity,
top sites and charts include Relay iPads. Category blocks carry no categories
from Relay and show as "other". The copy never updates `last_dns_at` or IP
telemetry, so the DNS evidence below stays DNS-only. The device page makes Relay the Network
Activity source when actual rows exist; DNS charts remain explicitly supporting
diagnostics. Existing DNS history is retained. DNS absence does not fabricate a
Relay failure: independent DNS/MDM timestamps and 6h/18h windows distinguish likely
offline devices from network investigations. Status says investigation, not proven
transport failure, when only absence is known. Profile presence never means healthy.

The Alerts v2 detector uses source timestamps for recovery and absence.
Authentication failures are service-level counters/events until a trusted identity
exists. There is no per-device incident attributed to an unverified header/CN.
Blackbox records low-volume transitions; allowed/blocked flow diagnoses are sampled
service logs. Raw packets/requests are never persisted.

## Production deployment and topology

Existing nginx owns TCP/443 for Panel, MDM and DoH. Its ordinary HTTP reverse-proxy
locations do not provide transparent MASQUE H3 or CONNECT-UDP. **Relay never goes
through those locations.** Only the secret-free `/api/teacher/relay` control route
is added to Core's existing proxy route. Panel/MDM/DNS networking stays intact.

The public `relay.vidi.ilgax.dev` DNS record must be DNS-only/direct to the Relay
listener address; do not treat ordinary Cloudflare HTTP proxying or a Vidi nginx
location as the Relay transport. The Relay listener's server certificate must
contain the `relay.vidi.ilgax.dev` SAN.

Relay is the `relay` service of the base `docker-compose.yml`, started by
`deploy/production/deploy.sh` on every release (config validation, pull, health
gate and rollback included) after the rest of the stack is healthy. It maps the
selected public IP's UDP/443 directly to Relay UDP/8443, exposes monitoring on
loopback TCP/18090 and joins only the `data` network. There is no opt-in
Compose profile and no separate dataplane switch: the real H3/QUIC dataplane
always starts. Its container hardening is unchanged (non-root
65532, read-only root, capability drop, resource limits, health check).

Required Relay infrastructure configuration. The base Compose file keeps inert
fallbacks (empty DB URL, loopback listener, empty named volumes) so development,
CI and backup tooling can parse it; `deploy.sh` refuses those fallbacks before
pulling or stopping anything, naming each missing variable. They are
configuration, not rollout state:

- `RELAY_DATABASE_URL` — dedicated least-privilege Relay DB connection.
- `RELAY_PUBLIC_IP` — dedicated public listener address.
- `RELAY_TLS_DIRECTORY` — `relay.vidi.ilgax.dev` fullchain/privkey.
- `RELAY_AUTH_DIRECTORY` — public Relay CA trust (`ca.pem`).
- `RELAY_ISSUER_DIRECTORY` / `RELAY_STORAGE_DIRECTORY` — issuing CA and versioned
  storage keyring mounts for encrypted identity/command delivery.

Provisioning (all prerequisites, none of them a rollout gate):

1. Apply Alembic through `a2b3c4d5e6f7` (which includes the canonical Relay
   endpoint rewrite for already-migrated rows), Core's additive command migration,
   and the pinned patched NanoMDM image plus `mdm-init` Relay storage hook. Never
   use an unpatched NanoMDM image with encrypted commands. The reader gets only
   `vidi_relay_queue` and the narrowly scoped `vidi_cancel_relay_command`
   capability, not command-body access.
2. Provision a dedicated Relay issuing CA with client certificate signing usage
   and subject `CN=Vidi Relay Issuing CA`, separate from bootstrap identity keys.
   Provision a random 32-byte dedicated storage key and versioned JSON keyring.
   Protect both at owner/group read-only permissions appropriate to Core UID 65534
   and NanoMDM UID 65534; no world-readable private keys. The base
   `docker-compose.yml` mounts `RELAY_ISSUER_DIRECTORY` / `RELAY_STORAGE_DIRECTORY`
   into Core/NanoMDM through the base Compose wiring; no separate overlay is
   required or shipped. Only the public CA goes in `RELAY_AUTH_DIRECTORY`; no
   service regenerates or replaces provisioned material.
3. Provision a least-privilege Relay DB role: canonical policy SELECT, **public
   authorization columns only** on `ios_relay_identities`, inventory/runtime/device
   SELECT, aggregate/receipt writes, Relay status writes, safe Blackbox INSERT. Do
   not grant identity ciphertext SELECT. Use the reviewed column grants in
   `deploy/relay-grants.sql`, after creating a non-inheriting login role. Allow at
   most four connections: three existing workers plus one auth refresh.
4. Provision `relay.vidi.ilgax.dev` A/AAAA as DNS-only/direct to the Relay
   listener address and direct UDP/443 only in a separately approved deployment.
   Do not route it through ordinary Cloudflare HTTP proxying or any normal Vidi
   nginx HTTP location: the Relay transport is direct QUIC/H3 on UDP/443, never an
   HTTP reverse-proxy location. Keep nginx's TCP/443 management/DNS paths. Mount a
   public server certificate (`fullchain.pem`, `privkey.pem`) whose SAN contains
   `relay.vidi.ilgax.dev`, read-only under `/run/relay-tls`; UID 65532 must read
   it. Configure renewal plus graceful restart.
5. Verify encrypted backup recovery includes Relay CA/keyring. Deployment starts
   the Relay service and requires `/readyz` 200 with current authorization
   snapshots. Empty active-device snapshots are valid. No device private
   key/keyring is mounted in the Relay service.
6. Monitor `/livez`, `/readyz`, active/accepted/denied/auth-rejected flows,
   telemetry loss, policy degradation and UDP drops. Treat listener outage, auth
   freshness expiry, policy fail-open and telemetry loss as different incidents.
   Capture Operations `relay` logs through the normal production project. No
   minute-scale device-absence alerts; retain the 6h/18h evidence philosophy.
   `/upstreamz` (and `vidi_relay_upstream_dns_ok`) reports whether Relay can
   still resolve public hostnames, probed every 30 seconds; it is not part of
   readiness because a restart cannot fix the resolver. External uptime
   monitoring should use `https://<panel>/api/health/students`, which fails
   when the database, Relay readiness, Relay name resolution or DNS filtering
   is down.
7. Raise the host's UDP buffer limits. One UDP socket carries every iPad's
   QUIC connection and quic-go wants about 7 MiB of buffer; the kernel default
   (about 208 KiB) drops packets under load, which slows every connected iPad.
   The container can't raise this itself (`net.core.*_max` is host-wide):

   ```sh
   printf 'net.core.rmem_max=7500000\nnet.core.wmem_max=7500000\n' | sudo tee /etc/sysctl.d/90-vidi-relay-udp.conf
   sudo sysctl --system
   ```

   Then recreate `relay`. `vidi_relay_udp_receive_buffer_bytes` on `/metrics`
   should read at least 7340032, and the `relay.udp_buffers_small` log line
   should be gone. `vidi_relay_capacity_rejected_total` counts flows refused
   because a device (256) or the server (4096) hit its flow limit.

Deployment accepts the Relay container only when its healthcheck passes both
`/livez` and `/readyz`; an empty authorized-device snapshot is valid and Relay
stays ready while `fleet_enabled=false`. Relay uses a fixed 4-connection budget on
its dedicated least-privilege role (3 workers + 1 authorization refresh), which is
included in the documented 41-connection application budget.

Certificate renewal is lineage-aware: the Certbot deploy hook routes the
`relay.vidi.ilgax.dev` lineage to `deploy/sync-relay-certificates.sh`, which
accepts Certbot's live-directory symlinks only when they resolve inside the Relay
lineage, validates SAN/keypair, writes a new versioned generation under
`/etc/vidi/relay/tls/generations/` (`65532:65532`, mode `0440`) and switches the
`current` pointer with one atomic rename so a certificate and key can never come
from different generations. It then force-recreates only Relay and requires
`/readyz`, restoring the previous pointer if readiness fails. The proxy helper
never writes Relay TLS and the Relay helper never touches `proxy_tls`,
`cert-init` or Nginx. A host `/etc/passwd` entry for UID 65532 is not required;
numeric ownership is the contract. Normal deployment installs/refreshes and
verifies the `/etc/letsencrypt/renewal-hooks/*/vidi-proxy` wrappers, so a release
upgrade needs no manual hook recopy.

## Policy and reconciliation lifecycle

Relay has exactly two operator policy controls:

- `system_settings["ios_relay"].fleet_enabled` — global runtime.
- `ios_relay_devices.runtime_override` — `inherit | enabled | disabled`.

Effective desired state:

| Global | Override | Desired |
| --- | --- | --- |
| false | inherit | disabled |
| false | enabled | enabled |
| true | inherit | enabled |
| true | disabled | disabled |

Infrastructure readiness is independent and never a third rollout switch. When
effective desired state is enabled, Core automatically issues/reuses the encrypted
identity and converges the managed `com.vidi.ios.relay` profile (install when
missing, replace safely when outdated, no-op when current, request fresh
ProfileList when inventory is stale). A missing keyring or issuing identity
reports `storage_key_unavailable` / `issuing_identity_unavailable` health and
blocks unsafe installs, but never rewrites desired state to disabled. Restoring
infrastructure converges the same device with no toggle change. The Relay service
already runs; flipping policy needs no Core restart or redeploy.

Relay's reconciler owns Relay lifecycle. The Profile Repair rollout is a generic
profile-integrity feature and never decides whether Relay may satisfy its own
desired state. Manual "Repair now" may use the same reconciler but is not required
before automatic convergence.

The always-running dataplane authorizes only current effective-enabled devices.
An empty authorization snapshot is valid, so running Relay does not enable it for
every iPad. Explicitly disabled or stale/rotated/removed identities are rejected.

### Storage keyring rotation and recovery

Add a new random version to Core/NanoMDM's dedicated keyring while retaining all
old versions, then set `active` to the new version atomically. Existing encrypted
identity records lazily rewrap under the new key on reconciliation without issuing
new certificates. Pending envelopes still use their retained version. Restart
services only where mounts/secret delivery require it. Keep old versions while
pending commands or retained backups need them. Missing versions produce static
storage/decryption failures and block the affected delivery; they never leak input.

Backups use the existing encrypted backup/recovery mechanism. Keep storage keys
and issuing key in encrypted recovery, never developer support exports. Restore
keyring versions before resuming Core/NanoMDM; otherwise remove Relay via the
management escape path and deliberately issue replacements after safe recovery.
The identity table is cascade-deleted with devices. Before migration downgrade,
remove managed Relay profiles and drain/cancel Relay work; downgrade erases identity
material and scrubs Relay installs, never the bootstrap/iDNS state. Keep the patched
NanoMDM storage adapter until encrypted pending commands have been canceled/drained.

## Physical iPad acceptance matrix

Automated loopback tests are not iPad evidence. Record tester, date, device/OS,
network, profile hash, observed behavior and safe diagnostics for each row, on both
a 26+ strict device and an iPadOS 18 weaker device where applicable.

### Recorded results

**2026-10-01**: one production iPad, iPadOS 26+ (strict mode). Checked remotely
from the dashboard and the production host, without hands on the device.

| Check | Result | Evidence |
| --- | --- | --- |
| Install | PASS | Device override set to Enabled. The profile went from "Profile command pending" to "Profile present and current" with no interaction on the iPad. |
| Traffic through Relay | PASS | Network Activity showed authenticated traffic to Apple, iCloud and WhatsApp hostnames and to direct IPv4 destinations. `/metrics`: `ready 1`, `authorized_devices 1`, `accepted_total 57`, `denied_total 0`, `auth_rejected_total 0`, `policy_degraded 0`, `telemetry_dropped_total 0`, `udp_dropped_total 0`. |
| Management with Relay active | PASS | Refresh iOS Status and Refresh Installed Apps completed. |
| Disable and removal | PASS | Device override set to Disabled; the profile was removed. |

Not yet checked on a device: UDP and QUIC flows specifically, blocking through
Relay, the user toggle, other networks, sleep/reboot, outages, VPN bypass and
the iPadOS 17–25 (weaker) mode.

### Minimum merge-readiness check — partial (see Recorded results)

On one physical iPadOS 26+ device: install; inspect the separate Relay identity and
Relay payload; confirm correct client certificate; exercise H3 TCP and CONNECT-UDP;
verify canonical allow/block and Network Activity; verify iDNS v2 still works;
verify direct `umitylmz.com` and `vidi.ilgax.dev` management recovery; disable that device; observe
RemoveProfile; verify ordinary networking returns. Record all twelve steps before
changing this PR from draft.

### Full acceptance matrix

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
| Override | disable one iPadOS 18 device; re-enable; other devices unchanged | NOT RUN (disable and removal passed on an iPadOS 26+ device) |
| Policy | teacher/developer precedence; student scope; current schedules/temporary policy | NOT RUN |
| Outages | policy backend; telemetry/Core/DB; Relay process/host; revocation/identity rotation | NOT RUN |
| Broken Relay recovery | APNs delivery; MDM work; Vidi root/subdomains reachable directly | NOT RUN |
| Broken Relay removal | receive RemoveProfile/reconciliation; captive detection works sufficiently to recover | NOT RUN |

Unsupervised Device Enrollment cannot make MDM unremovable. iOS 17–25 cannot hide
the user Relay toggle. Eligible traffic coverage, interactions with VPNs, direct-IP
handling, exclusion recovery and custom DNS must be measured; none is claimed
bypass-proof or physically accepted by this branch.

## Exact rollback/removal path

Relay has been installed on, and removed from, a production iPad (see Recorded
results). To remove it:

1. Set the affected device override to `disabled` through Device Detail or the
   developer PUT endpoint. This is the immediate per-device recovery path. Keep
   the service running for other devices. Fleet `fleet_enabled=false` disables
   **inherit** devices; explicitly enabled devices remain enabled and must be
   disabled individually.
2. Core cancels superseded encrypted Relay installs, then reconciles only
   `RemoveProfile(Identifier=com.vidi.ios.relay)`, with pending-command dedup. If
   ProfileList is stale it requests fresh inventory. The stable direct exclusions
   let APNs/MDM deliver recovery while Relay is broken.
3. Verify the RemoveProfile acknowledgement **and** subsequent fresh ProfileList
   absence. Offline devices remain pending. Never remove/reinstall the bootstrap.
4. Runtime disablement already revokes certificate authorization within the bounded
   refresh window. Once all intended profiles are absent, drain/stop the service
   only when outstanding devices have a verified recovery path.
5. Application rollback should leave additive tables in place while devices are
   being removed. Alembic downgrade drops Relay aggregate/receipt/state tables and
   its settings and Relay Blackbox events; it does not touch iDNS/device enrollment.
   Back up aggregate data if retention is needed. No downgrade runs automatically.

To stop further installs while retaining removal and command cancellation, either
disable devices individually or set `fleet_enabled=false` for inherit devices.
There is no separate delivery/listener boolean to flip. Do not remove the keyring
or patched NanoMDM adapter while ciphertext still needs retry/delivery. Never
remove/reinstall the bootstrap profile.

## Verification

Automated loopback tests are not evidence of Apple identity delivery or
unsupervised bypass resistance; use the physical acceptance matrix above.

## Profile integrity and repair rollout

[Profile integrity](ios-profile-integrity.md) consumes Relay's desired identity.
Relay desired-state reconciliation owns Relay install/repair/removal and does not
depend on the Profile Repair rollout. NanoMDM revalidates each pending sealed
Relay install against the current desired hash before handoff. An install ACK is
not recovery: a subsequent matching ProfileList is required. Existing explicit
Relay disable/removal remains lifecycle reconciliation. Relay telemetry continues
to own transport health independently of manifest presence. The Profile Repair
rollout remains a separate generic feature for profile integrity and future
managed profiles; it neither gates nor enables Relay.
