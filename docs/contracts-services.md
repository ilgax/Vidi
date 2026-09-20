# Services contracts

Stable identifiers are retained for code and regression-test references. Feature guides provide operational detail.

V5: Failed Admin migrations prevent Uvicorn startup.

V6: Repeated passkey registration start replaces the prior challenge without unique-key failure.

V7: Enrollment token consumption succeeds iff a device row is inserted.

V9: Alerts v2 allows at most one unresolved incident per logical deduplication key under concurrent observations; separate reliable conditions may coexist on one device and share a root.

V10: Cached DNS reply ID equals current query ID; TTL reflects elapsed cache age.

V11: Block-map refresh is atomic; any scan/iteration failure preserves prior maps.

V12: Registrable-domain matching respects public suffixes.

V13: Edge overwrites untrusted forwarded-IP headers and waits for Core health.

V14: Sliding JWT refresh updates HTTP and WebSocket token state together.

V15: Firebase service worker is valid classic-worker JavaScript.

V21: Schedule creation stores the configured school timezone and API-valid weekdays.

V23: Public `/dns-query` routes only to the monitored DNS service and waits for DNS health.

V25: Snapshot encrypted with age before upload; production has no age private identity.

V36: DNS accepts no traffic until PostgreSQL connects and the initial block map loads; later refresh failures retain the last valid map.

V39: Sliding JWT refresh succeeds only for an active account whose token auth version is current.

V40: Active `dev` and `teacher` login names are unique; conflicting create or rename returns a controlled error.

V41: WebSocket authentication rejects missing, inactive, or unauthorized users.

V42: Core monitoring accepts platform UDIDs as text and never drops a device because its UDID is not a UUID.

V44: DNS auto-enrollment inserts the device and consumes its token in one transaction or changes neither.

V45: DNS log streaming retains each queued entry until the Core WebSocket acknowledges it; reconnect does not lose entries.

V46: DNS cache keys separate DNSSEC/EDNS variants and TTL aging never mutates OPT pseudo-record metadata.

V48: Public DoH traffic does not share the panel IP-based 10r/s limiter across NATed devices.

V49: Dashboard WebSocket credentials travel in an authentication frame, never in the URL.

V50: Dashboard and backend use the same `0..6` weekday representation, including Sunday `0`.

V51: Dashboard alert consumers use the API field `device_id` for REST and WebSocket events.

V57: Admin database health failure returns HTTP 503.

V58: Monitoring schedules support active hours spanning midnight.

V59: Dashboard maintenance controls and requests are available only to `dev` users.

V67: Admin passkey authentication loads the active user through a separately typed ORM result and signs the JWT with that user's auth version.

V68: Developer mode can be enabled only with a short-lived, one-time proof bound to the authenticated device; disabling remains available with the device token alone.

V73: Every shell executable copied into a Linux container has LF line endings and a valid Linux shebang regardless of the developer checkout platform.

V82: Development initialization fills only missing values, never prints or rotates existing secrets, generates the development CA only when absent, and reset removes only the named Day 2 data volume.

V84: Day 2 completion requires real dashboard enrollment, monitored DNS and heartbeat visibility, real Firebase lock/unlock, and persisted enrollment after app restart.

V86: Day 2 PostgreSQL initializes and restarts its named volume with only `CHOWN`, `DAC_READ_SEARCH`, `FOWNER`, `SETGID`, and `SETUID` added after dropping all other capabilities.

V88: Day 2 initialization uses only an ignored dedicated environment file, preserves existing Day 2 secrets byte-for-byte, rejects non-local topology, and never reads or changes the production `.env`.

V89: Root Docker build contexts exclude local Firebase client and Admin credential files.

V99: The development gateway exposes an unauthenticated `/health` probe for host-side Day 2 verification without forwarding it to an application owner.

V100: The development gateway re-resolves Docker service names after backend container replacement so enrollment, WebSocket, DoH, and teacher routes do not retain stale container addresses.

V101: Firebase Admin initialization derives and supplies the messaging project ID from the validated service-account credentials and fails closed when `project_id` is absent.

V103: Incident creation uses typed UUID parameters, transaction advisory locking and an active-key partial unique index; score thresholds do not drive Alerts v2.

