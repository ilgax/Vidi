§G
G1: Fix confirmed audit defects with obvious intended behavior; no product-policy guesses.
G2: Production backup supports 6h RPO, 4h RTO, 30d rolling, 12 monthly.
G3: Provide a repeatable local Android teacher-to-device demo with real Firebase delivery.
G4: Harden the Android demo with observable protection health and server-authoritative lock recovery.

§C
C1: Current working tree only; preserve unrelated `.serena/`.
C2: No commits.
C3: Keep Android DNS-only architecture.
C4: Decision-required findings stay out of implementation until user selects behavior.
C5: Every code fix gets regression coverage where practical.
C6: NanoMDM uses a separate PostgreSQL database.
C7: Android DNS fails closed; no public resolver fallback.
C8: Proxy uses an unprivileged Nginx runtime.
C9: Backup module included per approved production recovery plan.
C10: New schedules use configured school timezone, not browser inference.
C11: Production stores only the age recipient and backup signing private key; verifier + offline recovery hold the age identity and backup signing public key.
C12: R2 retention server-side; runtime backup job never prunes objects.
C13: Windows shell verification uses Git Bash when WSL bash unavailable.
C14: Module verification runs from module test root.
C15: Android Firebase configuration is injected at build time and never committed or printed.
C16: Day 2 uses isolated disposable data, manual-token enrollment, and development-only routing without changing production behavior.
C17: Day 3 remains best-effort on unmanaged Android; it does not claim uninstall resistance, inspect browser Secure DNS, auto-lock on degraded health, or contact production.

§I
I.compose: `docker-compose.yml` service networks, commands, health dependencies.
I.admin: `services/admin` HTTP/auth/passkey and container startup.
I.core: `services/core` enrollment, scoring, MDM, profile generation.
I.dns: `services/dns` DoH cache and block refresh.
I.proxy: `services/proxy/vidi.conf` edge TLS/proxy headers.
I.web: `dashboard` auth, FCM worker, schedules.
I.android: `android` DNS forwarding and timed lock lifecycle.
I.ci: `.github/workflows` verification gates.
I.backup: `scripts/backupctl` create/verify/restore CLI + backup image.
I.ops: systemd timers, R2 lock/lifecycle config, recovery runbook.
I.dev: local Compose gateway, PowerShell lifecycle CLI, Dashboard proxy, and Android emulator workflow.

