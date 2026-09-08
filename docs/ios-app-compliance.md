# Profile-only iOS app compliance

Vidi supports its manually installed Device Enrollment profile on iOS/iPadOS
16+ without installing the native Vidi app. The profile still contains MDM,
the device identity and managed DNS. This server update backfills existing
eligible enrollments; profile reinstallation is unnecessary.

App compliance is **detection only**. An MDM report that a prohibited app is
installed is a policy violation, even without evidence that it was opened.
Vidi does not prevent launches, collect usage, delete apps, or lock a device
because of a detection. Apps installed and removed between checks may be missed.
Android's actual per-app blocking remains unchanged. This feature does not
repair unrelated DNS delivery problems.

## Enrollment and Apple semantics

The bootstrap profile uses Device Enrollment and grants AccessRights 8191,
including AllowQueryApplications. Ordinary unsupervised Device Enrollment can
query user-installed third-party apps. Apple's User Enrollment is different:
it returns only managed applications even if ManagedAppsOnly is omitted.
Limited or unknown visibility never establishes absence.

See Apple's [Installed Application List schema](https://github.com/apple/device-management/blob/release/mdm/commands/application.installed.list.yaml).
The compliance command supplies a nonempty validated Identifiers array and
Items limited to Identifier, Name and Installing. It omits ManagedAppsOnly.
Name/version are optional; a policy label or bundle ID supplies the display
fallback. Installing=true indicates downloading, not a proven installation
or clean result. Missing/malformed arrays and unexpected identifiers never
become absence. A User Enrollment response identity marks the enrollment
visibility limited. For system bundle identifiers under `com.apple.`, absence
is not established before iOS 26 (or when the OS version is unknown).

The supported bootstrap enrollment is classified as device visibility.
User Enrollment is not an enrollment path offered by Vidi. Operators importing
enrollments from another source must classify their visibility as limited or
unknown before enabling checks; do not assume a different enrollment's rights.

## Policies and timing

The existing app resolver supplies always_block and unexpired temporary_block
rules, with teacher/student/device ownership, inheritance and disablement.
Identifiers are iOS bundle IDs; names and Android mappings are never matching
inputs. Daily/weekly allowances and usage enforcement are not supported on iOS.
The current bounded scope limit is 200 active prohibited identifiers per device;
larger or invalid stored policies surface as unavailable and are retried without
issuing an unfiltered query.
The existing resolver selects the student's owning teacher's rules. Direct
developer-authored app rules do not acquire the newer DNS developer-priority
behavior; that pre-existing shared-policy limitation is outside this feature.

A 32-byte cryptographically random secret is generated for each local
enrollment generation and encrypted with AES-256-GCM. The slot is derived using
HMAC-SHA256 over UTF-8
`vidi/ios-app-compliance/v1:<generation>:<UTC-hour-bucket>`.
The first eight digest bytes, interpreted as an unsigned big-endian integer
modulo 3600, select a second within that server UTC clock hour.

The current slot and scheduling state persist across restarts and replicas.
Seed regeneration changes future hours, while retaining the current slot,
enrollment identity, episodes and historical correlation. Different devices
and hours may coincidentally select the same offset.

One random point per clock hour can leave almost two hours between adjacent
checks. It is not a rolling 60-minute guarantee. Dispatch is polled in bounded
batches (10-second worker cadence, 20-second enrollment reconsideration);
leases, load, APNs and the device can delay execution. Scheduled, dispatch
attempt and response-received timestamps are distinct.

Automatic dispatch reuses student schedules, including overnight periods and
no-schedule-means-monitored behavior. Off-hours slots are skipped. Monitoring
resumption, enrollment, policy changes and overdue reconnection request one
coalesced catch-up. Extra checks and manual inventory do not move the hourly
slot. A durable follow-up marker covers policy changes during a pending scan.
Offline devices retain one outstanding command, not an hourly command backlog.

Overdue means a required due obligation remains unsatisfied after a 15-minute
delivery grace. It is never calculated simply as last success older than an
hour. Presence evidence remains independent: an unresolved violation can
coexist with an overdue or unavailable check. A pending/APNs-accepted command,
profile presence or MDM connectivity is not a successful app check.

## Persistence and NanoMDM

Core's additive `ios_app_compliance_20260908` migration creates enrollment
scheduling state, scan source records and per-app evidence. The nullable device
epoch is introduced by Admin revision `d2e3f4a5b6c7`; Core initializes it and
changes it when a removed device reenrolls. Ordinary check-ins never rotate it.
The migration ledger remains serialized by the existing startup advisory lock.

The original final CommandUUID, purpose `ios:AppCompliance`, scan scope,
fingerprint and timestamps commit together through the existing command
insertion primitive before any NanoMDM dispatch. Scan uniqueness and row locks
coordinate replicas. Accepted authenticated correlated results commit before
the webhook returns, then a bounded transactional projector applies them to the
existing ObserveIncident engine. Per-app/source sequence watermarks survive
pruning; late results cannot reopen resolved episodes or cover newly added rules.

Manual full inventory keeps its separate command purpose, rows and timestamp.
Filtered evidence never calls replaceInstalledApps or updates full inventory.
Normal successful scans create no activity events or teacher incidents.

