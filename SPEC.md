§G
G1: Fix confirmed audit defects with obvious intended behavior; no product-policy guesses.
G2: Production backup supports 6h RPO, 4h RTO, 30d rolling, 12 monthly.
G3: Provide a repeatable local Android teacher-to-device demo with real Firebase delivery.
G4: Harden the Android demo with observable protection health and server-authoritative lock recovery.
G5: Add teacher-pulled Android foreground-usage snapshots and scoped category DNS filtering without continuous surveillance.
G6: Ship Vidi Android v1.0.7 as a production-ready signed APK backed by healthy public services and truthful best-effort protection.
G7: Detect full Android user switches during active Vidi monitoring and give teachers durable, reviewable evidence without privileged user enumeration or switch prevention.
G8: Ship Android through both the existing direct signed-APK path and Google Play AAB/Internal Testing, with production Play Integrity activation and foreground-only remote update policy while keeping Integrity informational.
G9: Ship production-quality Android per-app blocking through Usage Access and a Vidi-owned application overlay while preserving the unmanaged-device and DNS-only boundaries.
G10: Extend PR #31 with observable, authenticated Android VPN resilience without changing consent, routing, enrollment, or authorized-stop semantics.

§C
C1: Current working tree only; preserve unrelated `.serena/`.
C2: Only the primary agent may create signed conventional commits, push, tag, publish, or deploy; implementation threads do none of those actions.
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
C18: Screen time is Android-only, today-only in the configured school timezone, teacher-triggered, aggregate-only, limited to 200 packages/256 KiB, and retained as one latest snapshot for 24h.
C19: Category filtering uses all 18 stable Block List Project feeds, defaults every category off, embeds a pinned reviewed dataset, and never downloads policy data in production runtime.
C20: Day 4-5 excludes iOS usage APIs, usage-history charts, category schedules, automatic locks, automatic feed merges, tags, publication, deployment, and production contact.
C21: Vidi uses the existing direct signed-APK distribution alongside Google Play AAB distribution to the internal testing track; Device Owner provisioning remains excluded.
C22: Production readiness changes no existing Android/Core/DNS API wire shape and supports the declared Android 13/API 33 through API 35 fleet.
C23: The user explicitly selected the legacy focus artwork, including its visible stock watermark, for the Android focus and lock screens in every build; the Android-required small notification icon remains a monochrome glyph.
C24: The user selected `C:\Users\ilgax\Downloads\file.enc`, a JPEG containing the black-and-gold Ümit YILMAZ crest, as the Android adaptive, round, and legacy launcher icon in every build.
C25: Android user-switch monitoring is detection-only on an unmanaged device; Device Owner, `MANAGE_USERS`, `CREATE_USERS`, accessibility, root, ADB helpers, user enumeration, switch prevention, and guaranteed detection while Vidi monitoring is absent remain excluded.
C26: Play Integrity is informational only; unavailable or negative verdicts never block enrollment, heartbeat, DNS/VPN, lock handling, FCM, or background workers.
C27: Remote Android update policy is authenticated, optional, and foreground-only: current >= latest is no-op, minimum <= current < latest is flexible, current < minimum is immediate, and invalid policy is a no-op.
C28: Direct APK signing, Play upload signing, Play Integrity runtime credentials, and Play publisher credentials remain distinct secret/configuration surfaces; no guessed production values are committed.
C29: Android per-app blocking uses Usage Access plus `TYPE_APPLICATION_OVERLAY` hosted by the existing Vidi VPN service; Device Owner, Profile Owner, AccessibilityService, package suspension, root, `QUERY_ALL_PACKAGES`, and a separate permanent foreground service remain excluded.
C30: New Android enrollment checks VPN, Device Admin, notifications, Usage Access, and overlay permission from actual returned settings state; existing enrollment remains valid and reports Usage Access and overlay health independently.

§I
I.compose: `docker-compose.yml` service networks, commands, health dependencies.
I.admin: `services/admin` HTTP/auth/passkey, persistence models, and container startup.
I.core: `services/core` enrollment, scoring, MDM, profile generation, and authenticated app-policy/check-in APIs.
I.dns: `services/dns` DoH cache and block refresh.
I.proxy: `services/proxy/vidi.conf` edge TLS/proxy headers.
I.web: `dashboard` auth, FCM worker, schedules.
I.android: `android` DNS forwarding, timed lock lifecycle, and Usage Access/overlay app blocking.
I.ci: `.github/workflows` verification gates.
I.backup: `scripts/backupctl` create/verify/restore CLI + backup image.
I.ops: systemd timers, R2 lock/lifecycle config, recovery runbook.
I.dev: local Compose gateway, PowerShell lifecycle CLI, Dashboard proxy, and Android emulator workflow.