§V
V1: `admin` and `postgres` share a Compose network.
V2: NanoMDM receives expanded secrets; webhook verification accepts upstream Base64 HMAC.
V3: NanoMDM proxy certificate header uses URL-escaped PEM.
V4: Production proxy names/certificate paths match `panel.sayackac.net` and `mdm.sayackac.net`.
V5: Failed Admin migrations prevent Uvicorn startup.
V6: Repeated passkey registration start replaces the prior challenge without unique-key failure.
V7: Enrollment token consumption succeeds iff a device row is inserted.
V8: Generated mobileconfig XML escapes user-controlled text.
V9: At most one unresolved alert exists per device under concurrency.
V10: Cached DNS reply ID equals current query ID; TTL reflects elapsed cache age.
V11: Block-map refresh is atomic; any scan/iteration failure preserves prior maps.
V12: Registrable-domain matching respects public suffixes.
V13: Edge overwrites untrusted forwarded-IP headers and waits for Core health.
V14: Sliding JWT refresh updates HTTP and WebSocket token state together.
V15: Firebase service worker is valid classic-worker JavaScript.
V16: Android closes every DoH response and exits timed lock at expiry.
V17: Critical image vulnerabilities fail the build workflow.
V18: NanoMDM state lives in a separate initialized PostgreSQL database.
V19: Android DNS returns failure when monitored DoH fails; no unmonitored fallback.
V20: Proxy runs unprivileged without restoring UID/GID capabilities.
V21: Schedule creation stores the configured school timezone and API-valid weekdays.
V22: Every in-cluster NanoMDM client resolves the Compose service name `mdm`.
V23: Public `/dns-query` routes only to the monitored DNS service and waits for DNS health.
V24: Snapshot includes one validated PostgreSQL 16 physical base backup of the complete app + NanoMDM cluster, its backup manifest, checksums, and recovery config.
V25: Snapshot encrypted with age before upload; production has no age private identity.
V26: Rolling/monthly R2 keys unique + immutable; first monthly snapshot idempotent; runtime never deletes.
V27: Missing config, base backup, archive, encrypt, signature, upload, or verification error fails job, pings failure, and cleans temporary data.
V28: Physical restore materializes the complete cluster only into an empty target directory unless an explicit target-scoped override is supplied.
V29: Weekly isolated verifier authenticates + decrypts a snapshot, verifies the PostgreSQL backup manifest, boots the restored whole cluster, checks both databases/schemas/data/FKs, and uses read-only R2 credentials.
V30: R2 rolling lock/lifecycle = 30d/31d; monthly = 366d/370d; incomplete multipart = 1d.
V31: Persistent systemd timer runs at 00:15/06:15/12:15/18:15 UTC, prevents overlap, bounds run to 1h.
V32: Backup rclone remote config works inside the read-only non-root backup image without relying on a writable home config.
V33: Backup state/output mounts are made writable before backupctl drops to UID 1000.
V34: Core-owned teacher routes (`devices`, `blocks`, `alerts`, `maintenance`) proxy to Core; all other `/api/teacher/*` routes proxy to Admin.
V35: Tagged Android releases publish a secrets-signed release APK with the production API URL; signing failure blocks images, release publication, and production deployment.
V36: DNS accepts no traffic until PostgreSQL connects and the initial block map loads; later refresh failures retain the last valid map.
V37: Android starts the DNS-only VPN only after enrollment succeeds and the signed device identity is persisted.
V38: Proxy container health uses an internal HTTP endpoint that does not redirect or require public TLS validation.
V39: Sliding JWT refresh succeeds only for an active account whose token auth version is current.
V40: Active `dev` and `teacher` login names are unique; conflicting create or rename returns a controlled error.
V41: WebSocket authentication rejects missing, inactive, or unauthorized users.
V42: Core monitoring accepts platform UDIDs as text and never drops a device because its UDID is not a UUID.
V43: NanoMDM webhooks return non-2xx when event processing fails so upstream retries the event.
V44: DNS auto-enrollment inserts the device and consumes its token in one transaction or changes neither.
V45: DNS log streaming retains each queued entry until the Core WebSocket acknowledges it; reconnect does not lose entries.
V46: DNS cache keys separate DNSSEC/EDNS variants and TTL aging never mutates OPT pseudo-record metadata.
V47: `/api/mdm/devportal/auth` proxies to Core.
V48: Public DoH traffic does not share the panel IP-based 10r/s limiter across NATed devices.
V49: Dashboard WebSocket credentials travel in an authentication frame, never in the URL.
V50: Dashboard and backend use the same `0..6` weekday representation, including Sunday `0`.
V51: Dashboard alert consumers use the API field `device_id` for REST and WebSocket events.
V52: Heartbeat 404 clears identity, cancels heartbeat work, and stops the DNS-only VPN.
V53: Replacement-host recovery mounts the age identity at the path required by `backupctl restore`.
V54: NanoMDM connects with a dedicated PostgreSQL role limited to its own database.
V55: NanoMDM initialization verifies the installed schema version and fails closed on unsupported mismatch.
V56: Tagged releases complete repository verification before signing, image publication, GitHub Release publication, or deployment.
V57: Admin database health failure returns HTTP 503.
V58: Active-hours scoring supports schedules spanning midnight.
V59: Dashboard maintenance controls and requests are available only to `dev` users.
V60: Android cancels the lock notification after explicit unlock and timed expiry.
V61: Backup snapshot selection matches exact snapshot identifiers, never substrings.
V62: Backup freshness rejects success markers dated in the future.
V63: NanoMDM health verifies an authenticated API/storage operation, not only a listening TCP socket.
V64: NanoMDM image builds checkout an immutable audited commit SHA.
V65: CI invokes Trivy through an immutable release commit.
V66: Core reads NanoMDM webhook enrollment IDs from the nested event envelope and reads identity certificates through a dedicated read-only NanoMDM database role.
V67: Admin passkey authentication loads the active user through a separately typed ORM result and signs the JWT with that user's auth version.
V68: Developer mode can be enabled only with a short-lived, one-time proof bound to the authenticated device; disabling remains available with the device token alone.
V69: Android applies Google Services only with an injected valid `google-services.json` for `dev.ilgax.vidi`; tagged verification and signing fail when its secret is missing or malformed.
V70: Every encrypted backup object has a detached Ed25519 signature verified before age decryption; the signing private key exists only in production while verifier/recovery use only its public key.
V71: Backup and restore operate on the whole PostgreSQL 16 cluster as one consistent physical unit, never as sequential per-database logical dumps.
V72: Restore accepts a signed snapshot only when its manifest snapshot ID and creation month match the immutable R2 object key selected for download.
V73: Every shell executable copied into a Linux container has LF line endings and a valid Linux shebang regardless of the developer checkout platform.
V74: The production backup container starts directly as UID/GID 1000 with all capabilities dropped and does not depend on privileged startup ownership changes.
V75: The proxy runs as UID/GID 101 with all capabilities dropped and receives only validated matching TLS certificate/key copies through a read-only private volume; it never mounts the host Let's Encrypt tree.
V76: Certificate renewal recreates `cert-init` with the persisted active release image tag and fails closed when that tag is unavailable; it never falls back to `latest`.
V77: Backup integration binds the MinIO console to a deterministic port distinct from the S3 API port.
V78: Docker build contexts exclude host dependency and build-output directories so images use only dependencies installed inside their build stages.
V79: Android's installed-app and permission-dialog label is `Vidi`, and its application ID matches the registered Firebase client `dev.ilgax.vidi`.
V80: Proxy CI admits only the downloaded `dashboard/dist` build artifact from otherwise excluded host build outputs and scans the same rootless runtime shape as production.
V81: The development gateway exposes the production route-ownership contract at host port 8000 without TLS or production certificate dependencies.
V82: Development initialization fills only missing values, never prints or rotates existing secrets, generates the development CA only when absent, and reset removes only the named Day 2 data volume.
V83: Android 14+ explicitly guides users to grant full-screen-intent access when remote lock presentation requires it.
V84: Day 2 completion requires real dashboard enrollment, monitored DNS and heartbeat visibility, real Firebase lock/unlock, and persisted enrollment after app restart.
V85: Every Android locale uses `Vidi` as the installed-app and permission-dialog label.
V86: Day 2 PostgreSQL initializes and restarts its named volume with only `CHOWN`, `DAC_READ_SEARCH`, `FOWNER`, `SETGID`, and `SETUID` added after dropping all other capabilities.
V87: The default Day 2 Compose graph contains only its eight demo services, binds host ports to loopback, and uses Day 2-only built Vidi image tags, container names, networks, and volumes without mutating caller environment state.
V88: Day 2 initialization uses only an ignored dedicated environment file, preserves existing Day 2 secrets byte-for-byte, rejects non-local topology, and never reads or changes the production `.env`.
V89: Root Docker build contexts exclude local Firebase client and Admin credential files.
V90: CI executes the rendered Day 2 contract whenever any Compose, gateway, dashboard, Android, runbook, script, or Docker-context input to that contract changes.
V91: Fresh Android enrollment requests notification permission, keeps notification and full-screen-intent readiness separate, and gives every urgent lock notification a tappable activity fallback.
V92: Enrollment and Firebase token refresh update device authentication immediately and trigger a one-time heartbeat; Android lock and unlock reject missing push readiness and use high-priority FCM with the real send result.
V93: Foreground reopen resumes monitoring when enrollment and VPN consent persist, treats a null VPN interface as failure, and exposes live VPN state instead of equating server status with monitoring.
V94: Day 2 full-screen-lock acceptance is exercised while the emulator screen is locked; while the device is in use Android may use the tappable heads-up fallback.
V95: The Android demo disables Android Private DNS and browser Secure DNS before asserting Vidi DNS visibility.
V96: The repeatable Android build and emulator workflow uses JDK 17 rather than the incompatible machine-default JDK 25.
V97: Day 2 reset remains server-storage-only and documents explicit optional Android app-data cleanup for a fresh enrollment.
V98: Android CI runs lint for the debug SDK and permission surface before publishing the Day 2 emulator artifact.
V99: The development gateway exposes an unauthenticated `/health` probe for host-side Day 2 verification without forwarding it to an application owner.
V100: The development gateway re-resolves Docker service names after backend container replacement so enrollment, WebSocket, DoH, and teacher routes do not retain stale container addresses.
V101: Firebase Admin initialization derives and supplies the messaging project ID from the validated service-account credentials and fails closed when `project_id` is absent.
V102: The Android full-screen lock observes persisted lock state and exits when an unlock clears that state, without depending solely on a transient in-process broadcast.
V103: Alert insertion keeps device parameters typed as UUID while deriving advisory-lock keys, so live scoring never compares UUID columns with text parameters.
V104: Compose selects Day 2 environment files through a base-file parameter that defaults production to `.env`, keeping the development overlay standard YAML and clean-checkout renderable.
V105: Day 2 Admin regression tests remain clean under both Ruff import sorting and Ruff formatting.
V106: Core Firebase initialization errors follow Go Staticcheck error-string conventions.
V107: Authenticated Android check-ins may report normalized VPN, Device Admin, notification, full-screen-intent, and system Private DNS health; absent health remains backward compatible and never clears prior state.
V108: Core timestamps health server-side, exposes it to the owning teacher, creates at most one unresolved `protection_degraded` alert per device, and automatically resolves only that alert when all required checks recover.
V109: Protection alerts coexist with the existing single unresolved scoring alert and never influence prior-alert scoring or the device scoring status.
V110: Lock and unlock persist the complete desired state with a monotonic revision before Firebase delivery; missing Firebase readiness changes no state, while a delivery failure returns pending reconciliation.
V111: Every Android heartbeat returns normalized server-authoritative lock state; heartbeat reconciliation wins, stale or duplicate Firebase revisions are ignored, and expiry is represented as unlocked without reducing the revision.
V112: Android refreshes and reports health after settings/network recovery, provides repair actions for every observable requirement, and treats only system Private DNS `off` as healthy.
V113: The lock activity paints a local non-black frame without waiting for remote imagery and remains best-effort screen pinning on unmanaged devices.
V114: Dashboard device and alert views localize protection health, command-delivery state, and live health/automatic-resolution events without exposing Firebase credentials.
V115: Day 3 operations exercise Compose rendering, encrypted backup recovery, and hermetic deployment rollback without tags, image publication, production credentials, or production contact.
V116: Revoking any Android protection permission, including Device Admin, never clears the enrolled device identity; it reports degradation and remains repairable in place.
V117: Android enrollment continues after the Device Admin settings activity whenever Device Admin is actually active, regardless of the activity result code returned by the platform.
V118: The Day 3 operator runbook explicitly requires Chrome Secure DNS to be disabled because unmanaged Android apps cannot inspect or enforce that browser setting.
V119: Day 3 Admin migration, model, and regression files remain clean under both Ruff checking and Ruff formatting.
V120: Android lock and unlock reject missing Firebase client readiness with `409` before mutating desired state, even when a device push token is present.
V121: Asynchronous device audit writes capture the database handle before dispatch so request completion or test cleanup cannot redirect the goroutine to a different pool.
V122: Core tests that replace process-global authentication state execute serially so parallel cleanup cannot cause nondeterministic authorization failures.