NanoMDM v0.9.0's PostgreSQL queue rejects duplicate UUID INSERTs and has no
per-command removal API. A transport timeout therefore retains the same UUID.
Before retries, Core reads a narrow, read-only app-list result view:
`vidi_app_compliance_queue`. Existing pending work receives an MDM APNs nudge;
a stored authenticated result recovers a lost webhook using original
correlation. A remotely inactive command can be retired locally; local timeout
alone cannot retire remote work. Reenrollment clears NanoMDM's previous queue.
NotNow remains deferred; no missing response is evidence of tampering/removal.

Completed scan history is pruned in batches after thirty days. Active evidence,
watermarks, and current technical failure evidence remain. Core never depends
on old observation receipts to reject an already processed source.

## Alerts v2 and presentation

`ios_restricted_app_installed` is a wired teacher Warning with immediate
Attention, Confirmed=false, Tamper=false and no teacher push. Its stable key is
device + enrollment generation + bundle identifier. Two apps/devices remain
independent. Repeated positive scans update safe evidence without creating
another episode or notification.

Fresh absence covering the app resolves immediately through this type's
Stability=0. VPN/DNS/offline types retain their five-minute stability.
Reappearance after observed absence creates a new episode. Policy removal,
disablement or expiry closes with “restriction no longer applies”; enrollment
ending closes with “monitoring ended”. Teacher acknowledgement is review only.
The lifecycle does not call these transitions repaired VPN/DNS protection.

Schedule suppression, preferences and student mutes remain centralized in
Alerts v2. Mutes do not stop scanning. Delayed off-hours results retain evidence
and history without unsuppressed Attention. Reconsideration changes presentation
without restamping a cached installation as a new observation.

Teacher APIs expose only a typed app projection: bounded label, bundle ID,
observation times and resolution reason. The compliance view separately shows
unknown, never checked, no restrictions, limited visibility, unavailable and
overdue status. Existing incident_updated events drive scoped refetch; the
device panel also refreshes its exact source state every thirty seconds.

Technical failures use the existing mdm_pipeline_failure root. Manual inventory
success cannot recover the independent compliance purpose, nor can queuing a
retry. Explicit technical failure preventing currently required monitored
checks can establish impact; missing responses alone cannot establish an outage.
No policies, off-hours or deliberate bypass do not establish current impact.

## Deployment, secrets and rollback

1. Generate independent 32-byte key material through your deployment secret
   manager. Configure `IOS_COMPLIANCE_KEYS` as a JSON object mapping version
   names to standard-base64 AES keys, and `IOS_COMPLIANCE_ACTIVE_KEY` to the
   version used for encryption. Do not commit real values. No fallback key exists.
2. Keep old key versions available while any retained enrollment uses them.
   Missing active/retained versions fail startup; failed decryption pauses the
   affected enrollment with a safe diagnostic and bounded retries. Back up keys separately from
   encrypted database backups, with access limited to authorized operators.
3. Run Admin's normal Alembic upgrade, then rerun the existing mdm-init service
   to install the restricted reader view/grant in NanoMDM's separate database.
4. Drain older Core workers, start updated Core, then expose the dashboard.
   Existing enrollments initialize automatically in bounded batches. The
   Alerts v2 cutover flag, legacy fences and delivery tables remain intact.
5. Verify worker diagnostics, source progress and a small real-device cohort
   before broader rollout. No production commands are part of automated tests.

Ordinary developer views expose only the seed fingerprint. Reveal/regeneration
requires explicit prediction-risk confirmation and a separate authenticated
POST from an active non-impersonated developer session. Audit commits before
the sensitive response. Seeds and future times never enter ordinary APIs,
profiles, commands, WebSockets, audit metadata or logs. The reveal UI clears
the secret after sixty seconds, on navigation/close or on a developer-context
change. The route reuses Bearer authentication and the configured
`WS_ALLOWED_ORIGINS` browser origin allowlist; cookies alone cannot authorize
it. A dedicated actor-bound limiter permits six requests per minute with a
burst of three per Core replica. Successful audits explicitly record the result
without sensitive values.

For rollback, drain new workers and revert Core/dashboard binaries while
retaining additive schema and encryption keys. Admin's epoch downgrade is
intentionally nondestructive. Do not clear Alerts v2's cutover flag or recreate
legacy writes. Reverting the feature stops compliance monitoring; existing DNS
and MDM remain independent. Never remove keys to “reset” scheduling.

## Real-iPad acceptance (not performed by automated tests)

1. Use an existing unsupervised enrollment with no Vidi native app.
2. Check MDM baseline and managed DNS delivery/authentication independently.
3. Prohibit a known installed test application's exact iOS bundle ID.
4. Confirm its name appears in App compliance and teacher Attention.
5. Repeat a detection: no duplicate incident and no teacher push.
6. Remove the app; a fresh scoped absence resolves its incident immediately.
7. Reinstall; a fresh positive after resolution creates a new episode.
8. Check two prohibited apps independently.
9. Refresh full inventory and verify unrelated inventory rows remain intact.
10. Exercise offline/reconnect, policy edits while pending and monitoring hours.
11. Verify mute/teacher/ownership/impersonation behavior and audited developer
    secret reveal/regeneration. Normal responses contain no scheduling secrets.
12. Restart Core and confirm persistent seed fingerprint and hourly scheduling.

Real-device validation is required for execution/delivery behavior. These checks
must not be reported as passed until performed on an actual enrolled iPad.