§V
V1: `admin` and `postgres` share a Compose network.
V2: NanoMDM receives expanded secrets; webhook verification accepts upstream Base64 HMAC.
V3: NanoMDM proxy certificate header uses URL-escaped PEM.
V4: Production proxy names/certificate paths match `panel.umitylmz.com` and `mdm.umitylmz.com`.
V5: Failed Admin migrations prevent Uvicorn startup.
V6: Repeated passkey registration start replaces the prior challenge without unique-key failure.
V7: Enrollment token consumption succeeds iff a device row is inserted.
V8: Generated mobileconfig XML escapes user-controlled text.
V9: Alerts v2 allows at most one unresolved incident per logical deduplication key under concurrent observations; separate reliable conditions may coexist on one device and share a root.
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
V103: Incident creation uses typed UUID parameters, transaction advisory locking and an active-key partial unique index; score thresholds do not drive Alerts v2.
V104: Compose selects Day 2 environment files through a base-file parameter that defaults production to `.env`, keeping the development overlay standard YAML and clean-checkout renderable.
V105: Day 2 Admin regression tests remain clean under both Ruff import sorting and Ruff formatting.
V106: Core Firebase initialization errors follow Go Staticcheck error-string conventions.
V107: Authenticated Android check-ins may report normalized VPN, Device Admin, notification, full-screen-intent, and system Private DNS health; absent health remains backward compatible and never clears prior state.
V108: Android protection-health persistence emits separate typed incidents from reliable reported signals, with per-type timing, severity and recovery evidence.
V109: After Alerts v2 cutover, scoring and legacy alert writers cannot create current alerts or visible pushes; protection and recovery behavior remains independent.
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
V123: Android reports optional Usage Access health as `allowed|denied|unknown`; omission remains backward compatible, denial degrades protection, and returning from Settings triggers health refresh.
V124: A teacher may create at most one unexpired screen-time request for an owned device; it persists before delivery, expires after 10m, and missing/failed Firebase remains `202 pending_reconciliation` for heartbeat recovery.
V125: Firebase and every heartbeat carry the complete pending request; Android schedules unique work by request ID and device completion is idempotent across duplicate delivery, restart, and reconnect.
V126: Android uploads only positive per-package foreground aggregates for the server-provided school-day range, excludes Vidi/system-controller packages, never uploads raw events, and enforces 200-package/256 KiB bounds.
V127: Locked/offline collection retries only until request expiry, denied Usage Access reports `permission_denied`, and no app usage is collected without a pending teacher request.
V128: Screen-time reads enforce teacher ownership, retain only the latest completed snapshot for 24h, and WebSockets broadcast summary/status only while app rows remain behind the authenticated API.
V129: The category catalog exposes all 18 stable categories grouped as Security, Content, Social, and Privacy; teacher-wide policy is `on|off`, student policy is `inherit|on|off`, and every default is off.
V130: Explicit domain rules support `block|allow`; the longest suffix wins, equal suffix prefers a direct developer student override then a teacher student override then the owner's global rule, and explicit action wins over category matching. Equal-priority domain records use newest creation time then row ID without rejecting the policy snapshot.
V131: DNS policy matches normalized full query names and parent suffixes; a listed subdomain blocks itself and descendants but never its registrable parent.
V132: The DNS image contains a compact read-only BoltDB index generated from a manifest with pinned upstream revision, URL, SHA-256, domain count, and Unlicense attribution for every category.
V133: Production DNS performs no runtime category downloads, starts unhealthy when the embedded index is missing/corrupt, and runs within an explicit 256 MiB memory limit without silently bypassing enabled policy.
V134: Policy writes notify DNS through PostgreSQL `LISTEN/NOTIFY`; DNS atomically replaces only complete valid policy maps and retains the 1m database refresh as lost-notification recovery.
V135: Blocked DNS records preserve `manual` or every matching category ID through persistence, live events, history, and localized dashboard badges without changing unblocked-query behavior.
V136: A weekly workflow may propose a manifest-only feed update PR, never auto-merges, and requires explicit review override when any category count changes by more than 20%.
V137: Dashboard screen-time refresh uses WebSocket summary plus 3s authenticated polling fallback and represents waiting, reconnecting, denied, expired, failed, completed, and stale-prior-snapshot states.
V138: Day 4-5 verification covers migration downgrade, Android API 33-35, Core/Admin/DNS/Dashboard, both Compose models, encrypted recovery, rollback, DNS resources, proxy regression, and real API 35 emulator acceptance without production contact.
V139: Boundary regressions use otherwise valid payloads so the asserted size, count, or expiry limit is the first failing condition and cannot be masked by unrelated syntax validation.
V140: Every T63 Alembic constraint and index is mirrored in SQLAlchemy model metadata, and regression coverage rejects migration/autogeneration drift.
V141: Android verification pins a supported JDK 17 runtime explicitly when the host default is newer than the repository AGP/Gradle toolchain; an unsupported host JDK must fail before application compilation and must not drive source compatibility changes.
V142: Every T63 Android policy helper and worker compiles against API 33-35 with platform constants referenced from their declaring Android type, and any early-return control flow uses a block body covered by the Android compile gate.
V143: Android platform calls above minSdk 33 are guarded by the real runtime `Build.VERSION.SDK_INT` so lint can prove reachability and injected test values cannot enable an unavailable API.
V144: Android excludes only actual `CATEGORY_HOME` launcher packages from screen-time aggregates; ordinary apps with `CATEGORY_LAUNCHER` icons remain reportable and no broad launcher visibility query is declared.
V145: Usage Access `unknown` is never reported to Core as `permission_denied`; a runnable request retries until the state becomes readable or the request expires, while only a confirmed denial reports immediately.
V146: Android persists a bounded recency-ordered ledger of completed screen-time request IDs so duplicate delivery is suppressed without unbounded local metadata growth.
V147: A confirmed Usage Access denial is uploaded as soon as the request has network connectivity even when the device is locked; lock state prevents collection, not the permission-only result.
V148: The pinned category feed parser deterministically skips individual invalid, IP, wildcard, URL, underscore, and single-label candidates while a source hash/count mismatch still fails the dataset build.
V149: Category feed normalization and index construction use O(n log n) sorting or better per feed; verification of the pinned multi-million-domain dataset must not contain quadratic list operations.
V150: The verified compact category index artifact is at most 256 MiB after deterministic Bolt compaction, and image construction fails before publication when the pinned dataset exceeds that ceiling.
V151: DNS builds a complete policy snapshot from sequentially consumed result sets inside one read-only repeatable-read transaction; no second pgx query starts while prior rows are open, and the last valid snapshot remains installed if either query, scan, or commit fails.
V152: Category index construction is bounded-memory inside the production Docker builder and does not retain the multi-million-domain union or per-suffix category maps in Go heap; the image build must complete under the normal local/CI builder limit.
V153: Core category responses expose the exact pinned DNS dataset version, upstream revision, immutable feed URL, SHA-256, count, and license for each catalog entry from compile-time generated metadata, with a repository drift test against the canonical DNS manifest.
V154: DNS applies student-scoped domain and category policies by the selected student even when a dev created the override; direct developer overrides win over teacher overrides for the same policy key, and removal restores the teacher rule. Teacher-wide policy applies only to that teacher's students. Category ties use newest update then row ID, dashboard effective modes match DNS while preserving the caller's editable rule, and no legacy block cache may interpret an explicit `allow` rule as a block.
V155: The authenticated Admin DNS history schema exposes nullable `block_reason` and `block_categories` from persisted records so category attribution survives beyond the live WebSocket event while legacy rows remain compatible.
V156: Production and Day 2 gateways route `/api/teacher/categories` to Core alongside the other Core-owned teacher policy endpoints; the broader Admin teacher route must never capture it.
V157: Core embeds the IANA timezone database so the configured school timezone defines the immutable screen-time day range even in the minimal runtime image; it may not silently fall back to UTC for a valid zone.
V158: The headless Day 4-5 emulator smoke completes its denial, repair, offline reconciliation, and pull-only checks within the standard two-minute command budget and restores Usage Access plus per-app networking in a `finally` path.
V159: Android derives foreground duration from `UsageEvents` bounded to the server-provided range, carries pre-range foreground state into the boundary, closes open sessions at the range end or shutdown, and tests real API 33-35 event constants rather than asserting a numeric SDK range tautology.
V160: The final staged Day 4-5 scope is canonical under repository pre-commit formatters; hook rewrites are reviewed, restaged, and reverified before the signed commit is created.
V161: Every intentional Go blank import carries an inline purpose comment accepted by the repository's `revive` CI configuration.
V162: The Docker-hosted development dashboard polls its bind-mounted source so committed locale and UI changes cannot remain hidden behind stale Vite modules; English and Turkish expose every category name and mode used by DNS views.
V163: Every live DNS category badge is separated from its allowed/blocked status badge by at least Tailwind `gap-2` in Home, student, and device views.
V164: Every supported dashboard locale defines the device-detail student breadcrumb so the enrolled-device drill-down renders a visible localized return link without an i18n warning.
V165: Device-detail breadcrumbs label the owning student from the API's `name` and `surname` fields, falling back to the student ID instead of rendering an empty link.
V166: DNS chart windows are bounded by the configured school timezone: `today` returns the complete zero-filled local-calendar day in hourly buckets, while `7d` returns zero-filled local-calendar-day buckets for the current day plus the prior six days; query counts remain cut off at `generated_at`.
V167: Every chart aggregate and top-domain row uses one captured `through_log_id` cutoff; `range_end` is the exclusive school-calendar period boundary while `generated_at` is the query cutoff, so dashboard WebSocket events above the ID cutoff but inside the active period are reapplied immediately after fetches and a one-minute refresh reconciles drift.
V168: DNS block breakdown counts every blocked query exactly once: an explicit manual rule wins even when category metadata is present, otherwise the first stored known category is primary, and missing or unknown metadata is `other`; breakdown counts equal the blocked total.
V169: Optional chart aggregation preserves the existing DNS statistics response, device/student filters, teacher ownership, dev visibility, rate limit, and non-chart callers; `window` rejects simultaneous `since` or `until` values.
V170: Device screen-time graphs use only the latest teacher-requested aggregate snapshot, show the eight longest entries plus an `other_apps` remainder, retain the exact application table, render positive sub-minute usage as less than one minute instead of zero, and never imply history or continuous collection.
V171: Dashboard charts are native responsive SVG with English/Turkish labels, light/dark styling, keyboard-accessible exact-value tooltips, text/table equivalents, visible focus, empty states, and reduced-motion behavior without a production chart dependency.
V172: Overview range changes update totals, activity, breakdown, and top domains together; chart legend and segment selections filter the bounded live DNS buffer while paused-table state never pauses aggregate updates.
V173: DNS activity lines use shape-preserving cubic interpolation that passes through every exact bucket value without overshoot, crossing the baseline, or changing tooltip hit targets.
V174: The local pre-commit Ruff hook and GitHub Admin lint workflow pin the same Ruff release so staged Python verification enforces the exact CI rule set.
V175: DNS chart tests that assert fixed school-calendar buckets freeze the chart clock explicitly and cannot depend on the host's current date or midnight rollover.
V176: Admin analytics extract dynamically labelled SQLAlchemy row values through an explicitly typed boundary, and publication verification runs `mypy app/` before push.
V177: Cross-file dashboard contract tests assert rendered behavior markers without coupling to a Vue template's local loop-variable name.
V178: The `today` DNS activity visualization exposes only buckets whose start is at or before the latest authoritative query cutoff; accepted live events may advance that cutoff, future zero-filled buckets remain in the API contract but not in chart geometry, tooltips, ticks, or the screen-reader series, and `7d` remains unchanged.
V179: DNS activity renders `allowed` and `blocked` as independent exact series on one deterministic finite scale; each legend label, line, tooltip, focus target, and screen-reader value maps to its named field, never to a stacked total boundary.
V180: Home uses the shared flat dashboard surface system with semantic state color only; Home analytics contain no gradient backgrounds, SVG glow filters, decorative chart shadows, or persistent point markers, while light/dark contrast, visible focus, reduced motion, and 390/768/1280 responsive layouts remain usable.
V181: DNS block breakdown renders one proportional flat-color bar plus a ranked list whose count and percentage derive from the same normalized items; each row preserves the existing exact breakdown-selection filter contract and keyboard behavior.
V182: Every dashboard user-facing label, tooltip, placeholder, accessibility name, confirmation, and status is sourced through i18n with matching English and natural Turkish values; brand names, user data, domains, platform identifiers, and protocol acronyms remain literal.
V183: Every live product-name surface across Dashboard, passkey authentication, Android, MDM profiles, and Core notifications uses exactly `Vidi`; the legacy `Sayaç Kaç Net` name and `sayackacnet` filename stem remain only in immutable specification history.
V184: Production serves the dashboard and Android API at `https://panel.umitylmz.com` and MDM at `https://mdm.umitylmz.com`; proxy names, certificate paths, CSP, WebAuthn, CORS, WebSocket origins, Android release URL, tests, and operations contain no live legacy public hostname.
V185: Android compares and persists lock content, locked-until, and last-applied monotonic revision in one serialized DataStore transaction; concurrent heartbeat and Firebase delivery cannot regress or partially apply desired state.
V186: A running lock activity observes the complete authoritative stored snapshot, replaces its content and expiry job on newer revisions, and an old expiry callback cannot clear a newer lock.
V187: VPN revocation preserves enrollment, never auto-locks, immediately schedules one heartbeat, and presents one localized repair notification consistent with unmanaged best-effort protection.
V188: Leaving enrollment prevents late CameraX binding and releases every camera use case, barcode scanner, and executor exactly once; manual-token enrollment keeps camera hardware optional.
V189: After boot and user unlock, an enrolled consented device resumes the DNS-only VPN and reports health; missing consent or an OS start restriction produces a repair notification without claiming monitoring is active.
V190: The v1.0.7 release has complete Vidi launcher assets, Turkish fallback plus English resources, no hard-coded user-facing Android text, supported API-35 build tooling on JDK 17, and no release cleartext exception.
V191: Every release artifact has validated tag/version/code, Firebase package, non-debuggable manifest, production URL, signature certificate, and SHA-256; debug URLs, placeholder Firebase data, legacy public domains, or an invalid signature fail publication.
V192: A tagged release completes verification, immutable image publication, approved production deployment, public smoke checks, and manual signed-APK acceptance before GitHub Release publication.
V193: Production WebAuthn and browser trust use `RP_ID=panel.umitylmz.com` with exact HTTPS RP/CORS/WebSocket origins; hostname migration documents password re-login and passkey re-registration.
V194: The production signing certificate is backed up, valid beyond 2033-10-22, and registered with `dev.ilgax.vidi` for Android Developer Console full distribution before public APK publication.
V195: Signed-release acceptance covers the Android 13/API 33 minimum and API 35 Google Play tablet install, enrollment, monitored DNS, protection repair, Firebase lock replacement/unlock, offline reconciliation, screen-time pull, category policy, process death, and reboot recovery against the public gateway.
V196: Every bundled Android visual remains below the repository's 500 KiB per-file limit; the explicitly user-selected focus artwork is the documented exception to the prior originality and visible-watermark release requirement.
V197: The Android status screen shows the monitoring-start action only for an enrolled device whose VPN is disconnected; while monitoring is active, the green status badge is the sole monitoring-active indicator.
V198: Every Android build uses the explicitly selected legacy focus artwork for status/lock visuals and the selected black-and-gold crest for adaptive, round, and legacy launcher icons; notification small icons retain the Android-compatible monochrome Vidi glyph.
V199: The selected launcher artwork keeps a 14dp horizontal safe-zone inset and equal 28dp total vertical inset, shifted 4dp upward with 10dp top and 18dp bottom, so Android icon masks do not over-crop the crest and name.
V200: Android's DNS-only VPN blocks while its TUN interface is idle instead of polling, caches the enrolled device ID for DoH forwarding, and performs no unused DNS decode or per-query DataStore construction.
V201: While the DNS-only VPN service is active, Android dynamically registers one non-exported receiver for `ACTION_USER_BACKGROUND` and `ACTION_USER_FOREGROUND`; it unregisters with the service and no manifest receiver observes user switches outside active monitoring.
V202: Android persists each full-user background transition before delivery as a UUID-keyed open interval and closes it on foreground return; duplicate, reversed, or restarted delivery cannot duplicate or corrupt an interval, and same-boot duration uses monotonic time while reboot falls back to nullable duration.
V203: On API 31+, VPN startup and every heartbeat reconcile persisted state with `UserManager.isUserForeground()` and synthesize a `state_check` transition only when the authoritative state differs; older APIs report `unknown` when no broadcast establishes state.
V204: Android retains at most 64 local user-switch events, uploads the oldest 10 with every check-in, never discards an open interval, reports overflow through `user_switch_dropped_count`, and clears only server-acknowledged closed events while retaining an acknowledged open event until its close is acknowledged.
V205: Check-ins accept optional `android_user_state`, up to 10 strictly validated `user_switch_events`, and a nonnegative `user_switch_dropped_count` within an 8 KiB body; old clients and servers remain compatible, and responses optionally return `user_switch_ack` with `committed_event_ids` plus `accepted_dropped_count`.
V206: Core commits device-owned user-switch events, summary and overflow totals transactionally; (device_id, client_event_id) remains idempotent. After commit, observed current user state feeds the incident engine and is also reconciled from durable device state.
V207: User-switch acknowledgement does not resolve an incident. Reported foreground return starts the stability window; a later background state records recurrence. Closed historical intervals do not fabricate a currently active switch.
V208: Core retains open user-switch intervals and deletes closed intervals 30 days after their last server report; hourly cleanup clears stale summary timestamps only when no retained event supports them.
V209: `GET /api/teacher/devices/{id}/user-switches` enforces teacher ownership, defaults to 20 and caps at 100 records, and returns `android_user_state`, `last_switch_at`, `last_return_at`, `last_reported_at`, `dropped_count`, `switch_count_30d`, and recent `events` without exposing another Android user identity or device user count.
V210: WebSocket android_user_switch events retain summary-only device history. Alerts v2 uses owned incident details and acknowledgement, with natural Turkish and English presentation and no arbitrary manual resolution.
V211: User-switch detection records only full-user foreground/background transitions, client event IDs, timestamps, optional duration, source, and overflow count; it does not infer target identity, enumerate accounts, inspect profiles, or claim detection when the VPN service was not running.
V212: User-switch acceptance covers secondary-user switch and return, acknowledgement independent of recovery, recurrence, offline replay and restarts, without interpreting screen off, app backgrounding or work-profile changes as user switching.
V213: Android derives same-boot user-switch duration only from one stable OS boot identifier plus monotonic timestamps; wall-clock adjustment cannot change the identifier, and an unavailable or changed identifier yields nullable duration instead of a manufactured value.
V214: Replaying one committed user-switch check-in may refresh `last_reported_at` but cannot increment dropped count, create or recreate an alert, change retained history, or rebroadcast `alert`/`android_user_switch`; a return update never counts as a new interval.
V215: Release DEX endpoint inspection is binary-safe, emits a distinct failure reason for each contract, and cannot fail a valid match because an upstream pipeline process receives SIGPIPE.
V216: A workflow may record only checksum integrity unless API-33 and API-35 installation acceptance actually occurred; private-repository plan limitations cannot silently convert an automatic environment job into manual acceptance.
V217: A release-certificate mismatch reports the actual APK certificate SHA-256 because certificates are public, but never prints, decodes, or weakens the keystore, passwords, or expected secret value.
V218: Release endpoint inspection rejects Vidi-owned debug, placeholder, and legacy endpoints but does not reject dependency-owned loopback strings that cannot configure Vidi networking.
V219: Dashboard source-contract tests require dashboard-owned files in both a full checkout and the proxy's dashboard-only build context, while repository-wide surfaces are checked whenever those files are present.
V220: Production PostgreSQL drops all capabilities and adds back only the Day 2-proven entrypoint set required to own its data directory and switch to the unprivileged `postgres` user.
V221: NanoMDM database initialization independently waits up to 120 seconds for PostgreSQL readiness, then fails closed with a credential-free diagnostic instead of racing a recreated healthy dependency.
V222: Production DNS keeps its fail-closed category-index health probe but grants at least 60 seconds of startup grace so the pinned index can be validated on the 4 GB production host before Compose counts probe failures.
V223: Fresh DNS activity clears derived silent status and supplies actual recovery evidence for DNS absence incidents after the stability window. Failed iOS MDM lock construction, transport or enqueue remains pending reconciliation rather than success.
V224: The hidden Android developer panel uses only developer-local static text, has no `diagnostic_*` Android resources, and never closes automatically after denied authentication.
V225: The proxied panel accepts `CF-Connecting-IP` only from Cloudflare's complete published IPv4/IPv6 proxy ranges before rate limiting or forwarding to Core; direct clients cannot forge their scoring address.
V226: IP intelligence does not prove VPN permission loss or restoration. Legacy network-risk alerts remain read-only history after cutover and do not set current dashboard VPN suspicion.
V227: Core correlates every handled NanoMDM webhook from its check-in/acknowledgement identity fields, including nested `ids.id` and UDID, and routes an acknowledgement with a command UUID or raw command report through command-result processing; missing identity/report data returns non-2xx without false success.
V228: Tracked iOS lock/profile enqueue deduplicates within `(device_id, purpose, profile_identifier)` under one transaction-scoped advisory lock, so concurrent requests cannot create or send duplicate pending commands.
V229: Asynchronous Core work captures the handler's database pool in context before launch; background queries and writes use that captured pool rather than mutable global `db.Pool`.
V230: Repair-token lookup/rotation serializes per device in one transaction; reconciliation reuses the token embedded in the latest persisted Web Clip command and rotates only when no recoverable active token exists.
V231: Core dispatches every acknowledged command result from the persisted `mdm_commands.request_type`; response plists need not contain `RequestType`, and a response value cannot redirect follow-up handling.
V232: An acknowledged `ProfileList` result must contain the top-level `ProfileList` array and Apple `PayloadIdentifier`, `PayloadDisplayName`, `PayloadUUID`, and `PayloadVersion` fields; missing or malformed `ProfileList` fails closed without clearing inventory or claiming an empty list.
V233: A command row is durably `pending` before NanoMDM enqueue; enqueue failure may transition only `pending` to `failed`, acknowledgement may win that race, and terminal `acknowledged`/`failed` rows cannot be overwritten by late updates.
V234: Apple `BatteryLevel` is persisted only as a finite fraction in `[0,1]`; `-1`, null, absent, and legacy integer-percent values are unknown, while the dashboard displays valid fractions as percentages.
V235: Apple `PayloadVersion` is observed metadata only; Vidi reconciliation compares a separate desired revision and treats missing/stale observations conservatively.
V236: Repair-token hashes remain in `repair_tokens`; the active raw token may be recoverable from the latest persisted InstallProfile plist, older terminal Web Clip command bodies are scrubbed, and sensitive command storage is server-only and never logged or exposed through public APIs.
V237: A command result must match the tracked command's opaque NanoMDM enrollment identity, preferring pinned `ids.id` and rejecting missing or conflicting identity before any state or inventory mutation.
V238: Core handles `Acknowledged`, `Error`, `NotNow`, and `CommandFormatError` explicitly for command results; `NotNow` remains retryable, while `Idle` and unknown statuses with a command UUID are conservative terminal failures rather than retries or success, and UUID-less Idle is a heartbeat per V264.
V239: `RemoveProfile` commands contain `RequestType=RemoveProfile` and the documented `Identifier` only; they never emit `PayloadUUID`, including empty placeholders.
V240: The managed Web Clip does not use an undocumented `app-settings:` deep link; manual-action UI presents truthful Settings instructions and labels the action accordingly.
V241: NanoMDM v0.9.0 remains pinned and its management contract is verified as PUT raw-plist enqueue, Base64 raw webhook payload, nested `ids.id`/enrollment identity, APNs push behavior, and `NotNow` retry semantics; no POST enqueue fallback exists.
V242: Play Integrity credential selection prefers direct JSON, then path, then Base64; every selected Base64 payload must decode to valid JSON before client construction, and malformed credentials remain unavailable unless required startup fails.
V243: Android in-app update integration uses the Play Core 2.1.0 install-model update constants with the Activity Result intent-sender contract, and the app module must compile under the repository's supported JDK before release checks.
V244: Android embeds only the non-secret `PLAY_INTEGRITY_CLOUD_PROJECT_NUMBER`; debug/generic builds remain usable when it is absent, while every `bundleRelease` Play AAB build fails when it is blank and direct APK signing inputs remain unchanged.
V245: Core Play Integrity credential precedence is direct JSON, then file path, then Base64 JSON; `PLAY_INTEGRITY_REQUIRED=false` is the safe default, `true` fails startup on unavailable or malformed credentials without a Google startup request, and no credential is logged.
V246: Android Standard Play Integrity uses the existing request-hash and server-verdict contract, and every unavailable/negative outcome remains telemetry-only with no call-site gate on enrollment, check-in, DNS/VPN, locks, FCM, or background workers.
V247: Authenticated `GET /api/device/update-policy` reads deployment-owned Android latest release/version metadata and a dev-owned minimum from `system_settings`, defaults an absent minimum to `0`, and returns no policy rather than blocking when the latest is absent, settings are malformed, or minimum exceeds latest; dev-only teacher endpoints can read both values and update only the minimum with audit logging. The deployment-owned latest advances only after the matching configured Play publication and the production health gate succeed, and remains unchanged when Play publication is disabled.
V248: The Android update coordinator caches valid policy, queries the Play in-app update API only in the foreground, starts flexible or immediate flows according to the pure policy decision, resumes/retries interrupted flows, and never replaces the existing background protection work.
V249: Tagged release verification retains the direct signed APK, additionally stages a separately upload-signed AAB plus SHA-256, requires the public project variable and Play-only signing inputs for the AAB, and the gated publisher job uses only `play-internal`/`internal` with a distinct publisher credential; production waits for that exact publish job when Play is enabled and passes a false readiness signal when it is disabled.
V250: The Android release job's AAB availability output references the exact prerequisite step ID used by the workflow, so missing Play inputs fail the publication gate rather than silently bypassing it.
V251: The server-driven iOS/iPadOS enrollment contract supports only iOS 16+ and iPadOS 16+ because managed encrypted-DNS identity bootstrap uses `DNSSettings.PayloadCertificateUUID`; documentation and contracts must not claim iOS/iPadOS 15 support or a legacy authentication path.
V252: Asynchronous DNS log dispatch loads its callback atomically, so test substitution and worker delivery cannot race under the race detector.
V253: Core tests that trigger asynchronous Web Clip reconciliation wait for the worker to finish before restoring test hooks.
V254: App rules support teacher-wide, student-wide, and device-specific scope with `inherit`, `disabled`, and `configured` per rule field; effective resolution is device, then student, then teacher, and ownership is enforced for every scoped write/read.
V255: The Android app policy engine evaluates temporary block, always block, curfew, daily allowance, weekly allowance, then allowed; curfew overnight windows use the authoritative `school_timezone` start day and stronger blocks do not consume quota.
V256: Core check-in returns the final per-device app policy and monotonic revision; Android persists a policy only when its revision is newer and continues enforcing the last valid policy offline.
V257: Android per-app enforcement runs inside `VidiVpnService` with UsageEvents polling below two seconds while interactive, no active query loop without rules or while the screen is off, and a full-screen `TYPE_APPLICATION_OVERLAY` blocker with a launcher-only exit path.
V258: Block attempts are bounded and locally deduplicated by package/reason for approximately five minutes, uploaded only through authenticated check-in, inserted idempotently by `(device_id, client_event_id)`, and acknowledged only after persistence.
V259: Client-side protected packages include Vidi, SystemUI, the actual HOME resolver, Settings, recovery, permission-controller, and package-installer packages without blanket system-package exclusion; the manifest uses launcher queries without `QUERY_ALL_PACKAGES`.
V260: Daily and weekly quota accounting is persisted by school-timezone day/week buckets and advances only during allowed foreground time, using monotonic elapsed time rather than wall-clock deltas.
V261: DNS silence scoring and dashboard state share one effective warm-up deadline; iOS starts at the first successful non-null `management_ready_at` (legacy iOS rows are migration-backfilled from `enrolled_at`), Android remains enrollment-based, and no device is marked silent before that deadline; an explicit caller grace value is authoritative.
V262: iOS DeviceInformation resolves `appleHardwareModels` from Apple `ProductName`; known mappings win, unknown non-generic ProductName is preserved, useful ModelName/generic fallbacks are ordered deterministically, and retail `Model` is last resort only.
V263: iOS bootstrap suppresses a missing DeviceInformation/ProfileList report only when the durable inventory exists or a queued, pending, or `NotNow` command is in flight; acknowledged and failed commands do not suppress retry.
V264: An `mdm.Connect` acknowledge event is a command result only when `CommandUUID` is non-empty after trimming; Idle/raw-only events remain heartbeat check-ins and update check-in/scoring without command lookup.
V265: The first successful iOS TokenUpdate sets nullable `devices.management_ready_at` with `COALESCE`; later TokenUpdates do not reset it, and Android readiness behavior is unchanged.
V266: NanoMDM webhook source/proxy IP is never persisted as device `last_ip` or used for IP intelligence; canonical iOS network identity remains supplied by authenticated DoH check-ins.
V267: iOS app policy accepts only `always_block` and `temporary_block` for every rule mode; Android rule types and behavior remain unchanged.
V268: iOS MDM-inventory bundle identifiers remain actionable before their first policy rule, while Android retains its existing configured/effective-app filter.
V269: Native credential rotation is staged, not in-place: staging a pending credential never invalidates the current one; the app proves possession of the pending credential by authenticating, and only then does Core atomically promote pending → current and demote the old current into the previous-credential grace slot; a failed or delayed MDM delivery strands nothing and a removed device still fails closed.
V270: Plaintext native credentials exist transiently only inside credential-bearing MDM command bodies, and are scrubbed to a fixed placeholder once the command reaches `acknowledged` or `failed`; redaction is narrowly scoped to native credential-bearing purposes and never touches InstallProfile repair-token bodies or other non-native command plists.
V271: iOS bundle identifiers are validated against Apple's documented alphanumeric/hyphen/period character set (numeric-leading later components are legal) and remain fully separate from Android package validation in both Core and Dashboard.
V272: The native client reconciles policy on initial launch, on return to foreground, and on manual refresh with single-flight semantics, never auto-prompting Family Controls authorization; a missing managed configuration is surfaced as state rather than a crash.
V273: Always-on and lockdown observations come from the live VpnService; unavailable, failed, or five-minute-stale observations remain not_currently_verified with last values/time retained, and never invent a disabled incident.
V274: Missing-service, live-tunnel, lifecycle, worker and teacher recovery share one coordinator and its 2/5/15/30/60-second establishment backoff; every start revalidates enrollment, monitoring expectation, authorized dev stop and consent. Android foreground-start restrictions wait for a supported opportunity instead of a retry storm.
V275: Teacher Restart VPN is an ownership-checked durable request with one pending request per device, 60-second cooldown, five-minute expiry, signed-device command fetch/result delivery, and idempotent terminal results; FCM is only a content-free nudge and success requires a fresh active Vidi tunnel observation. Teacher nudges may use high priority with visible notifications, authenticated command fetch and a bounded callback start opportunity; ordinary nudges remain normal priority. Requested becomes Waiting for device after ten seconds.
V276: Three interruptions within ten minutes produce one existing-lifecycle incident; continued recovery uses bounded 2/5/15/30/60-second retry delays, including possible competing VPNs; ten continuously healthy minutes resolve the same episode. Brief reconnects do not clear history, and revoke alone is never competing-VPN or tampering proof.
V277: VPN operational diagnostics contain at most 32 recovery events and 32 interruptions, no browsing/DNS contents or credentials, and expose version/build/capability metadata. Teachers see actionable states; developer views expose the bounded technical history. No lockdown, full-tunnel routing, silent consent grant or Force Stop bypass is introduced.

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
T63|x|add on-demand screen time and category filtering|V123,V124,V125,V126,V127,V128,V129,V130,V131,V132,V133,V134,V135,V136,V137,V138,V139,V140,V141,V142,V143,V144,V145,V146,V147,V148,V149,V150,V151,V152,V153,V154,V155,V156,V157,V158,V159,V160,V161,C18,C19,C20,I.admin,I.core,I.android,I.dns,I.web,I.compose,I.ci,I.backup,I.ops
T64|x|repair development locale reload and DNS status badge spacing|V162,V163,I.web,I.dev
T65|x|restore localized and named device-detail breadcrumbs found by live browser audit|V164,V165,I.web,I.dev
T66|x|add premium DNS and screen-time analytics graphs|V166,V167,V168,V169,V170,V171,V172,I.admin,I.web,I.dev
T67|x|smooth DNS activity graph interpolation|V171,V173,I.web
T68|x|align local and CI Python verification|V174,V175,V176,I.admin,I.ci
T69|x|remove variable-name coupling from DNS badge regression|V177,I.web,I.ci
T70|x|hide future zero buckets in today's DNS activity graph|V166,V167,V171,V178,I.web
T71|x|redesign Home as a quiet data-first dashboard|V162,V163,V166,V167,V168,V169,V171,V172,V173,V178,V179,V180,V181,I.web,I.dev
T72|x|complete and normalize Turkish dashboard localization|V162,V164,V171,V182,I.web,I.dev
T73|x|replace legacy product branding with Vidi|V79,V85,V182,V183,I.web,I.admin,I.core,I.android,I.dev
T74|x|make Android lock persistence and active presentation monotonic|V185,V186,I.android
T75|x|harden Android camera, VPN-revocation, and boot lifecycle|V187,V188,V189,I.android
T76|x|prepare Android v1.0.7 packaging, localization, toolchain, and strict release networking|V190,V191,C21,C22,I.android,I.ci
T77|-|migrate production domains, WebAuthn, TLS, and release ordering|V184,V192,V193,V194,I.proxy,I.admin,I.core,I.ci,I.ops
T78|-|complete signed production Android acceptance without premature publication|V191,V192,V195,I.android,I.ci,I.ops
T79|x|hide the redundant active-monitoring action on Android|V197,I.android
T80|x|use the user-selected legacy focus artwork throughout Android focus and lock screens|C23,V196,V198,I.android
T81|x|use the user-selected black-and-gold crest for every Android launcher icon|C24,V196,V198,I.android
T82|x|fit the selected launcher artwork inside Android icon masks|V199,I.android
T83|x|minimize Android monitoring CPU, allocation, and storage-read overhead|V200,I.android
T84|x|persist and reconcile Android full-user switch intervals during active monitoring|V201,V202,V203,V204,V211,V213,I.android
T85|x|store, acknowledge, retain, and authorize user-switch history and alerts|V205,V206,V207,V208,V209,V211,V214,I.core
T86|x|add localized teacher user-switch status, history, alerts, and live updates|V207,V209,V210,I.web
T87|.|verify Android user-switch recovery, privacy, compatibility, and emulator acceptance|V201,V202,V203,V204,V205,V206,V207,V208,V209,V210,V211,V212,V213,V214,I.android,I.core,I.web,I.compose,I.dev
T88|x|allow production DNS category-index validation to finish before health failures count|V133,V222,I.compose,I.dns,I.ops
T89|x|correct iOS MDM wire protocol, command state, identity, revision, token, battery, and Web Clip semantics|V231,V232,V233,V234,V235,V236,V237,V238,V239,V240,V241,I.core,I.web,I.admin,I.compose
T90|x|add Play Integrity build/runtime configuration and credential validation|V242,V244,V245,C26,I.android,I.core
T91|x|add authenticated Android update policy and foreground Play update coordinator|V243,V247,V248,C27,I.android,I.core
T92|x|add APK and AAB release artifacts, internal publication gate, docs, and contract tests|V249,C21,C28,I.android,I.ci,I.ops
T93|.|perform external Play Console, Play Integrity, and physical-device acceptance|V246,V248,V249,I.android,I.ci,I.ops
T94|x|implement authenticated Android per-app policy resolution, offline Usage Access enforcement, overlay permissions/health, quota storage, attempt reconciliation, Apps dashboard controls, migrations, tests, and runbook|V254,V255,V256,V257,V258,V259,V260,C29,C30,I.admin,I.core,I.android,I.web,I.ci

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
B131|2026-08-01|the screen-time body-limit regression used malformed JSON and exercised syntax rejection before the intended size boundary|V139
B132|2026-08-01|DNS receipt cleanup dereferenced the mutable global database pool after its asynchronous launch|V121
B133|2026-08-01|T63 Alembic constraints and indexes were absent from SQLAlchemy metadata and could be dropped by future autogeneration|V140
B134|2026-08-01|the captured DNS cleanup helper omitted its explicit pgconn result-type import and failed Core compilation|V138
B135|2026-08-01|Android verification inherited host JDK 25, which AGP 8.3/Gradle 8.4 rejects before compilation|V141
B136|2026-08-01|new screen-time helpers used early returns in expression bodies and referenced a network capability through the wrong Android class, preventing Kotlin compilation|V142
B137|2026-08-01|the Usage Access checker guarded an API 29 call with an injected value rather than the runtime SDK, so lint could not prove API 26 safety|V143
B138|2026-08-01|screen-time exclusions queried `CATEGORY_LAUNCHER`, classifying ordinary launchable apps as launcher infrastructure and hiding their usage|V144
B139|2026-08-01|an unreadable Usage Access state was reported as a confirmed permission denial instead of retrying to expiry|V145
B140|2026-08-01|the Android completed-request ID set had no bound and would grow for the lifetime of an enrollment|V146
B141|2026-08-01|device-lock retry took precedence over a confirmed Usage Access denial even though reporting denial requires no usage collection|V147
B142|2026-08-01|the category-index builder retained an unused Bolt bucket handle and failed DNS compilation before feed verification|V138
B143|2026-08-01|one invalid underscore hostname in a pinned upstream feed aborted the entire dataset instead of being rejected as an individual candidate|V148
B144|2026-08-01|the feed parser used insertion sort on multi-million-domain lists and timed out with quadratic build-time work|V149
B145|2026-08-01|the Windows DNS formatting command passed an unexpanded Go wildcard and failed before formatting source files|V138
B146|2026-08-01|the first real Bolt build retained 512 MiB of growth slack and exceeded the DNS container memory limit before compaction|V150
B147|2026-08-01|DNS opened the category query on a pgx transaction before consuming the domain-rule rows, leaving the single transaction connection busy and preventing a real policy refresh|V151
B148|2026-08-01|the production DNS image/resource exercise could not reach the Docker Linux engine because no local daemon was running|V138
B149|2026-08-01|the category-index builder retained the full multi-million-domain union and nested category maps in Go heap and was killed for memory exhaustion during the production Docker build|V152
B150|2026-08-01|Core returned placeholder category dataset metadata instead of the exact revision, immutable URL, hash, and count embedded in the DNS image|V153
B151|2026-08-01|the existing Core category contract test still called the removed zero-argument placeholder metadata helper and failed compilation after the pinned metadata API was introduced|V153
B152|2026-08-01|the generated Core metadata copied the redirect feed SHA-256 with an extra trailing character and drifted from the canonical DNS manifest|V153
B153|2026-08-01|host Admin verification could not import the app because the host Python environment lacked the declared bcrypt dependency|V138
B154|2026-08-01|the Admin runtime image excluded test sources, so in-container pytest targeted a directory that was intentionally absent|V138
B155|2026-08-01|a Docker Desktop bind mount reused host Python cache filenames, making a repository-layout test see a Windows path inside the Linux verification container|V138
B156|2026-08-01|the disposable Admin test container copy targeted a parent directory that had not yet been created inside the container|V138
B157|2026-08-01|the Admin runtime image correctly denied creation of a root-level test workspace to its unprivileged user|V138
B158|2026-08-01|the disposable Admin container contained only the Admin subtree and no Docker CLI, so repository-wide deployment and Day 2 tests could not resolve their required checkout files or Compose renderer|V138
B159|2026-08-01|the first temporary Admin environment inherited host Python 3.11 and could not parse the repository's required Python 3.12 generic syntax|V138
B160|2026-08-01|Admin verification launched from the repository root loaded unrelated Day 2 environment keys and Pydantic rejected them before test collection|V138
B161|2026-08-01|DNS policy joins ignored dev-created student overrides and the legacy block cache loaded explicit allow rows as blocks when the new snapshot did not mask them|V154
B162|2026-08-01|the Day 2 Compose override was rendered alone even though it intentionally inherits service images and build contexts from the production base file|V138
B163|2026-08-01|Admin persisted DNS block metadata but its authenticated history response schema discarded both the reason and category IDs|V155
B164|2026-08-01|the dashboard showed category attribution only on device history while Home and student live DNS rows still reduced categorized blocks to a generic blocked badge|V135
B165|2026-08-01|both gateway configurations omitted the new Core-owned categories path from the teacher route matcher, so the broader Admin route would return 404|V156
B166|2026-08-01|the Day 4-5 live smoke assumed the login token used the standard data envelope even though the OAuth-compatible login response is top-level|V138
B167|2026-08-01|the first Day 4-5 smoke used a nonexistent nested enrollment-token path and could leak a disposable student when setup failed before returning its ID to the outer cleanup|V138
B168|2026-08-01|the minimal Core image lacked IANA timezone data, so valid Europe/Istanbul school-day requests silently fell back to UTC|V157
B169|2026-08-01|the first headless emulator acceptance run completed every assertion but exceeded the two-minute command wrapper before its final cleanup could exit|V158
B170|2026-08-01|setting only Gradle's daemon Java home still launched the wrapper with unsupported host JDK 25, so Android verification failed before application compilation|V141
B171|2026-08-01|the Android collector used interval-expanded `queryUsageStats` buckets and its claimed API 26-35 event test was a tautology, so school-day boundaries were not exact and no event path was exercised|V159
B172|2026-08-01|the first signed-commit attempt reached the repository hooks and Ruff reformatted three staged Python files, so the commit stopped before the canonical formatter output was restaged|V160
B173|2026-08-01|running pre-commit across every repository file surfaced unrelated legacy Ruff violations and broadly reformatted eleven out-of-scope Admin files; those hook-created edits were discarded and final hooks were scoped to the staged change|V160
B174|2026-08-01|GitHub's Core golangci-lint rejected the intentional timezone-data blank import because `revive` requires an inline purpose comment|V161
B175|2026-08-01|Docker Desktop bind-mount changes were visible inside the dashboard container but Vite kept serving its pre-Day-4 locale module, while live DNS category and status badges used only `gap-1`|V162,V163
B176|2026-08-01|the device-detail view requested an undefined breadcrumb key, leaving its student return link blank and emitting an i18n warning|V164
B177|2026-08-01|the device-detail breadcrumb read a nonexistent student `email` field even though the API returns `name` and `surname`, producing an empty owner link|V165
B178|2026-08-01|DNS chart `range_end` equaled snapshot generation time, so WebSocket queries arriving seconds later appeared in the live table but not the graph until periodic reconciliation|V167
B179|2026-08-01|live DNS reconciliation classified a manual block with category metadata as a category even though the authoritative aggregate gives explicit manual rules precedence|V168
B180|2026-08-01|positive sub-minute screen-time data rendered as `0m` beside a nonzero percentage, making the chart look internally contradictory|V170
B181|2026-08-02|local pre-commit pinned Ruff 0.11 while GitHub pinned 0.16, allowing four Admin lint violations into the signed analytics commit|V174
B182|2026-08-02|the timezone-grouping regression hard-coded an August 1 bucket while the endpoint used the real current day, so it failed after local midnight|V175
B183|2026-08-02|focused Admin verification omitted GitHub's Mypy stage, leaving dynamically labelled SQLAlchemy analytics rows inferred as generic objects or method names|V176
B184|2026-08-02|the DNS badge regression required the old Vue loop variable `l`, so a behavior-preserving refactor to `log` failed the full Admin suite|V177
B185|2026-08-02|the dashboard plotted the backend's complete zero-filled 24-hour contract, presenting future `today` buckets as elapsed empty activity|V178
B186|2026-08-02|Home analytics layered gradients, glow filters, decorative shadows, permanent dots, and pill-heavy controls over the data hierarchy, making the page visually generic and noisy|V180
B187|2026-08-02|the activity legend labelled the red series `Blocked` while its stroke followed the stacked total boundary instead of the blocked count|V179
B188|2026-08-02|dashboard templates retained hard-coded English tooltips, action titles, sample placeholders, and inconsistent Turkish terminology outside the locale contract|V182
B189|2026-08-02|browser, PWA, passkey, MDM, and notification surfaces retained the unrelated `Sayaç Kaç Net` brand after Android adopted `Vidi`|V183
B190|2026-08-02|heartbeat and Firebase paths compared lock revisions before separate DataStore writes, allowing an older concurrent command to overwrite newer desired state|V185
B191|2026-08-02|the single-instance lock activity captured content and expiry only in `onCreate`, so replacement locks retained stale UI and expiry jobs|V186
B192|2026-08-02|VPN revocation launched a lock activity without authoritative lock state and waited for periodic health reporting|V187
B193|2026-08-02|the enrollment scanner bound CameraX to the activity lifecycle without disposing the scanner executor or preventing post-navigation binding|V188
B194|2026-08-02|the release APK targeted an unavailable legacy production origin while the selected public hostnames still followed a wildcard redirect|V184
B195|2026-08-02|Android release metadata, launcher assets, localized notification text, camera filtering, and cleartext separation remained demo-grade|V190,V191
B196|2026-08-02|API 35 compilation used AGP 8.3 behind an unsupported-SDK suppression instead of a supported JDK-17 toolchain|V190
B197|2026-08-02|enrollment and VPN consent survived reboot but no boot receiver resumed monitoring before the app was reopened|V189
B198|2026-08-02|an equal-revision authoritative heartbeat was classified as unchanged without exposing the effective stored lock, so restart reconciliation could fail to re-present it|V185,V186
B199|2026-08-02|VPN revocation scheduled health reporting before clearing the active VPN state, allowing the recovery check-in to race with a stale healthy snapshot|V187
B200|2026-08-02|Android startup read persisted lock fields from separate flows and cleared expiry without a revision guard, allowing mixed snapshots or a newer lock to be cleared|V185,V186
B201|2026-08-02|the v0.7.0 source-tag assertion ran for manual workflow dispatch and prevented non-publishing release-candidate verification|V191,V192
B202|2026-08-02|the public WebSocket smoke placed a credential in the URL even though browser authentication is frame-based|V49,V192
B203|2026-08-02|a server-wide no-store header disabled dashboard static-asset caching instead of limiting the policy to API, WebSocket, DoH, MDM, and health paths|V192
B204|2026-08-02|release endpoint verification searched the compressed APK container instead of the contained DEX strings, making the production/debug URL assertion unreliable|V191
B205|2026-08-02|the signed-APK job told reviewers to perform device acceptance only after its protected-environment approval had already recorded acceptance|V192,V195
B206|2026-08-02|the MDM public smoke assumed a dedicated health route and then accepted redirects, allowing the forbidden wildcard redirect to satisfy production verification|V184,V192
B207|2026-08-02|the release certificate fingerprint was documented only as an environment secret even though APK verification runs before any protected environment is entered|V191,V194
B208|2026-08-02|the hidden Android developer portal retained hard-coded English prompts, status text, errors, and labels despite the Turkish-fallback localization contract|V190
B209|2026-08-02|production migrated Admin browser origins but omitted Core's `WS_ALLOWED_ORIGINS`, so the publicly routed WebSocket rejected the new panel while implicitly allowing localhost|V193
B210|2026-08-02|boot recovery restored monitoring but did not reissue a still-valid persisted lock notification, leaving an offline reboot unlocked until remote reconciliation or app launch|V189,V195
B211|2026-08-02|the first diagnostic localization pass used unsupported Android string whitespace/escape syntax and failed AAPT resource compilation|V190
B212|2026-08-02|remote-lock cancellation shared notification ID 99 with VPN repair and successful VPN recovery did not clear that repair alert, allowing unrelated unlocks or repair paths to hide or strand protection guidance|V187
B213|2026-08-02|the production runbook omitted five repository-level Firebase and signing secrets required before protected-environment jobs, leaving a correctly gated release impossible to configure from the documented procedure|V191,V192,V194
B214|2026-08-02|the Day 2 Android source contract required the removed single-field lock observer, so it rejected the complete revisioned snapshot implementation and did not guard the new expiry invariant|V185,V186
B215|2026-08-02|the Day 2 VPN repair-notification source contract asserted an obsolete local variable name instead of the repair content-intent behavior, producing a false regression after intent ownership was clarified|V187
B216|2026-08-02|the lock first-frame placeholder was a 1.35 MB visibly watermarked stock image, blocking repository hooks and creating an unacceptable production licensing risk|V190,V191,V196
B217|2026-08-02|the DNS-only VPN configured a non-blocking TUN fd but polled `FileInputStream.read` without backoff, consuming about 92% dispatcher CPU while idle and making monitoring battery-unsafe|V200
B218|2026-08-02|the user-switch boot marker recomputed wall time minus uptime on every observation, so clock adjustment or millisecond drift could discard a valid same-boot monotonic duration|V213
B219|2026-08-02|the first user-switch recorder implementation relied on an ambiguous generic serialization overload and failed Kotlin compilation before persistence tests could run|V202
B220|2026-08-02|the Android wire regression used the default JSON serializer instead of Retrofit's `encodeDefaults` configuration, so nullable frozen fields disappeared only in the test|V205
B221|2026-08-02|a local JVM test executed Android's stubbed `IntentFilter.addAction` instead of testing the pure action contract, producing a false receiver-lifetime failure|V201
B222|2026-08-02|the first Core user-switch module retained an unused logging import and failed compilation before persistence regressions ran|V205
B223|2026-08-02|the first dashboard user-switch integration retained an unused live-summary type import and failed the production type gate|V210
B224|2026-08-02|Core treated every valid report as a material switch change, so a lost-response retry could double-count overflow, rebroadcast summaries, or recreate an alert on return|V214
B225|2026-08-02|the first dashboard panel exposed raw event-source enums and fetched history for every Android device instead of only relevant user-switch alerts|V182,V210
B226|2026-08-02|the first Core user-switch regression harness modelled row errors and nullable scan targets with the wrong test-double shapes, so lifecycle tests failed before exercising production behavior|V205,V206
B227|2026-08-02|release DEX verification piped `strings` into an early-exiting `grep` under `pipefail`, so a valid production endpoint could fail publication with SIGPIPE and no diagnostic|V191,V215
B228|2026-08-02|a private-repository plan exposed no required-reviewer protection, allowing an automatic environment job to claim manual API-26/API-35 acceptance that had not occurred|V192,V195,V216
B229|2026-08-02|the repository certificate fingerprint came from a different local APK than the keystore stored in GitHub, while the release gate hid the public actual digest and could not be corrected safely|V191,V194,V217
B230|2026-08-03|release DEX verification rejected dnsjava's dependency-owned `http://localhost/` constant even though Vidi's production BuildConfig contained only the production endpoint|V191,V215,V218
B231|2026-08-03|the dashboard branding contract resolved full-repository paths from `import.meta.url`, so the proxy's intentional dashboard-only build context looked for `/dashboard/index.html` and canceled image publication|V183,V219
B232|2026-08-03|production PostgreSQL dropped every capability, preventing its official entrypoint from owning the fresh volume or switching to the `postgres` user even though Day 2 already carried the proven minimal capability set|V1,V220
B233|2026-08-03|during the first healthy PostgreSQL recreation, Compose launched the one-shot NanoMDM initializer inside a brief connection-refused window despite its health dependency, leaving every downstream service unstarted|V2,V221
B234|2026-08-03|the production DNS healthcheck allowed only five seconds of startup grace while the pinned category index took about 38 seconds to open on the production VPS, so Compose aborted an otherwise healthy deployment|V133,V222
B235|2026-08-03|a focused Windows Android verification used CMD-style `JAVA_HOME` assignment through a PowerShell-backed runner and silently selected unsupported JDK 25|V141
B236|2026-08-03|silent scoring never recovered device status after DNS activity resumed, while iOS MDM lock failures were swallowed and shown as successful locks|V223
B237|2026-08-03|the Android command-readiness toast change omitted its closing call delimiter, so the dashboard type gate failed before build output|none
B238|2026-08-03|the dashboard represented Firebase acceptance as a completed Android lock even though unmanaged Android applies the persisted command asynchronously and may need device-side repair|V110,V114
B239|2026-08-03|the hidden developer panel stored developer-only copy in every Android locale and auto-finished two seconds after denied authentication, making the panel appear to close immediately|V224
B240|2026-08-03|the proxied panel forwarded Cloudflare edge IPs to Core, causing benign device heartbeats to be scored as datacenter/VPN traffic|V225
B241|2026-08-03|after Cloudflare IP restoration, a confirmed residential home address left the prior derived VPN status and alert permanently stale|V226
B242|2026-08-09|NanoMDM emitted valid identity and command-report data in nested `ids`/raw fields that flat decoding ignored, so acknowledgements could be misclassified or fail to map to a device|V227
B243|2026-08-09|tracked iOS enqueue checked pending commands and inserted outside one concurrency boundary, so simultaneous lock/profile reconciliation could create duplicate pending commands|V228
B244|2026-08-09|background goroutines read mutable global `db.Pool` after request teardown or test restoration, producing race-detector failures and wrong-pool access|V229
B245|2026-08-09|repair reconciliation rebuilt a Web Clip URL with a fresh token or rotated concurrently, invalidating the token already on the device and allowing multiple active tokens|V230
B246|2026-08-09|a Core refactor left dead helpers and a noncanonical context parameter order, while local verification did not run golangci-lint's unused/revive rules|none
B247|2026-08-09|command-result follow-up trusted a response RequestType field that realistic Apple reports omit and could route a report to the wrong handler|V231
B248|2026-08-09|ProfileList fixtures and decoder used non-Apple Profiles/ProfileIdentifier fields, so a malformed or empty response could be interpreted as a valid empty inventory|V232
B249|2026-08-09|the enqueue path persisted queued state and updated it after the HTTP call without a conditional transition, allowing fast acknowledgements or late failures to overwrite one another|V233
B250|2026-08-09|Apple's fractional BatteryLevel was represented and displayed as an integer percentage, conflating 0.84 with 0.84 percent and treating unknown values as real data|V234
B251|2026-08-09|Apple PayloadVersion was reused as Vidi's desired-profile revision, so vendor metadata could falsely make a profile current|V235
B252|2026-08-09|documentation claimed raw repair tokens never existed server-side even though active InstallProfile plist bodies contain the recoverable capability URL|V236
B253|2026-08-09|command UUID correlation did not require the webhook enrollment identity to match the tracked command row, allowing cross-enrollment result handling|V237
B254|2026-08-09|unknown or CommandFormatError statuses fell into the retryable NotNow path, risking endless pending commands and false recovery|V238
B255|2026-08-09|RemoveProfile emitted a PayloadUUID placeholder despite Apple's documented Identifier-only command shape|V239
B256|2026-08-09|the Web Clip manual-action button attempted an undocumented app-settings deep link instead of giving usable Settings instructions|V240
B257|2026-08-09|local contract tests asserted PUT and incomplete flat webhook data instead of the pinned NanoMDM v0.9.0 POST/raw/ids contract|V241
B258|2026-08-09|the Web Clip builder added explicit Apple PayloadVersion placeholders without updating the positional format arguments, so the Core package failed to compile|V235
B259|2026-08-09|the Base64 credential fallback accepted URL-safe bytes that decoded successfully but were not JSON, so malformed runtime credentials could be treated as configured|V242
B260|2026-08-09|the Android update coordinator imported AppUpdateType and UpdateAvailability from the appupdate package even though Play Core 2.1.0 exposes them from install.model, so the app module failed to compile|V243
B261|2026-08-09|the Play publication gate read a hyphenated prerequisite step ID while the workflow defined an underscore ID, so a valid AAB could be reported unavailable|V250
B262|2026-08-10|the iOS cleanup compile check caught a positional mobileconfig format argument left behind after removing a token and a DNS content-type split call using a nonexistent third argument|none
B263|2026-08-10|the requested Core race suite could not start on the Windows runner because CGO was disabled and no C compiler was installed|none
B264|2026-08-10|the DNS race suite exposed an unsynchronized test replacement of the asynchronous log worker callback while worker goroutines read it|V252
B265|2026-08-10|the Core race suite exposed a test restoring Web Clip retry hooks before the asynchronous TokenUpdate reconciliation worker had finished reading them|V253
B266|2026-08-10|the PKCS#12 regression test assumed a fourth Decode return value while go-pkcs12 v0.7.1 returns three|none
B267|2026-08-10|deployment-security pytest collection stopped because the local test environment did not have the declared bcrypt module|none
B268|2026-08-10|admin deployment-security pytest collection loaded repository environment variables rejected as extra Settings fields before tests ran|none
B269|2026-08-11|the enrollment warm-up guard inserted a new first database scan and broke the established explicit-grace silence test contract before checking DNS activity|V261
B270|2026-08-11|golangci-lint revive rejected newly added Core control flow for redundant else and if-return branches|none
B271|2026-08-11|Core race CI caught TestHandleTokenUpdate reading queryCount while the asynchronous TokenUpdate reconciliation worker was still updating it|V253
B272|2026-08-11|the production NanoMDM enqueue implementation and contract tests had drifted to POST even though the required management endpoint is PUT|V241
B273|2026-08-11|iOS inventory mapping keyed Apple hardware identifiers from Model, so realistic ProductName values such as iPhone13,2 were displayed as generic names or retail part numbers|V262
B274|2026-08-11|iOS bootstrap treated an acknowledged command row as proof of inventory even when no durable DeviceInformation or ProfileList report had been captured|V263
B275|2026-08-11|mdm.Connect classification treated any raw acknowledge payload as a command result, so Idle heartbeats could perform command correlation instead of updating device check-in state|V264
B276|2026-08-11|iOS DNS grace began at Authenticate via enrolled_at and scoring/dashboard used different readiness semantics, allowing pre-management devices to be scored as silent|V261,V265
B277|2026-08-11|MDM webhook peer or proxy address was persisted as the iPhone public IP and sent to IP intelligence even though only authenticated DoH traffic carries canonical device network identity|V266
B278|2026-08-11|the first readiness helper compile check retained an unused database import after using the shared dbForContext accessor|none
B279|2026-08-11|Core regression fixtures still encoded the pre-repair Model hardware field and single-query enrolled_at warm-up contract, causing false failures and a mock type panic after the intended resolver/scoring changes|V261,V262
B280|2026-08-14|the new native iOS API module retained an unused import and passed a UUID where the existing audit helper requires a string target id|none
B281|2026-08-14|native credential revocation added a second write to the established device-removal transaction although removed_at already makes native authentication fail closed|none
B282|2026-08-14|new Turkish iOS app-blocking labels repeated English-visible values and violated the existing localization-contract parity check|none
B283|2026-08-14|verification invoked a retired deployment-test path rather than the repository's current test layout|none
B284|2026-08-14|iOS unsupported policy types were rejected only when configured, allowing disabled or inherited rows outside the Phase 1 contract|V267
B285|2026-08-14|iOS MDM inventory was loaded but hidden before a rule existed by the Android-focused configured-app filter|V268
B286|2026-08-14|the new inventory-filter helper widened concrete app rows and caused dashboard typecheck failures for fields retained by the panel|none
B287|2026-08-14|Core APNs token validation used a double-negated allow-list predicate that staticcheck rejects under QF1001|none
B288|2026-08-15|native credential rotation replaced the current hash in place before MDM delivered the replacement, so an offline/delayed/NotNow command could expire the old credential while the app had never received the new one and permanently strand API authentication|V269
B289|2026-08-15|plaintext native credentials persisted indefinitely in retained InstallApplication/ApplicationConfiguration command plists, contradicting the "Core stores only the hash" documentation and leaving durable secret material in command history|V270
B290|2026-08-15|the iOS bundle-ID validator required each component to start with a letter and incorrectly rejected legitimate numeric-leading identifiers such as com.vendor.3dapp|V271
B291|2026-08-15|the native Swift skeleton reconciled only through explicit button actions and would remain blocked indefinitely after a temporary block expired without startup/foreground reconciliation or correct policy revision handling|V272