§T
id|status|task|cites
T1|x|repair Compose Admin/Postgres connectivity|V1,I.compose
T2|x|repair NanoMDM command expansion + webhook encoding + cert header|V2,V3,I.compose,I.core,I.proxy
T3|x|repair production proxy domain/certificate placeholders|V4,I.proxy
T4|x|make Admin migration retry fail closed|V5,I.admin
T5|x|make passkey challenge storage idempotent|V6,I.admin
T6|x|make enrollment insert/consume atomic|V7,I.core
T7|x|escape mobileconfig XML|V8,I.core
T8|x|enforce one unresolved alert per device|V9,I.core
T9|x|repair DNS transaction IDs + TTL aging|V10,I.dns
T10|x|preserve block maps on refresh failure|V11,I.dns
T11|x|use public-suffix-aware registrable domains|V12,I.dns
T12|x|sanitize forwarded IP + add Core readiness dependency|V13,I.proxy,I.compose
T13|x|synchronize refreshed JWT with WebSocket|V14,I.web
T14|x|repair Firebase classic service worker|V15,I.web
T15|x|close Android DoH responses + expire timed locks|V16,I.android
T16|x|make Trivy critical findings fail workflow|V17,I.ci
T17|x|run module + integration verification|V1,V2,V3,V4,V5,V6,V7,V8,V9,V10,V11,V12,V13,V14,V15,V16,V17
T18|x|provision separate initialized NanoMDM database|V18,I.compose
T19|x|remove Android public-DNS fallback|V19,I.android
T20|x|move proxy to unprivileged Nginx runtime with isolated certificate delivery|V20,V75,I.proxy,I.compose
T21|x|default configured timezone + valid weekdays for schedules|V21,I.web
T23|x|align NanoMDM client URL with Compose service DNS|V22,I.compose,I.admin,I.core
T24|x|route public monitored DoH to DNS service|V23,I.compose,I.proxy
T22|x|run final verification for approved decision scope|V18,V19,V20,V21,V75
T25|x|implement backupctl create/verify/restore|V24,V25,V26,V27,V28,I.backup
T26|x|wire backup image + Compose recovery mounts/config|V24,V25,V27,V33,I.backup,I.compose
T27|x|add systemd schedule + failure monitoring|V27,V31,I.ops
T28|x|add R2 lock/lifecycle configuration tooling|V26,V30,I.ops
T29|x|add backup regression + integration verification|V24,V25,V26,V27,V28,V29,V30,V31,V32,V33,I.ci
T30|x|document verifier + 4h disaster recovery runbook|V29,I.ops
T31|x|run full backup-system verification|V24,V25,V26,V27,V28,V29,V30,V31,V32,V33,I.backup,I.ops,I.ci
T32|x|split teacher proxy routes by owning service|V34,I.proxy,I.admin,I.core
T33|x|publish secrets-signed production Android APK and gate tagged release|V35,I.android,I.ci
T34|x|fail DNS startup until initial policy loads|V36,I.dns
T35|x|start Android DNS-only VPN after enrollment persistence|V37,I.android
T36|x|add non-redirecting internal proxy health probe|V38,I.proxy,I.compose
T37|x|repair Admin session, login identity, WebSocket, and health behavior|V39,V40,V41,V57,I.admin
T38|x|repair Core monitor, webhook retry, and DNS auto-enrollment integrity|V42,V43,V44,I.core
T39|x|make DNS log delivery acknowledged and cache variants safe|V45,V46,I.dns,I.core
T40|x|repair dev-portal routing and NAT-safe DoH proxy behavior|V47,V48,I.proxy,I.core,I.dns
T41|x|remove Dashboard URL credentials and align weekday, alert, and maintenance contracts|V49,V50,V51,V59,I.web,I.admin,I.core
T42|x|stop Android monitoring on unenrollment and clear expired lock notifications|V52,V60,I.android
T43|x|repair recovery identity instructions and snapshot selection/freshness checks|V53,V61,V62,I.backup,I.ops
T44|x|isolate and validate NanoMDM database runtime and pin its source|V54,V55,V63,V64,I.compose,I.ops
T45|x|gate tagged releases on verification and pin Trivy|V56,V65,I.ci
T46|x|support overnight active-hour schedules|V58,I.core
T47|x|run full verification for remaining non-decision audit scope|V39,V40,V41,V42,V43,V44,V45,V46,V47,V48,V49,V50,V51,V52,V53,V54,V55,V56,V57,V58,V59,V60,V61,V62,V63,V64,V65,V66,V67,I.admin,I.core,I.dns,I.proxy,I.web,I.android,I.backup,I.ops,I.ci
T48|x|repair the nested NanoMDM webhook contract and isolate Core certificate reads|V43,V54,V55,V66,I.core,I.compose
T49|x|remove passkey ORM result type ambiguity and verify user auth-version token signing|V39,V67,I.admin
T50|x|require a one-time device-bound proof before enabling developer mode|V68,I.core,I.android
T51|x|enable secret-injected Android Google Services configuration|V69,C15,I.android,I.ci
T52|x|authenticate encrypted backups with detached Ed25519 signatures and bind them to their object keys|V27,V70,V72,I.backup,I.ops
T53|x|replace logical database dumps with whole-cluster physical backup and restore|V24,V28,V29,V71,V73,V74,I.backup,I.compose,I.ops
T54|x|run full verification for the approved decision scope|V24,V27,V28,V29,V68,V69,V70,V71,I.core,I.android,I.backup,I.compose,I.ops,I.ci
T55|x|pin certificate synchronization to the active release image|V76,I.compose,I.ops
T56|x|make the backup integration MinIO ports deterministic|V77,I.backup,I.ci
T57|x|return service unavailable for PostgreSQL connection failures|V57,I.admin
T58|x|exclude host dependency trees from Docker builds|V78,I.compose,I.ci
T59|x|align Android branding and Firebase application identity|V69,V79,I.android,I.ci
T60|x|restore the proxy CI artifact boundary and rootless runtime parity|V75,V78,V80,I.proxy,I.ci
T61|x|build repeatable Android emulator demo workflow|V69,V73,V81,V82,V83,V84,V85,V86,V87,V88,V89,V90,V91,V92,V93,V94,V95,V96,V97,V98,V99,V100,V101,V102,V103,V104,V105,V106,I.dev,I.android,I.web,I.core,I.dns
T62|x|harden Android protection health and command recovery|V107,V108,V109,V110,V111,V112,V113,V114,V115,V116,V117,V118,V119,V120,V121,V122,C17,I.admin,I.core,I.android,I.web,I.dev,I.backup,I.ops

