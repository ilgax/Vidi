# Vidi iOS Network Relay: blocked groundwork

**Status: incomplete; rollout disabled in code. Do not install candidate profiles
on students' devices. No production DNS, certificate, networking or deployment
changes are included.** Based on master `3bdab59` (iDNS v2, PR #45).

This change follows the requested stop condition for an incomplete TCP/UDP Relay
stack. It is not the full Network Activity feature. Passing these tests does not
authorize changing the delivery gate. The remaining work below is mandatory.

## Implemented boundaries

| Area | This branch |
| --- | --- |
| Apple schema | In-memory candidate builder; separate `com.vidi.ios.relay` profile |
| OS behavior | Candidate modes: unknown waits; below 17 unsupported; 17–25 weaker; 26+ strict |
| Overrides | Validated `inherit / enabled / disabled` **contract only**, no runtime API or DB persistence |
| Exclusions | Three mandatory suffixes plus normalized/deduplicated developer-config candidate list; max 32 additions / 4096 input bytes |
| Desired configuration | Secret-free deterministic SHA-256 fingerprint and derived PayloadUUID; pure ProfileList install/replace/remove planning |
| Registry | Candidate planner is **not wired** into the production DesiredProfile registry or OS-update callbacks |
| Sensitive commands | Relay InstallProfile rejected before Vidi persistence and NanoMDM enqueue, including raw retries; RemoveProfile remains allowed |
| Service | `services/relay` is a readiness monitor and protocol audit harness, **not a forwarding dataplane** |
| Protocol tests | Pinned-library HTTP/3 UDP loopback echo; executable HTTP/2 ResponseWriter incompatibility contract |
| Operations | Static secret-free `relay.rollout_blocked` and monitor-failure events; `/livez`, `/readyz`, readiness metric |
| Deployment | Standalone loopback-only local monitor Compose file; no production service/image release |
| Bootstrap / iDNS v2 | No changes to the combined enrollment profile, MDM identity or DNS behavior |
| Authentication / policy / aggregation / UI | Not implemented; required completion contracts below |

## Exact blockers and sources

### 1. HTTP/2 UDP fallback is missing in the audited maintained Go stack

Apple's [Relay schema](https://github.com/apple/device-management/blob/release/mdm/profiles/com.apple.relay.managed.yaml)
supports unsupervised iOS 17+ devices. Each advertised HTTP/2 or HTTP/3 relay URL
must support TCP and UDP. `AdditionalHTTPHeaderFields` carries request headers.
Without match-domain restrictions, all eligible destinations use Relay except
exclusions. `UIToggleEnabled` and `AllowDNSFailover` start at iOS 26.

The audited versions are `masque-go v0.4.0` and `quic-go v0.60.0`, pinned by module
checksums. [masque-go's proxy](https://github.com/quic-go/masque-go/blob/v0.4.0/proxy.go)
requires an `http3.HTTPStreamer` in `ProxyConnectedSocket`; a regular HTTP/2 writer
panics at that assertion. Its receive/send loops use HTTP/3 datagrams, and its
request-stream loop skips capsules. It also requires a concrete `*net.UDPConn`,
so a wrapper cannot supply periodic application-byte accounting through that API.
These are specific gaps in this integration, not a claim that Go can never support
MASQUE. The test intentionally catches the assertion outside any production handler.

[RFC 9298](https://www.rfc-editor.org/rfc/rfc9298.html) requires Extended CONNECT
and the Capsule Protocol for UDP over HTTP/2. Enabling HTTP/2 or implementing
ordinary TCP CONNECT does not provide this. Low-level capsule parsers alone do
not provide a maintained, complete CONNECT-UDP forwarding implementation.

Before unblocking: adopt a maintained adapter with HTTP/2 UDP capsule forwarding,
HTTP/3 datagram/capsule support, bounded shutdown, and periodic byte accounting;
or review and test a standards-correct transport sidecar (for example an Envoy
design) with a Go policy/auth/accounting integration. Neither alternative has
been implemented or accepted here. Do not write QUIC/MASQUE framing from scratch,
silently drop UDP, or advertise a TCP-only HTTP/2 endpoint.

### 2. Both command stores retain raw InstallProfile credentials

`services/core/internal/api/mdm_enqueue.go` persists raw plists in
`mdm_commands.plist`. The pinned NanoMDM v0.9.0 schema also stores the entire
command in `commands.command`; its `view_queue` reads that text for delivery.
See the checked-in schema at
`services/core/internal/api/testdata/nanomdm-v0.9.0-schema.sql`.

Encrypting only Vidi's row leaves the same bearer credential in NanoMDM's database,
backups and possibly error paths. Terminal-row deletion alone does not protect
pending/not-now rows or already captured backups. This branch issues no Relay
credentials and rejects Relay commands at each persistence/delivery boundary.

Before unblocking: extend Vidi and NanoMDM's sensitive-command paths together.
Prefer a trusted command recipe (device, immutable config revision, credential
generation, CommandUUID), rendered just before delivery, or an audited encrypted
command store with a separate external key and bounded lifetime. Preserve retries
and dedup, atomically discard superseded recipes, sanitize errors/acknowledgements,
and prove that DB dumps, backups, teacher APIs, Blackbox and Operations contain no
plaintext bearer. Signed/opaque managed InstallProfile payloads are rejected by
the gate until a safe inspection path exists; bootstrap download/signing is a
different path and is unaffected. No arbitrary-profile API is introduced.

## Candidate profile contract

The profile contains one `com.apple.relay.managed` payload. Both URLs appear in
**one** relay dictionary, so they describe alternate transports, not a relay chain:

```text
https://relay.umitylmz.com/.well-known/masque/udp/{target_host}/{target_port}/
```

`Proxy-Authorization` carries a future `Bearer <device UUID>.<256-bit credential>`.
That UUID is only a claim until authentication succeeds. The builder accepts a
credential only in memory and has no HTTP route. There are no certificate payloads,
MDM identity references, custom trust roots, match domains or selected-app mappings.
TLS interception, decrypted data, URL/path/query, packet payload and content
collection are prohibited. MASQUE's target template is protocol addressing, not
a browsing URL; never log raw requests to that endpoint.

Defaults are `umitylmz.com`, `push.apple.com`, `captive.apple.com`. Matching uses
exact name or a dot-delimited suffix. `umitylmz.com` includes every present/future
Vidi subdomain. `notumitylmz.com` does not match. Broad `apple.com` / `icloud.com`
exclusions are rejected. Additions accept ASCII DNS names (IDNs in A-label form),
trim whitespace/trailing root dot, lowercase, reject URLs/paths/ports/IPs/wildcards,
deduplicate and sort. Default exclusions cannot be removed by constructing a
different candidate. A future developer writer must validate before persistence;
teachers must have no write route.

`inherit` and `enabled` resolve to supported-OS enablement; neither bypasses an
unknown/unsupported OS or the delivery gate. `disabled` permits independent removal.
Authoritative DeviceInformation is required; browser user agents are not evidence.
26+ emits both strict keys as false; older versions omit both keys entirely.
An upgrade changes the desired hash and PayloadUUID. Apple PayloadVersion stays 1.

The candidate hash covers schema revision, device, normalized OS, override,
normalized exclusions, endpoint, credential generation and key ID, without a
credential/verifier. Production integration must compare ProfileList's identifier
and UUID against the expected candidate rather than treating presence or a global
integer as configuration/forwarding proof. Install and remove need one shared
per-device/profile advisory-lock scope. A pending command makes planning wait.
Missing/stale/future ProfileList evidence requires a fresh inventory command.

## Proxy topology and deployment prerequisites

The current `nginxinc/nginx-unprivileged:1.27.5-alpine` proxy owns wildcard host
TCP 443, mapped to TLS port 8443. There is no UDP 443 publication or QUIC listener.
Existing `proxy_pass` locations are ordinary HTTP upstreams (some explicitly HTTP/1.1).
That path is not a transparent MASQUE transport. Leave Panel, MDM and DNS on it.

The proposed topology is a **separate Relay host/public IP**, with `services/relay`
owning direct TCP 443 (TLS + h2) and UDP 443 (QUIC + h3). A second IP on the existing
host alone would still conflict with nginx's wildcard TCP bind. Do not change its
bind as part of this task. No CDN HTTP proxy, WAF, TLS-terminating load balancer or
nginx location should sit in the Relay path without explicit protocol validation.

After implementation is complete, an operator must:

1. Provision DNS-only A for `relay.umitylmz.com` to that separate host. Add AAAA
   only after verifying routed IPv6 and both transports. No record is created here.
2. Obtain a public TLS certificate for this hostname through a supported ACME
   workflow. Mount full chain/private key read-only; never use the MDM identity,
   internal CA or fake CA. Document atomic renewal/reload and expiry monitoring.
3. Expose direct TCP+UDP 443, preserve IPv4/IPv6 and UDP MTU behavior, size socket
   buffers, connection/file-descriptor budgets and per-device limits. Keep metrics
   private. Verify UDP-blocked networks still carry TCP **and UDP** over HTTP/2.
4. Provision separate credential derivation/storage keys through secret management;
   do not pass the derivation key to teachers, Admin response models or Operations.
5. Verify all security, protocol, lifecycle and physical-iPad acceptance before
   removing the code gate or adding Relay to the registry/default deployment.

The checked-in Compose file is only a local audit monitor:

```sh
docker compose -p vidi-relay-audit -f deploy/relay-audit.compose.yml up --build -d
curl --fail http://127.0.0.1:18090/livez
curl -i http://127.0.0.1:18090/readyz  # deliberately 503
docker compose -p vidi-relay-audit -f deploy/relay-audit.compose.yml down
```

It has no public dataplane, backend network, database or secrets. Container health
means the monitor is alive; `vidi_relay_delivery_ready` stays 0. Setting
`RELAY_ENABLED=true` makes the monitor refuse startup. The monitor does not appear
in the production release workflow or default Compose file.

## Required completion contracts — not implemented here

### Authentication and canonical policy

Use a separate random nonce/generation plus external HMAC-SHA-256 key to derive a
reproducible per-device credential; store only non-secret derivation state and a
verifier. Validate constant-time, reject removed/revoked devices, rotate with a
replacement managed profile, and cap positive cache entries and non-sliding TTL
(the iDNS v2 pattern is 8192 / 20 seconds). Authentication failure must deny access
to the proxy; policy fail-open must never turn it into an unauthenticated proxy.
Define active-flow revocation/expiry, not just new-flow rejection. Keep the
authenticator interface separate for future certificate experiments.

Extract/reuse `services/dns/category_policy.go` and the category index with shared
tests before adding Relay enforcement. Its atomic snapshots, developer/student
priority, teacher ownership scopes, explicit-domain-before-category behavior,
suffix evaluation and current policy timing semantics are the baseline. Do not
copy these into an independent Relay policy model. DNS's Private Relay bootstrap
safeguards are distinct from ordinary teacher rules and need deliberate handling.

Forwarding must read bounded in-memory auth/policy snapshots. A backend error keeps
last known good policy; if there is no usable policy, an authenticated device's
traffic is allowed with a developer fail-open incident. Reaching PostgreSQL/Core
or writing telemetry synchronously per flow is prohibited. Direct-IP destinations
remain IPs; do not invent names from PTR lookup. Domain enrichment from independent
DNS observations is not authoritative enough to mislabel or block a direct-IP flow.
Protect service/control-plane private addresses and metadata endpoints against
proxy abuse using a separately documented egress boundary.

### Aggregation and source precedence

Persist minute aggregates, not packets or permanent raw flows. Required fields:
device, bucket, authoritative destination hostname and/or IP, TCP/UDP, first/last
seen, flow starts, denied starts, upload/download deltas, summed flow-active duration
and safe decision reason. Label summed durations as overlapping flow time, not
screen time. Sample ongoing flows periodically and split deltas at bucket boundaries;
a 45-minute flow must contribute across its lifetime. Bound active-flow maps,
bucket cardinality and outbound queues; expose dropped/sampled counters.

Ingest immutable batches asynchronously with a producer epoch + sequence ID.
Receipt insertion and aggregate updates must be one transaction, so retries cannot
double count. Bound retry memory/age; DB or telemetry downtime never blocks traffic.
Agree and test retention for buckets/receipts together (for example 30-day buckets,
bounded replay horizon shorter than receipt retention). No durable raw-flow table
is required. Define overflow and restart loss honestly.

For healthy iOS Relay intervals, **Network Activity** selects Relay aggregates as
its sole primary source. DNS remains independently labeled resolution diagnostics,
enrichment and health. Never add a DNS query to a Relay flow as a second activity,
rename DNS activity to Relay, or imply app foregrounding/browser history/screen time.
Source changes must be explicit when Relay becomes absent/degraded.

### Runtime/UI, evidence, alerts and Blackbox

Add developer-only validated runtime exclusion and per-device override writes with
ownership/role tests, auditing and deterministic reconciliation. Teachers receive
read-only state. Device Detail must distinguish strict, weaker/user-disableable,
disabled override, unsupported, awaiting DeviceInformation, rollout blocked,
profile pending/missing/outdated, last authenticated activity, and policy degradation.
Add actual Relay time series/top destinations/byte counts with source attribution.
Do not add empty charts that imply the dataplane exists.

Feed authenticated activity, DNS activity and MDM freshness into Alerts v2's
existing sustained-evidence and 6h/18h absence philosophy, respecting monitored
windows. A short idle/sleep interval is not a Relay failure:

| DNS | Relay | Other evidence | Interpretation to investigate |
| --- | --- | --- | --- |
| active | active | any | normal supporting evidence |
| active | absent | fresh device activity | sustained Relay issue |
| absent | active | authenticated Relay | sustained iDNS issue |
| absent | absent | fresh MDM | network/enforcement investigation |
| absent | absent | MDM also absent | likely ordinary absence/offline |

ProfileList establishes configuration presence only. Record bounded/redacted stages
for desired/generated/acknowledged profile, first authenticated connection, policy
loaded, sampled decisions, fail-open transitions, telemetry degradation and service
failure. Unverified UUIDs are `claimed_device_id`, never `device_id`. Apply strict
metadata allowlists to logs, Blackbox, Sentry and Operations; no headers, plists,
auth material, request URLs or packet/application data.

Distinguish **policy backend outage** (last known good or authenticated fail-open)
from **Relay process/host outage** (the configured tunnel itself is unavailable;
server code cannot make a dead listener fail open). Require independent transport
probes, certificate-expiry checks and developer service alerts. Device absence
alerts must not replace service-level monitoring.

## Physical iPad acceptance matrix

**Every row is NOT RUN.** Automated loopback tests are not iPad evidence. Record
tester, date, device/OS, network, profile hash, observed behavior and safe diagnostics
for each row, on both a 26+ strict device and an iPadOS 18 weaker device where applicable.

| Group | Required cases | Status |
| --- | --- | --- |
| OS | 26+ toggle hidden/disabled; 18 toggle remains user-controlled | NOT RUN |
| Upgrade | pre-26 → 26 DeviceInformation triggers automatic strict replacement | NOT RUN |
| Networks | normal Wi-Fi; different Wi-Fi; hotspot; captive portal | NOT RUN |
| Lifecycle | sleep/wake; reboot; prolonged idle; reconnect | NOT RUN |
| Addressing | IPv4; IPv6; authoritative hostname; direct-IP TCP and UDP | NOT RUN |
| Transports | QUIC/HTTP3; long-lived TCP; UDP; UDP 443 blocked → full HTTP/2 fallback | NOT RUN |
| Accounting | streaming/messaging over 45 minutes produces periodic byte buckets | NOT RUN |
| VPN bypass | WireGuard; Proton VPN; Cloudflare WARP; IKEv2; OpenVPN where available | NOT RUN |
| Other bypass | custom/secure DNS; pre-26 toggle; attempt to remove management | NOT RUN |
| Override | disable one iPadOS 18 device; re-enable; other devices unchanged | NOT RUN |
| Policy | teacher/developer precedence; student scope; current schedules/temporary policy | NOT RUN |
| Outages | policy backend; telemetry/Core/DB; Relay process/host; revoke/rotate credential | NOT RUN |
| Broken Relay recovery | APNs delivery; MDM work; Vidi root/subdomains reachable directly | NOT RUN |
| Broken Relay removal | receive RemoveProfile/reconciliation; captive detection works sufficiently to recover | NOT RUN |

Unsupervised Device Enrollment cannot make MDM unremovable. iOS 17–25 cannot hide
the user Relay toggle. Eligible traffic coverage, interactions with VPNs, direct-IP
handling, exclusion recovery and custom DNS must be measured; none is claimed
bypass-proof or physically accepted by this branch.

## Rollback/removal

This branch never installs Relay. Stop the standalone audit monitor with the
Compose `down` command above. Reverting these commits needs no data migration and
does not alter enrollment or iDNS v2. There are no issued credentials to revoke.

For a later enabled implementation, rollback order must be:

1. Stop new installs; set per-device override to disabled (or developer fleet
   disable baseline), while keeping Relay operational for already installed devices.
2. Reconcile trusted `RemoveProfile` with `Identifier=com.vidi.ios.relay` over the
   direct MDM escape path. Remove only that managed profile, never the bootstrap.
3. Confirm absence with fresh ProfileList, allowing for offline devices; cancel
   superseded queued installs so an old command cannot re-install Relay afterward.
4. Revoke credentials and drain active flows after removal confirmation; retain
   the service for outstanding/offline devices until removal can be verified.
5. Only then retire listeners/DNS/certificates if appropriate. Keep iDNS v2 active
   throughout and preserve DNS logs. No production rollback is executed here.

## Verification

See [the verification record](ios-network-relay-verification.md) for actual commands,
results and skipped cases. Before feature completion, add all auth/revocation,
plaintext-persistence, canonical policy parity, fail-open/LKG, direct-IP,
long-lived accounting, replay, overload, role/ownership, Alerts v2, Blackbox and
retention/migration tests. These are completion criteria, not passed tests.