V105: Day 2 Admin regression tests remain clean under both Ruff import sorting and Ruff formatting.

V106: Core Firebase initialization errors follow Go Staticcheck error-string conventions.

V109: Legacy alert generation is retired; its database fence prevents old rolling replicas from writing current alerts. Protection and recovery remain independent.

V110: Lock and unlock persist the complete desired state with a monotonic revision before Firebase delivery; missing Firebase readiness changes no state, while a delivery failure returns pending reconciliation.

V114: Dashboard device and alert views localize protection health, command-delivery state, and live health/automatic-resolution events without exposing Firebase credentials.

V119: Day 3 Admin migration, model, and regression files remain clean under both Ruff checking and Ruff formatting.

V121: Asynchronous device audit writes capture the database handle before dispatch so request completion or test cleanup cannot redirect the goroutine to a different pool.

V122: Core tests that replace process-global authentication state execute serially so parallel cleanup cannot cause nondeterministic authorization failures.

V124: A teacher may create at most one unexpired screen-time request for an owned device; it persists before delivery, expires after 10m, and missing/failed Firebase remains `202 pending_reconciliation` for heartbeat recovery.

V127: Locked/offline collection retries only until request expiry, denied Usage Access reports `permission_denied`, and no app usage is collected without a pending teacher request.

V128: Screen-time reads enforce teacher ownership, retain the latest completed snapshot per device/school day for 31 days, expose Today/7 Days/30 Days overview history, and keep the device detail snapshot limited to 24h, and WebSockets broadcast summary/status only while app rows remain behind the authenticated API.

V129: The category catalog exposes all 18 stable categories grouped as Security, Content, Social, and Privacy; teacher-wide policy is `on|off`, student policy is `inherit|on|off`, and every default is off.

V130: Explicit domain rules support `block|allow`; the longest suffix wins, equal suffix prefers a direct developer student override then a teacher student override then the owner's global rule, and explicit action wins over category matching. Equal-priority domain records use newest creation time then row ID without rejecting the policy snapshot.

V131: DNS policy matches normalized full query names and parent suffixes; a listed subdomain blocks itself and descendants but never its registrable parent.

V133: Production DNS performs no runtime category downloads, starts unhealthy when the embedded index is missing/corrupt, and runs within an explicit 256 MiB memory limit without silently bypassing enabled policy.

V134: Policy writes notify DNS through PostgreSQL `LISTEN/NOTIFY`; DNS atomically replaces only complete valid policy maps and retains the 1m database refresh as lost-notification recovery.

V135: Blocked DNS records preserve `manual` or every matching category ID through persistence, live events, history, and localized dashboard badges without changing unblocked-query behavior.

V136: A weekly workflow may propose a manifest-only feed update PR, never auto-merges, and requires explicit review override when any category count changes by more than 20%.

V137: Dashboard screen-time refresh uses WebSocket summary plus 3s authenticated polling fallback and represents waiting, reconnecting, denied, expired, failed, completed, and stale-prior-snapshot states.

V139: Boundary regressions use otherwise valid payloads so the asserted size, count, or expiry limit is the first failing condition and cannot be masked by unrelated syntax validation.

V140: Every T63 Alembic constraint and index is mirrored in SQLAlchemy model metadata, and regression coverage rejects migration/autogeneration drift.

V145: Usage Access `unknown` is never reported to Core as `permission_denied`; a runnable request retries until the state becomes readable or the request expires, while only a confirmed denial reports immediately.

V147: A confirmed Usage Access denial is uploaded as soon as the request has network connectivity even when the device is locked; lock state prevents collection, not the permission-only result.

V148: The pinned category feed parser deterministically skips individual invalid, IP, wildcard, URL, underscore, and single-label candidates while a source hash/count mismatch still fails the dataset build.

V149: Category feed normalization and index construction use O(n log n) sorting or better per feed; verification of the pinned multi-million-domain dataset must not contain quadratic list operations.

V151: DNS builds a complete policy snapshot from sequentially consumed result sets inside one read-only repeatable-read transaction; no second pgx query starts while prior rows are open, and the last valid snapshot remains installed if either query, scan, or commit fails.