§Alerts-v2
The normative current alert contract is documented in `docs/alerts-v2.md`; legacy alert/scoring language in historical tasks and bug records describes the pre-cutover implementation.
A1: Teacher incidents describe understandable student/device consequences; dev incidents describe Vidi/system failures. Both is reserved for a shared technical cause with a distinct teacher consequence.
A2: Teacher severity is Info, Warning or Critical. All unresolved Critical and attention-eligible Warning incidents remain in Attention after acknowledgement. Configurable preferences never hide Critical or confirmed protection removal.
A3: Dev Warning means no current user impact; Critical means current student/teacher impact. Every creation and meaningful Warning-to-Critical escalation queues a push; routine updates do not.
A4: Teacher pushes are independently allowlisted for confirmed top-tier protection removal. Ordinary Critical incidents do not push.
A5: Incident state, per-user acknowledgement, normalized timeline, recurrence, impact, suppression and delivery are independent durable records. Resolution follows recovered evidence and stability, not a teacher dismissal.
A6: Existing Monitoring Schedules and timezone/overnight semantics suppress absence noise. Temporary student mutes alter presentation only; confirmed protection removal bypasses schedules and mute.
A7: Repeated failures default to four occurrences in thirty minutes and share a logical incident until stable recovery. Safe existing repair mechanisms record real actions; absent telemetry never invents automatic recovery.
A8: Correlation preserves per-device evidence and each teacher's own affected students. System Alerts is dev-role-only, including details, acknowledgement, realtime recipients and pushes.
A9: Teacher All Activity and read-only legacy history expose thirty days. Cleanup removes eligible completed incidents in bounded batches, preserving active incidents and roots required by active children.
A10: Core applies additive schema changes before activation; a database fence freezes legacy INSERT/UPDATE alert writes across rolling replicas. Old rows are never upgraded into invented v2 history.
A11: Dashboard lists paginate/filter on the server, refresh only changed incident membership over WebSockets, show independent Attention/System badges, and localize teacher/dev presentation in English and Turkish.
A12: Catalog entries without reliable evidence remain explicitly unwired. Device silence cannot establish uninstall, disabled intent, reset, VPN consent revocation, identity mismatch or MDM removal.

A13: Saving Warning Attention preferences never bypasses effective delay, recurrence, confirmation or required-impact gates; unset fields preserve catalog defaults, and false cannot suppress Critical.
A14: Alerts v2 preserves transactional Android switch overflow totals and idempotent acknowledgements. Completed post-cutover intervals project durable, resolved, non-pushing activity with real occurrence/observation times; older history cannot overwrite newer current state.
A15: Permanent FCM token rejection requires token-specific evidence and conditionally retires only the original registration version. Transient/configuration/payload failures preserve registrations and retry. Terminal undeliverable/no-recipient outcomes are not successful delivery or global provider outages.
A16: Regression validation compiles all new alert templates and runs the full production build after final edits, plus real PostgreSQL v2 accounting/history/delivery tests and CI checks on the exact pushed revision.
