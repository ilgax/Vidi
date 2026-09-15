# Device Blackbox

## Implementation plan

1. Keep the independent Operations manager/executor as the read-only, bounded log reader. Add structured device/message/command/text filters and prominent Logs navigation.
2. Add an append-oriented diagnostic ledger with validated, bounded, allowlisted metadata. Read DNS, enrollment and incident history from their existing tables. Capture important device transitions going forward; do not backfill imaginary events.
3. Append immutable decision snapshots to Incidents v2 at detection and changes in severity. Include the effective rule configuration, clock inputs, observations and decision, separately from mutable current details and teacher-visible history.
4. Add explicitly authorized developer search, summary, paginated timeline and evidence APIs. Use effective identity and reject impersonation. Keep developer identifiers and diagnostic metadata out of teacher responses.
5. Build Device Blackbox search, evidence-backed status, timeline, diagnostic chains and related log links. Preserve existing recovery authentication and controls.
6. Validate authorization, evidence immutability, pagination, metadata restrictions, retention and existing service behavior. Run Core, Admin, Operations, dashboard and deployment checks before opening the PR.

## Storage and rollout

The additive Admin migration creates the diagnostic ledger. Existing devices are searchable immediately. Enrollment records, DNS rows and incident events remain authoritative; historical transient service logs cannot be recovered. Empty periods show “No recorded evidence available for this period.”

The diagnostic ledger targets 30 days. Core's hourly maintenance loop drains expired rows in transactions of at most 10,000 rows, with a 30-second budget per pass. A delayed or failed pass can temporarily extend retention. DNS keeps its existing retention. Decision snapshots live in `incident_events`, independently of diagnostic-ledger cleanup, for the lifetime of the incident (the existing incident cleanup removes resolved history after 30 days). Hard device or student purges also remove the corresponding ledger rows. No re-enrollment is required.

Deploy the Admin Alembic migration `f6b7c8d9e0a1` before starting the new application services. Core then applies `device_blackbox_20260915` to add history indexes and protect incident snapshots from updates. Existing deployment migration ordering supports this. The migration was tested through SQLAlchemy/asyncpg and Alembic, including upgrade, downgrade, and re-upgrade.

Teacher HTTP and WebSocket responses now use a separate random `dvc_` panel reference instead of the internal device UUID. Core and Admin resolve these references for existing device navigation and mutations while retaining ownership checks. Old internal-ID links remain accepted for authorized owners. Screen-time request identities use a stable public digest so HTTP and WebSocket refresh comparisons still work. Real developers retain internal identifiers; impersonated sessions receive the teacher projection. This requires deploying Admin, Core and dashboard together after the additive migration.

For application rollback, retain the additive schema and evidence. An explicit Alembic downgrade removes the diagnostic ledger and its triggers, so use it only when intentionally discarding that history. It retains the public-reference column and supporting indexes so re-upgrade preserves panel URLs. Rolling back to the old application also restores its previous identifier exposure behavior.

Log searches use the existing Operations operator login, host capability allowlist, executor receipts and redaction. They inspect a bounded recent capture, not an exhaustive indexed archive. A truncated or empty capture does not establish that a request never occurred. Device attribution requires an explicit structured device identifier, never a public-IP match.

The panel's developer-only Logs route carries filters to the independently authenticated Operations console. Vidi teacher/student tokens do not grant an Operations operator session. That independent authentication boundary remains available during an application outage. Log search adds no restart, kill, configuration mutation, or browser Docker capability.

## Evidence coverage

| Source | Evidence shown |
| --- | --- |
| Existing durable tables | Enrollment token creation/reservation/consumption; DNS observations and block outcomes; MDM queue/acknowledgement/completion records; incident transitions; scoped audit activity; access decisions and VPN recovery requests |
| New ledger, from rollout onward | Profile generation/signing and identity availability; finalization/removal; sampled management contacts (at most one per five-minute clock bucket); network/IP/ASN transitions; enforcement, consent, Always-on and VPN conflict changes; app-policy revision changes; schedule and DNS rule edits; permanent Core DNS rejection |
| Frozen incident snapshots | Effective rule version/configuration/preferences; observed values and exact clock inputs; monitored duration and schedules; severity, attention, suppression, and transition kinds |
| Structured service logs | Proxy method/status/TLS verification and verified device CN; DNS authentication/upstream/delivery/retry; Core persistence/acknowledgement errors; MDM command reports; Admin access correlation |

No DNS row is copied into the ledger. Raw certificates, P12 data, passwords, API keys and bearer credentials are excluded. Ledger metadata is flat, allowlisted and database-validated, at most 8 KiB, with scalar values at most 256 serialized characters. It cannot be updated in place.

The timeline uses a stable 1–30 day window and a device-bound timestamp/key cursor, with at most 100 rows from each indexed source per page. Incident decisions have their own bounded cursor. Diagnostics and logs load on demand. The current summary includes up to 50 recent incidents; profile and policy sections show up to 100 records per source.

The chain confirms only inspectable durable evidence. Proxy arrival, DNS authentication and delivery remain **unknown** when their only evidence is transient service logs; related links open the relevant source/time/device filters. Old profile generation, unavailable Android fields, and pre-rollout transitions are likewise unknown. No stage attributes traffic by public IP or equates missing evidence with failure.

## UI walkthrough

1. As a real developer, open a device and use **Developer → Copy device ID**, **Open in Device Blackbox**, or **View device logs**.
2. Alternatively open **Operations → Device Blackbox** and search by student, device name, internal UUID, or UDID.
3. Inspect current summary cards; each opens its supporting diagnostic section. Expand identifiers to copy them.
4. Open an incident for its recorded decision, original values, thresholds, raw evidence, and timestamp-centered related logs. Use **Older decisions** for earlier transitions.
5. Expand timeline rows and iOS DNS / Android VPN stages for timestamps and source record IDs. Unknown stages remain explicitly unknown.
6. Open **Operations → Logs**, sign in to the existing independent console, and run the prefilled read-only search. Choose service, time, severity, device, text, request, message, or command filters. Live tail retains the existing 30-second refresh and 10-minute limit.

The local preview (`node scripts/preview-console.mjs`, under `dashboard`) includes explicit sample Blackbox data. Search, incident evidence, failed/unknown stages and related log links were browser-checked at desktop width and 390 px. Production device enrollment, production log retrieval and physical Android/iOS behavior were not exercised locally.


## DNS v2 evidence

V2 uses credential issuance and sampled authentication timestamps, and labels its auth mode `url_credential_v2`. Legacy profiles retain certificate evidence as `mtls_legacy`. No secrets, hashes or nonces appear. Unknown proxy/processing/delivery stages require Operations logs; they are never inferred from enrollment. See [DNS v2 architecture and rollout](dns-v2.md).

### DNS v2 claims and sampled evidence

Proxy URL UUIDs and rejected credential attempts carry `claimed_device_id`, which
is unverified and excluded from authenticated device log searches. Successful DNS
authentication carries canonical `device_id`. Correlate request IDs when tracing
proxy arrivals. Blackbox uses five-minute sampled credential last-use timestamps
and `dns_logs`, not per-query credential events. A positive DNS auth cache allows
removal or rotation to take up to 20 seconds to revoke an already cached secret;
a new rotated secret can authenticate immediately.