V153: Core category responses expose the exact pinned DNS dataset version, upstream revision, immutable feed URL, SHA-256, count, and license for each catalog entry from compile-time generated metadata, with a repository drift test against the canonical DNS manifest.

V155: The authenticated Admin DNS history schema exposes nullable `block_reason` and `block_categories` from persisted records so category attribution survives beyond the live WebSocket event while legacy rows remain compatible.

V156: Production and Day 2 gateways route `/api/teacher/categories` to Core alongside the other Core-owned teacher policy endpoints; the broader Admin teacher route must never capture it.

V160: The final staged Day 4-5 scope is canonical under repository pre-commit formatters; hook rewrites are reviewed, restaged, and reverified before the signed commit is created.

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

V175: DNS chart tests that assert fixed school-calendar buckets freeze the chart clock explicitly and cannot depend on the host's current date or midnight rollover.

V176: Admin analytics extract dynamically labelled SQLAlchemy row values through an explicitly typed boundary, and publication verification runs `mypy app/` before push.

V177: Cross-file dashboard contract tests assert rendered behavior markers without coupling to a Vue template's local loop-variable name.

V178: The `today` DNS activity visualization exposes only buckets whose start is at or before the latest authoritative query cutoff; accepted live events may advance that cutoff, future zero-filled buckets remain in the API contract but not in chart geometry, tooltips, ticks, or the screen-reader series, and `7d` remains unchanged.

V179: DNS activity renders `allowed` and `blocked` as independent exact series on one deterministic finite scale; each legend label, line, tooltip, focus target, and screen-reader value maps to its named field, never to a stacked total boundary.

V180: Home uses the shared flat dashboard surface system with semantic state color only; Home analytics contain no gradient backgrounds, SVG glow filters, decorative chart shadows, or persistent point markers, while light/dark contrast, visible focus, reduced motion, and 390/768/1280 responsive layouts remain usable.

V181: DNS block breakdown renders one proportional flat-color bar plus a ranked list whose count and percentage derive from the same normalized items; each row preserves the existing exact breakdown-selection filter contract and keyboard behavior.

V182: Every dashboard user-facing label, tooltip, placeholder, accessibility name, confirmation, and status is sourced through i18n with matching English and natural Turkish values; brand names, user data, domains, platform identifiers, and protocol acronyms remain literal.

V186: A running lock activity observes the complete authoritative stored snapshot, replaces its content and expiry job on newer revisions, and an old expiry callback cannot clear a newer lock.

V193: Production WebAuthn and browser trust use `RP_ID=panel.example.com` with exact HTTPS RP/CORS/WebSocket origins; hostname migration documents password re-login and passkey re-registration.

V205: Check-ins accept optional `android_user_state`, up to 10 strictly validated `user_switch_events`, and a nonnegative `user_switch_dropped_count` within an 8 KiB body; old clients and servers remain compatible, and responses optionally return `user_switch_ack` with `committed_event_ids` plus `accepted_dropped_count`.

V206: Core commits device-owned user-switch events, summary and overflow totals transactionally; (device_id, client_event_id) remains idempotent. After commit, observed current user state feeds the incident engine and is also reconciled from durable device state.

V207: User-switch acknowledgement does not resolve an incident. Reported foreground return starts the stability window; a later background state records recurrence. Closed historical intervals do not fabricate a currently active switch.

V208: Core retains open user-switch intervals and deletes closed intervals 30 days after their last server report; hourly cleanup clears stale summary timestamps only when no retained event supports them.

V210: WebSocket android_user_switch events retain summary-only device history. Alerts v2 uses owned incident details and acknowledgement, with natural Turkish and English presentation and no arbitrary manual resolution.

V212: User-switch acceptance covers secondary-user switch and return, acknowledgement independent of recovery, recurrence, offline replay and restarts, without interpreting screen off, app backgrounding or work-profile changes as user switching.

V214: Replaying one committed user-switch check-in may refresh `last_reported_at` but cannot increment dropped count, create or recreate an alert, change retained history, or rebroadcast `alert`/`android_user_switch`; a return update never counts as a new interval.

