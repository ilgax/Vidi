§G
G1: Fix confirmed audit defects with obvious intended behavior; no product-policy guesses.
G2: Production backup supports 6h RPO, 4h RTO, 30d rolling, 12 monthly.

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
C11: Production stores only age recipient; verifier + offline recovery hold private identity.
C12: R2 retention server-side; runtime backup job never prunes objects.
C13: Windows shell verification uses Git Bash when WSL bash unavailable.
C14: Module verification runs from module test root.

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
V24: Snapshot includes validated custom dumps for app + NanoMDM DBs, globals, manifest, checksums, recovery config.
V25: Snapshot encrypted with age before upload; production has no age private identity.
V26: Rolling/monthly R2 keys unique + immutable; first monthly snapshot idempotent; runtime never deletes.
V27: Missing config, dump, archive, encrypt, upload, or checksum error fails job, pings failure, cleans temp.
V28: Restore refuses non-empty targets unless explicit override.
V29: Weekly isolated verifier decrypts + restores both DBs, checks schemas/data/FKs, uses read-only R2 credentials.
V30: R2 rolling lock/lifecycle = 30d/31d; monthly = 366d/370d; incomplete multipart = 1d.
V31: Persistent systemd timer runs at 00:15/06:15/12:15/18:15 UTC, prevents overlap, bounds run to 1h.
V32: Backup rclone remote config works inside the read-only non-root backup image without relying on a writable home config.
V33: Backup state/output mounts are made writable before backupctl drops to UID 1000.
V34: Core-owned teacher routes (`devices`, `blocks`, `alerts`, `maintenance`) proxy to Core; all other `/api/teacher/*` routes proxy to Admin.
V35: Tagged Android releases publish a secrets-signed release APK with the production API URL; signing failure blocks images, release publication, and production deployment.
V36: DNS accepts no traffic until PostgreSQL connects and the initial block map loads; later refresh failures retain the last valid map.
V37: Android starts the DNS-only VPN only after enrollment succeeds and the signed device identity is persisted.
V38: Proxy container health uses an internal HTTP endpoint that does not redirect or require public TLS validation.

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
T20|.|move proxy to unprivileged Nginx runtime|V20,I.proxy,I.compose
T21|x|default configured timezone + valid weekdays for schedules|V21,I.web
T23|x|align NanoMDM client URL with Compose service DNS|V22,I.compose,I.admin,I.core
T24|x|route public monitored DoH to DNS service|V23,I.compose,I.proxy
T22|.|run final verification for approved decision scope|V18,V19,V20,V21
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