§B
id|date|cause|fix
B1|2026-07-04|Admin/Postgres split networks|V1
B2|2026-07-04|exec entrypoint cannot expand escaped NanoMDM args|V2
B3|2026-07-04|receiver implemented GitHub-style HMAC, not NanoMDM Base64|V2
B4|2026-07-04|raw PEM forwarded where escaped PEM required|V3
B5|2026-07-04|example TLS names remained in production config|V4
B6|2026-07-04|retry loop checked DB reachability, not migration success|V5
B7|2026-07-04|passkey challenge insert ignored stable-key collision|V6
B8|2026-07-04|token consumed before conflict-suppressed device insert|V7
B9|2026-07-04|profile template interpolated unescaped DB text|V8
B10|2026-07-04|check-then-insert alert creation lacked DB uniqueness|V9
B11|2026-07-04|cache reused raw DNS wire response unchanged|V10
B12|2026-07-04|partial refresh swapped maps despite row errors|V11
B13|2026-07-04|registrable domain assumed last two labels|V12
B14|2026-07-04|edge preserved attacker-supplied forwarded chain|V13
B15|2026-07-04|HTTP refresh updated storage but not reactive auth state|V14
B16|2026-07-04|classic worker contained ESM bare import|V15
B17|2026-07-04|DoH error paths leaked responses; lock only displayed expiry|V16
B18|2026-07-04|Trivy explicitly returned success on critical findings|V17
B19|2026-07-05|NanoMDM shared application DB lacked its required schema|V18
B20|2026-07-05|DoH failure silently switched to unmonitored public DNS|V19
B21|2026-07-05|root Nginx image conflicted with dropped UID/GID capabilities|V20
B22|2026-07-05|schedule payload omitted configured timezone and used invalid Sunday value|V21
B23|2026-07-05|NanoMDM clients defaulted to nonexistent Compose hostname `nanomdm`|V22
B24|2026-07-05|Android DoH URL had no production proxy route|V23
B25|2026-07-05|Windows bash resolved to unconfigured WSL|C13
B26|2026-07-05|Admin pytest invoked from repo root|C14
B27|2026-07-07|rclone env remote used a hyphenated name not discovered in the backup image|V32
B28|2026-07-07|TimescaleDB healthcheck became healthy before integration seed scripts completed|V24
B29|2026-07-07|rclone `lsjson --stat` treated an absent object path as existing under S3|V26
B30|2026-07-07|fresh backup state volume stayed root-owned after mount replacement|V33
B31|2026-07-07|latest snapshot lookup dropped the `rolling/` prefix before download|V29
B32|2026-07-07|restore SQL used psql variable syntax that is not expanded in `--command`|V28
B33|2026-07-07|interrupted-upload regression used default rclone network timeouts and hung CI|V27
B34|2026-07-10|Go verification used sandbox-inaccessible default build cache|use writable GOCACHE
B35|2026-07-15|blanket teacher proxy route sent Admin-owned APIs to Core|V34
B36|2026-07-15|tag workflow published debug-signed emulator APK and did not gate deployment on Android signing|V35
B37|2026-07-15|DNS started healthy with no database-backed policy state|V36
B38|2026-07-15|enrollment flow started VPN before persisting a signed device identity|V37
B39|2026-07-15|proxy healthcheck followed public TLS redirect with localhost hostname|V38
B40|2026-07-16|JWT refresh trusted token expiry without current account/auth-version validation|V39
B41|2026-07-16|login identities lacked an active teacher/dev uniqueness constraint|V40
B42|2026-07-16|WebSocket auth ignored account deactivation|V41
B43|2026-07-16|monitor scanned text platform UDIDs into UUID values and skipped failures|V42
B44|2026-07-16|NanoMDM webhook handlers acknowledged events after processing errors|V43
B45|2026-07-16|DNS auto-enrollment committed device creation and token consumption separately|V44
B46|2026-07-16|DNS log queue removed entries before WebSocket delivery acknowledgement|V45
B47|2026-07-16|DNS cache aged OPT TTL fields and keyed only on name/type|V46
B48|2026-07-16|dev-portal authentication fell through the proxy to Admin|V47
B49|2026-07-16|DoH shared the panel per-IP limiter across school NAT addresses|V48
B50|2026-07-16|browser WebSocket put JWT credentials in the connection URL|V49
B51|2026-07-16|Dashboard encoded Sunday as 7 while the API accepts 0|V50
B52|2026-07-16|Dashboard alert types expected `deviceId` instead of API `device_id`|V51
B53|2026-07-16|heartbeat 404 cleared identity but left VPN routing and work active|V52
B54|2026-07-16|replacement-host restore command omitted the age identity mount|V53
B55|2026-07-16|NanoMDM used the application PostgreSQL superuser|V54
B56|2026-07-16|NanoMDM initialization treated any marker table as current schema|V55
B57|2026-07-16|tag workflow published and deployed without repository verification|V56
B58|2026-07-16|Admin degraded database health still returned HTTP 200|V57
B59|2026-07-16|active-hour comparison assumed start time never crossed midnight|V58
B60|2026-07-16|Dashboard rendered developer-only maintenance controls for teachers|V59
B61|2026-07-16|Android cleared lock state without cancelling its notification|V60
B62|2026-07-16|backup snapshot lookup used substring matching|V61
B63|2026-07-16|future success timestamps produced negative ages and suppressed alerts|V62
B64|2026-07-16|NanoMDM health checked only whether port 9000 accepted TCP|V63
B65|2026-07-16|NanoMDM Docker build trusted a mutable Git tag|V64
B66|2026-07-16|CI executed mutable `aquasecurity/trivy-action@master`|V65
B67|2026-07-16|Core decoded flat webhook fields and queried NanoMDM certificate state through the application database|V66
B68|2026-07-16|passkey authentication reused one ORM result variable across credential and user query types|V67
B69|2026-07-16|developer portal authentication gated only the UI while the toggle endpoint accepted a device token alone|V68
B70|2026-07-16|Android declared Firebase Messaging while the Google Services plugin and build-time configuration remained disabled|V69
B71|2026-07-16|ciphertext naming checksums did not authenticate snapshots against replacement by an R2 writer|V70
B72|2026-07-16|sequential logical dumps could not provide one consistent recovery point across the application and NanoMDM databases|V71
B73|2026-07-16|a detached signature authenticated snapshot bytes but not the R2 selection key, permitting replay under a later prefix|V72
B74|2026-07-16|the host recovery bind-path variable leaked into the container and replaced its writable restore target with a read-only relative path|V28
B75|2026-07-16|a mixed-CRLF backupctl shebang was copied into the Linux backup image and resolved as `bash\r`|V73
B76|2026-07-16|production dropped all capabilities while its backup entrypoint still required privileged chown and setuid operations|V74
B77|2026-07-16|the Firebase workflow regression test counted each env binding and secret reference as a single occurrence|V69
B78|2026-07-16|the developer portal Android client and new handler test decoded proof fields outside Core's standard `data` envelope|V68
B79|2026-07-30|the proxy directly mounted the host Let's Encrypt tree, preventing a least-privilege unprivileged runtime and exposing unrelated certificate material|V75
B80|2026-07-30|certificate initialization changed temporary-file ownership before setting final modes, requiring a deliberately absent FOWNER capability|V75
B81|2026-07-30|the rootless proxy healthcheck used localhost, which resolved to IPv6 while Nginx listened only on IPv4|V38
B82|2026-07-30|certificate renewal invoked Compose without the persisted release tag and could select an unpublished mutable `latest` image|V76
B83|2026-07-30|MinIO auto-selected a console port already occupied on the GitHub runner and aborted backup integration startup|V77
B84|2026-07-30|asyncpg authentication failures escaped the health endpoint's SQLAlchemy-only database error handling|V57
B85|2026-07-30|the proxy Docker build copied host `node_modules` over its clean Linux install and mixed incompatible Vite versions|V78
B86|2026-07-30|the Android app retained the unrelated `Sayaç Kaç Net` label after adopting the Vidi Firebase identity|V79
B87|2026-07-30|the Docker context excluded the dashboard artifact after CI downloaded it, so the proxy verification image could not copy its required frontend output|V80
B88|2026-07-30|the branding regression test checked only the default Android resources and missed the stale Turkish installed-app label|V85
B89|2026-07-31|the isolated PostgreSQL container dropped the ownership and identity-switch capabilities required to initialize a fresh named volume|V86
B90|2026-07-31|the Admin image copied a CRLF entrypoint from a Windows checkout and Dash rejected its shell options before migrations ran|V73
B91|2026-07-31|PostgreSQL initialized with a minimal capability set but could not traverse or chmod its postgres-owned volume on the next start|V86
B92|2026-07-31|Day 2 builds reused production GHCR image tags and could replace the developer's local production images|V87
B93|2026-07-31|the development script leaked its PostgreSQL volume override into the caller's PowerShell environment|V87
B94|2026-07-31|the merged development model left production proxy and certificate services enabled and retained production-only volume names|V87
B95|2026-07-31|development initialization reused the production environment file and could connect the demo to non-local endpoints or databases|V88
B96|2026-07-31|the root proxy build context admitted uncommitted Firebase client and Admin credential files|V89
B97|2026-07-31|the rendered-Compose regression kept its temporary env file open and Docker could not read it on Windows|V87
B98|2026-07-31|PowerShell native argument marshalling corrupted a multi-line shell command used to validate the development CA pair|V82
B99|2026-07-31|PowerShell's culture-sensitive env-key regex rejected capital `I` under Turkish locale and appended duplicate Day 2 settings on every initialization|V88
B100|2026-07-31|CI path filters omitted several Day 2 contract inputs and allowed direct master regressions to bypass its cross-file test|V90
B101|2026-07-31|an inherited `COMPOSE_PROFILES` value could activate services deliberately excluded from the Day 2 model|V87
B102|2026-07-31|the rendered-Compose regression required a newer Compose option than the development script's declared compatibility floor|V90
B103|2026-07-31|a caller-provided `DAY2_ENV_FILE` could override the dedicated local env path despite the script's `--env-file` argument|V88
B104|2026-07-31|fresh Android enrollment never requested notification permission and later monitoring startup ignored permission denial|V91
B105|2026-07-31|urgent lock notifications lacked a content-intent fallback and the demo overclaimed full-screen behavior while the device was in use|V91,V94
B106|2026-07-31|enrollment and Firebase token refresh could wait up to the periodic-work interval before registering heartbeat and push readiness|V92
B107|2026-07-31|Android lock commands used normal-priority data delivery and reported success before the asynchronous Firebase send completed|V92
B108|2026-07-31|app reopen did not resume a consented VPN and a null VPN interface was reported as running|V93
B109|2026-07-31|Android Private DNS or browser Secure DNS could bypass the scoped VPN and make the DNS acceptance step nondeterministic|V95
B110|2026-07-31|the machine-default JDK 25 failed before Android compilation while the project verification toolchain required JDK 17|V96
B111|2026-07-31|server reset left a persisted emulator identity pointing at a fresh database without documenting explicit client cleanup|V97
B112|2026-07-31|cold-start heartbeat work could race the asynchronous API identity cache and omit the persisted device authentication header|V92
B113|2026-07-31|Android CI built SDK-gated Day 2 permission and notification changes without running Android lint|V98
B114|2026-07-31|the live Day 2 smoke documented a public gateway health probe that the development gateway did not expose|V99
B115|2026-07-31|rebuilding Core assigned it a new Docker address while the long-running development gateway retained the old address and returned 502 for WebSocket upgrades|V100
B116|2026-07-31|Firebase Admin used a credential token source without supplying its project ID, so the real messaging client could not initialize|V101
B117|2026-07-31|Android received and persisted the real unlock command but the full-screen lock remained visible because dismissal depended only on a transient broadcast|V102
B118|2026-07-31|the scoring advisory-lock cast forced a reused device parameter to text and live PostgreSQL rejected the UUID comparison|V103
B119|2026-07-31|the development Compose overlay used Docker-specific YAML tags that the repository YAML hook could not parse|V104
B120|2026-07-31|the Day 2 Admin regression module left Ruff import sorting and Ruff formatting in conflict around a module-level path constant|V105
B121|2026-07-31|the new Firebase missing-project error began with a capital letter and failed Core Staticcheck in CI|V106
B122|2026-07-31|the Day 2 regression still required the Docker-specific Compose tags after the overlay was converted to standard YAML|V104
B123|2026-07-31|list-form development env files merged production .env back into the Compose model and failed on a clean CI checkout|V104
B124|2026-07-31|scalar env_file values also merged across Compose layers, so the clean checkout still tried to load production .env|V104
B125|2026-07-31|Android 15 activated Device Admin but returned a non-OK activity result, so enrollment stopped before the network request|V117
B126|2026-07-31|the Day 3 runbook split the Chrome Secure DNS prerequisite across Markdown formatting and line wrapping, so the required operator check was not explicit|V118
B127|2026-07-31|new Day 3 Admin files were lint-clean but had not been normalized by the repository Ruff formatting hook|V119
B128|2026-07-31|Android command readiness checked only the push token, so a missing Firebase client could mutate desired state before returning a delivery failure|V120
B129|2026-07-31|asynchronous device audit goroutines dereferenced the mutable global database pool after handler tests restored it|V121
B130|2026-07-31|parallel WebSocket broadcast tests replaced and restored the same process-global internal API key, causing nondeterministic 401 responses|V122