V216: A workflow may record only checksum integrity unless API-33 and API-35 installation acceptance actually occurred; private-repository plan limitations cannot silently convert an automatic environment job into manual acceptance.

V220: Production PostgreSQL drops all capabilities and adds back only the Day 2-proven entrypoint set required to own its data directory and switch to the unprivileged `postgres` user.

V229: Asynchronous Core work captures the handler's database pool in context before launch; background queries and writes use that captured pool rather than mutable global `db.Pool`.

V230: Repair-token lookup/rotation serializes per device in one transaction; reconciliation reuses the token embedded in the latest persisted Web Clip command and rotates only when no recoverable active token exists.

V236: Repair-token hashes remain in `repair_tokens`; the active raw token may be recoverable from the latest persisted InstallProfile plist, older terminal Web Clip command bodies are scrubbed, and sensitive command storage is server-only and never logged or exposed through public APIs.

V238: Core handles `Acknowledged`, `Error`, `NotNow`, and `CommandFormatError` explicitly for command results; `NotNow` remains retryable, while `Idle` and unknown statuses with a command UUID are conservative terminal failures rather than retries or success, and UUID-less Idle is a heartbeat per V264.

V239: `RemoveProfile` commands contain `RequestType=RemoveProfile` and the documented `Identifier` only; they never emit `PayloadUUID`, including empty placeholders.

V240: The managed Web Clip does not use an undocumented `app-settings:` deep link; manual-action UI presents truthful Settings instructions and labels the action accordingly.

V252: Asynchronous DNS log dispatch loads its callback atomically, so test substitution and worker delivery cannot race under the race detector.

V253: Core tests that trigger asynchronous Web Clip reconciliation wait for the worker to finish before restoring test hooks.

V254: App rules support teacher-wide, student-wide, and device-specific scope with `inherit`, `disabled`, and `configured` per rule field; effective resolution is device, then student, then teacher, and ownership is enforced for every scoped write/read.

V258: Block attempts are bounded and locally deduplicated by package/reason for approximately five minutes, uploaded only through authenticated check-in, inserted idempotently by `(device_id, client_event_id)`, and acknowledged only after persistence.

V259: Client-side protected packages include Vidi, SystemUI, the actual HOME resolver, Settings, recovery, permission-controller, and package-installer packages without blanket system-package exclusion; the manifest uses launcher queries without `QUERY_ALL_PACKAGES`.

V260: Daily and weekly quota accounting is persisted by school-timezone day/week buckets and advances only during allowed foreground time, using monotonic elapsed time rather than wall-clock deltas.

V273: Always-on and lockdown observations come from the live VpnService; unavailable, failed, or five-minute-stale observations remain not_currently_verified with last values/time retained, and never invent a disabled incident.

V278: Canonical-domain migration supersedes the single-panel production-origin assumptions recorded in V184/V193. `VIDI_DOMAIN` is the canonical Vidi web/product/API/WebSocket/generated-link/Android origin; `PANEL_DOMAIN` remains the alternate personalized frontend and the existing WebAuthn RP origin. The shared dashboard build resolves HTTP API, WebSocket, and generated public links from `VITE_VIDI_ORIGIN` regardless of the serving hostname. Exact-origin CORS and WebSocket allow-lists accept both frontend origins, `X-New-Token` is exposed to approved cross-origin responses, and no wildcard is introduced. Compose derives canonical public defaults from `VIDI_DOMAIN` and browser allow-lists from both domains. No redirect exists between the two frontend hosts, sessions stay per-origin, and passkeys remain intentionally panel-bound with explicit UI guidance. Operations, MDM, and DNS identities are unchanged.

V306: `GET /api/teacher/overview/screen-time` returns one teacher-scoped summary for the effective actor (including impersonation): effective window and school timezone, server aggregation time, equal-weight student average, reporting/total students, enrolled Android devices under the same roster scope as `GET /api/teacher/students`, positive per-category averages and shares, and unexpired pending screen-time requests for eligible devices. It selects the same latest-per-device/school-day completed observations, calendar windows, clipping, category mapping, day handling and student averaging as the dashboard's `summarizeStudentScreenTime` reference, is strictly read-only (no request creation, expiry mutation, push, or Media Activity access), returns a real non-2xx failure instead of an empty success, and never exposes per-device app rows, package identities, push tokens, or enrollment-generation values.

V307: The overview screen-time card performs one aggregate read per refresh with no per-device screen-time fan-out; result events are coalesced so at most one read is in flight with one trailing read, reconnect performs a single reconciliation, a sixty-second bounded five-second fallback follows the aggregate's pending count and stops at zero or the deadline, hidden pages pause observation and resume with one reconciliation without extending the deadline, and the last authorized summary is retained across transient failures while authorization denial or actor change clears it. The existing usage-refresh POST remains the only collection trigger.

## Incidents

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


## DNS v2 contract

Apple DNS v2 authenticates canonical device ID plus 256-bit URL credential using hash-only verification and an uncached active-device check. Android signed tokens and legacy iOS certificate auth remain supported. See [DNS v2 architecture and rollout](dns-v2.md).

## Media Activity

M1: Android media activity is ingested only by the authenticated device endpoint from the signed `X-Device-ID` credential; device, student and teacher ownership are resolved server-side from device rows, and client-supplied student/device identity is never trusted.

M2: Ingest is batched and idempotent by client activity and interval id; repeated batches, retries and duplicate interval ids never duplicate rows, package/title identity changes are rejected, invalid or future timestamps, negative durations and interval-inconsistent played durations are rejected, and all metadata is defensively bounded and trimmed.

M3: Stored `observed_playing_ms` is recomputed from interval data instead of trusting the client aggregate; timeline playback durations, overall Media Time and per-app totals clip intervals to the selected range, and overall Media Time is the union of overlapping intervals so simultaneous sessions are never counted twice.

M4: Media Activity follows the existing 30-day activity retention at interval level; expired intervals are removed, parent activities are recomputed from the remaining intervals, and parents without retained intervals are deleted.

M5: Media interval ingestion validates client ordering, a one-second span slack and a 24-hour maximum continuous interval, then normalizes each stored interval's effective span to the monotonic `played_ms` (`started_at + played_ms`, 1 ms floor) so wall-clock changes cannot fabricate or remove Media Time and `observed_playing_ms` agrees with the interval union it is recomputed from.

M6: Teacher Media Activity summary clips every interval to the selected half-open range before aggregation; per-app totals group by the stable package name and use the most recent non-package display label, so one package produces one total even when its label changes.

M7: Media interval ingest returns complete per-item outcomes: invalid intervals are reported in `rejected_interval_ids` (including safely identifiable non-UUID ids) instead of being silently dropped, valid siblings are committed, duplicates remain idempotently committed, identity-conflict activities report their intervals as rejected too, and no interval can end up in neither list.

M8: Core rejects already-expired intervals at ingest rather than briefly persisting data outside the 30-day activity retention window, and accepts legitimate continuous PLAYING intervals up to that same horizon so a long session is never lost to an arbitrary client/server duration mismatch.

M9: Android enrollment/reactivation rotates a server-generated `devices.media_enrollment_generation` UUID and returns it in the enrollment response; authenticated check-in also returns the current value so previously enrolled devices can bind Media Activity without re-enrolling. Media Activity ingestion requires the matching `X-Vidi-Enrollment-Generation` header in addition to the signed device token and rejects a missing, malformed or stale generation without persisting any activity, so a reactivated device row that reuses the same signed token cannot receive a previous enrollment's telemetry.

M10: Media Activity ingestion accepts continuous PLAYING intervals up to the 30-day retention horizon as a defensive bound; Android rolls longer continuous playback into bounded internal intervals, so the client never loses a long session to a client/server duration mismatch.

M11: Media Activity ingestion takes the authoritative device row lock (`SELECT ... FOR UPDATE`) and verifies device presence, `removed_at IS NULL` and the requested enrollment generation inside the same transaction that upserts activities and intervals. Enrollment/reactivation updates the same row transactionally, so the two lifecycles serialize: media that locks first commits as part of its enrollment, and a stale batch that arrives after reactivation commits is rejected with 409 and persists zero rows. A preflight response is never the sole guarantee.
