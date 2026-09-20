# Android contracts

Stable identifiers are retained for code and regression-test references. Feature guides provide operational detail.

V16: Android closes every DoH response and exits timed lock at expiry.

V19: DNS authorization/identity failures fail closed. Five consecutive eligible DoH infrastructure failures within fifteen seconds can enable explicitly degraded fallback through the current underlying network. Health reports degradation until recovery is verified; see [VPN and DNS recovery](android-vpn-resilience-v2.md).

V35: Tagged Android releases publish a secrets-signed release APK with the production API URL; signing failure blocks images, release publication, and production deployment.

V37: Android starts the DNS-only VPN only after enrollment succeeds and the signed device identity is persisted.

V52: Heartbeat 404 clears identity, cancels heartbeat work, and stops the DNS-only VPN.

V60: Android cancels the lock notification after explicit unlock and timed expiry.

V69: Android applies Google Services only with an injected valid `google-services.json` for `dev.ilgax.vidi`; tagged verification and signing fail when its secret is missing or malformed.

V79: Android's installed-app and permission-dialog label is `Vidi`, and its application ID matches the registered Firebase client `dev.ilgax.vidi`.

V83: Android 14+ explicitly guides users to grant full-screen-intent access when remote lock presentation requires it.

V85: Every Android locale uses `Vidi` as the installed-app and permission-dialog label.

V90: CI executes the rendered Day 2 contract whenever any Compose, gateway, dashboard, Android, runbook, script, or Docker-context input to that contract changes.

V91: Fresh Android enrollment requests notification permission, keeps notification and full-screen-intent readiness separate, and gives every urgent lock notification a tappable activity fallback.

V92: Enrollment and Firebase token refresh update device authentication immediately and trigger a one-time heartbeat. Android lock/unlock commit desired revision even without push readiness; FCM is a content-free check-in nudge.

V93: Foreground reopen resumes monitoring when enrollment and VPN consent persist, treats a null VPN interface as failure, and exposes live VPN state instead of equating server status with monitoring.

V94: Secure Lock attaches its selected overlay before Device Admin system locking, without notification interaction. Legacy LockActivity remains available for compatibility; real-device acceptance is documented in android-accessibility-secure-lock.md.

V95: The Android demo disables Android Private DNS and browser Secure DNS before asserting Vidi DNS visibility.

V96: The local Android workflow uses a Gradle-compatible JDK as documented in the development runbook.

V97: Day 2 reset remains server-storage-only and documents explicit optional Android app-data cleanup for a fresh enrollment.

V98: Android CI runs lint for the debug SDK and permission surface before publishing the Day 2 emulator artifact.

V102: The Android full-screen lock observes persisted lock state and exits when an unlock clears that state, without depending solely on a transient in-process broadcast.

V107: Authenticated Android check-ins may report normalized VPN, Device Admin, notification, full-screen-intent, and system Private DNS health; absent health remains backward compatible and never clears prior state.

V108: Android protection-health persistence emits separate typed incidents from reliable reported signals, with per-type timing, severity and recovery evidence.

V111: Android authenticated check-in reconciles server-authoritative lock state. Stale/equal revisions cannot change lock intent; only newer Unlock releases it. Android has no local expiry. A minimal device-protected marker preserves revision and active state through reboot.

V112: Android refreshes and reports health after settings/network recovery, provides repair actions for every observable requirement, and treats only system Private DNS `off` as healthy.

V116: Revoking any Android protection permission, including Device Admin, never clears the enrolled device identity; it reports degradation and remains repairable in place.

V117: Android enrollment continues after the Device Admin settings activity whenever Device Admin is actually active, regardless of the activity result code returned by the platform.

V118: The Day 3 operator runbook explicitly requires Chrome Secure DNS to be disabled because unmanaged Android apps cannot inspect or enforce that browser setting.

V120: Android lock/unlock persist desired state when Firebase is unavailable and return pending reconciliation. Delivery status is separate from reported enforcement health. iOS lock timing is unchanged.

V123: Android reports optional Usage Access health as `allowed|denied|unknown`; omission remains backward compatible, denial degrades protection, and returning from Settings triggers health refresh.

V125: Firebase and every heartbeat carry the complete pending request; Android schedules unique work by request ID and device completion is idempotent across duplicate delivery, restart, and reconnect.

V126: Android uploads only positive per-package foreground aggregates for the server-provided school-day range, excludes Vidi/system-controller packages, never uploads raw events, and enforces 200-package/256 KiB bounds.

V138: Day 4-5 verification covers migration downgrade, Android API 33-35, Core/Admin/DNS/Dashboard, both Compose models, encrypted recovery, rollback, DNS resources, proxy regression, and real API 35 emulator acceptance without production contact.

V141: Android verification pins a supported JDK 17 runtime explicitly when the host default is newer than the repository AGP/Gradle toolchain; an unsupported host JDK must fail before application compilation and must not drive source compatibility changes.

V142: Every T63 Android policy helper and worker compiles against API 33-35 with platform constants referenced from their declaring Android type, and any early-return control flow uses a block body covered by the Android compile gate.

V143: Android platform calls above minSdk 33 are guarded by the real runtime `Build.VERSION.SDK_INT` so lint can prove reachability and injected test values cannot enable an unavailable API.

V144: Android excludes only actual `CATEGORY_HOME` launcher packages from screen-time aggregates; ordinary apps with `CATEGORY_LAUNCHER` icons remain reportable and no broad launcher visibility query is declared.

V146: Android persists a bounded recency-ordered ledger of completed screen-time request IDs so duplicate delivery is suppressed without unbounded local metadata growth.

V159: Android derives foreground duration from `UsageEvents` bounded to the server-provided range, carries pre-range foreground state into the boundary, closes open sessions at the range end or shutdown, and tests real API 33-35 event constants rather than asserting a numeric SDK range tautology.

V183: Every live product-name surface across Dashboard, passkey authentication, Android, MDM profiles, and Core notifications uses exactly `Vidi`; the legacy `Sayaç Kaç Net` name and `sayackacnet` filename stem remain only in immutable specification history.

V184: Production serves the dashboard and Android API at `https://panel.example.com` and MDM at `https://mdm.example.com`; proxy names, certificate paths, CSP, WebAuthn, CORS, WebSocket origins, Android release URL, tests, and operations contain no live legacy public hostname.

V185: Android compares and persists lock content, locked-until, and last-applied monotonic revision in one serialized DataStore transaction; concurrent heartbeat and Firebase delivery cannot regress or partially apply desired state.

V187: VPN revocation preserves enrollment, never auto-locks, immediately schedules one heartbeat, and presents one localized repair notification consistent with unmanaged best-effort protection.

V189: After boot and user unlock, an enrolled consented device resumes the DNS-only VPN and reports health; missing consent or an OS start restriction produces a repair notification without claiming monitoring is active.

V190: The v1.0.7 release has complete Vidi launcher assets, Turkish fallback plus English resources, no hard-coded user-facing Android text, supported API-35 build tooling on JDK 17, and no release cleartext exception.

V192: A tagged release completes verification, immutable image publication, approved production deployment, public smoke checks, and manual signed-APK acceptance before GitHub Release publication.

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

V209: `GET /api/teacher/devices/{id}/user-switches` enforces teacher ownership, defaults to 20 and caps at 100 records, and returns `android_user_state`, `last_switch_at`, `last_return_at`, `last_reported_at`, `dropped_count`, `switch_count_30d`, and recent `events` without exposing another Android user identity or device user count.

V211: User-switch detection records only full-user foreground/background transitions, client event IDs, timestamps, optional duration, source, and overflow count; it does not infer target identity, enumerate accounts, inspect profiles, or claim detection when the VPN service was not running.

V213: Android derives same-boot user-switch duration only from one stable OS boot identifier plus monotonic timestamps; wall-clock adjustment cannot change the identifier, and an unavailable or changed identifier yields nullable duration instead of a manufactured value.

V217: A release-certificate mismatch reports the actual APK certificate SHA-256 because certificates are public, but never prints, decodes, or weakens the keystore, passwords, or expected secret value.

V224: The hidden Android developer panel uses only developer-local static text, has no `diagnostic_*` Android resources, and never closes automatically after denied authentication.

V226: IP intelligence does not prove VPN permission loss or restoration. Legacy network-risk alerts remain read-only history after cutover and do not set current dashboard VPN suspicion.

V242: Play Integrity credential selection prefers direct JSON, then path, then Base64; every selected Base64 payload must decode to valid JSON before client construction, and malformed credentials remain unavailable unless required startup fails.

V243: Android in-app update integration uses the Play Core 2.1.0 install-model update constants with the Activity Result intent-sender contract, and the app module must compile under the repository's supported JDK before release checks.

V244: Android embeds only the non-secret `PLAY_INTEGRITY_CLOUD_PROJECT_NUMBER`; debug/generic builds remain usable when it is absent, while every `bundleRelease` Play AAB build fails when it is blank and direct APK signing inputs remain unchanged.

V245: Core Play Integrity credential precedence is direct JSON, then file path, then Base64 JSON; `PLAY_INTEGRITY_REQUIRED=false` is the safe default, `true` fails startup on unavailable or malformed credentials without a Google startup request, and no credential is logged.

V246: Android Standard Play Integrity uses the existing request-hash and server-verdict contract, and every unavailable/negative outcome remains telemetry-only with no call-site gate on enrollment, check-in, DNS/VPN, locks, FCM, or background workers.

V247: Authenticated `GET /api/device/update-policy` reads deployment-owned Android latest release/version metadata and a dev-owned minimum from `system_settings`, defaults an absent minimum to `0`, and returns no policy rather than blocking when the latest is absent, settings are malformed, or minimum exceeds latest; dev-only teacher endpoints can read both values and update only the minimum with audit logging. The deployment-owned latest advances only after the matching configured Play publication and the production health gate succeed, and remains unchanged when Play publication is disabled.

V248: The Android update coordinator caches valid policy, queries the Play in-app update API only in the foreground, starts flexible or immediate flows according to the pure policy decision, resumes/retries interrupted flows, and never replaces the existing background protection work.

V249: Tagged release verification retains the direct signed APK, additionally stages a separately upload-signed AAB plus SHA-256, requires the public project variable and Play-only signing inputs for the AAB, and the gated publisher job uses only `play-internal`/`internal` with a distinct publisher credential; production waits for that exact publish job when Play is enabled and passes a false readiness signal when it is disabled.

V250: The Android release job's AAB availability output references the exact prerequisite step ID used by the workflow, so missing Play inputs fail the publication gate rather than silently bypassing it.

V255: The Android app policy engine evaluates temporary block, always block, curfew, daily allowance, weekly allowance, then allowed; curfew overnight windows use the authoritative `school_timezone` start day and stronger blocks do not consume quota.

V256: Core check-in returns the final per-device app policy and monotonic revision; Android persists a policy only when its revision is newer and continues enforcing the last valid policy offline.

V257: Android per-app enforcement runs inside `VidiVpnService` with UsageEvents polling below two seconds while interactive, no active query loop without rules or while the screen is off, and a full-screen `TYPE_APPLICATION_OVERLAY` blocker with a launcher-only exit path.

V261: DNS silence detection and dashboard state share one effective warm-up deadline; iOS starts at the first successful management_ready_at (historical rows are backfilled from enrolled_at), Android remains enrollment-based, and an explicit caller grace value is authoritative.

V265: The first successful iOS TokenUpdate sets nullable `devices.management_ready_at` with `COALESCE`; later TokenUpdates do not reset it, and Android readiness behavior is unchanged.

V267: iOS app policy accepts only `always_block` and `temporary_block` for every rule mode; Android rule types and behavior remain unchanged.

V268: iOS MDM-inventory bundle identifiers remain actionable before their first policy rule, while Android retains its existing configured/effective-app filter.

V271: iOS bundle identifiers are validated against Apple's documented alphanumeric/hyphen/period character set (numeric-leading later components are legal) and remain fully separate from Android package validation in both Core and Dashboard.

V274: Missing-service, live-tunnel, lifecycle, worker and teacher recovery share one coordinator and its 2/5/15/30/60-second establishment backoff; every start revalidates enrollment, monitoring expectation, authorized dev stop and consent. Android foreground-start restrictions wait for a supported opportunity instead of a retry storm.

V275: Teacher Restart VPN is an ownership-checked durable request with one pending request per device, 60-second cooldown, five-minute expiry, signed-device command fetch/result delivery, and idempotent terminal results; FCM is only a content-free nudge and success requires a fresh active Vidi tunnel observation. Teacher nudges may use high priority with visible notifications, authenticated command fetch and a bounded callback start opportunity; ordinary nudges remain normal priority. Requested becomes Waiting for device after ten seconds.

V276: Three interruptions within ten minutes produce one existing-lifecycle incident; continued recovery uses bounded 2/5/15/30/60-second retry delays, including possible competing VPNs; ten continuously healthy minutes resolve the same episode. Brief reconnects do not clear history, and revoke alone is never competing-VPN or tampering proof.

V277: VPN operational diagnostics contain at most 32 recovery events and 32 interruptions, no browsing/DNS contents or credentials, and expose version/build/capability metadata. Teachers see actionable states; developer views expose the bounded technical history. No lockdown, full-tunnel routing, silent consent grant or Force Stop bypass is introduced.

V279: Android production releases derive `VIDI_API_BASE_URL` from the canonical `PRODUCTION_VIDI_URL` Actions variable and embed that origin as BuildConfig `API_BASE_URL`; artifact validation looks for the canonical origin and rejects the `vidi.example.com` placeholder alongside the existing placeholder/legacy endpoints. `PRODUCTION_PANEL_URL` remains a separate alternate-frontend smoke input and is never the new Android API identity. Existing installed clients may continue reaching their previously compiled panel origin through legacy proxy compatibility; no forced API redirect is introduced. Android authentication, Secure Lock, Accessibility, VPN, DNS, enrollment-token, and device-identity semantics are unchanged.

V282: Android DoH eligible failures count toward DNS degradation only while a validated, non-VPN network provides Internet; offline, unvalidated/captive-portal, and VPN-only connectivity reset the sequence and never degrade DNS protection. A DEGRADED circuit is never forced healthy by connectivity loss, and restored validated connectivity forces an immediate probe through the existing recovery semantics. The existing fallback-network eligibility rules (which intentionally accept unvalidated captive portals) are unchanged, and the Android status screen exposes DNS protection as its own row driven by the same server-derived `dns_status` as the top badge.

V283: Teacher Retry DNS check is an ownership-checked durable request available only for Android devices with server-derived degraded DNS, with one pending request per device, a 60-second cooldown and five-minute expiry. FCM is a content-free nudge; the signed-device check-in delivers the request and HMAC-authenticated result reporting uses `received`, `checking`, `recovered`, `still_degraded`, or `check_failed` with idempotent terminal results. A fail-closed forced probe (non-408 4xx or missing identity) disables emergency fallback through the existing breaker semantics but is reported as `check_failed`, never as `recovered` or `still_degraded`. An offline device remains pending until authenticated check-in or expiry and is never marked recovered by push delivery. Old clients remain compatible because the optional check-in field is ignored.

V284: Android Media Activity is collected only through the approved NotificationListenerService and `MediaSessionManager.getActiveSessions()`; no `MEDIA_CONTENT_CONTROL` permission, Device Owner requirement, extra foreground service, per-app allowlist, or third-party media API is introduced, and every active session (including multiple sessions from the same package) is tracked independently.

V285: Only `PlaybackState.STATE_PLAYING` wall-clock time is counted, using monotonic elapsed-time deltas; paused, buffering, stopped, connecting, skipping, error and every other non-PLAYING state never accumulate time, playback position and speed do not change observed Media Time, and persisted timestamps remain UTC.

V286: Logical Media Activity merges only when package name and exact trimmed non-empty title match the device-wide merge tail with no intervening media item; there is no time window, same-day limit or gap timeout, null titles never merge, blank metadata never erases a known title or splits, and a real title change while PLAYING splits at the metadata-change instant.

V287: A logical Media Activity below 10,000 ms observed PLAYING time is discarded when a different item becomes the merge tail; the sub-threshold merge tail may remain pending across process death so a matching resume can cross the threshold, and reported duration is interval-derived PLAYING time rather than first/last boundaries.

V288: Media Activity is queued in the durable device outbox with client-generated activity and interval ids, uploaded in bounded batches subject to connectivity and existing WorkManager backoff, checkpoints active playback about every 30 seconds, and recovers after process death only through the last checkpoint; retries are idempotent and original timestamps are preserved.

V289: Media Activity never stores or uploads album, artwork, artwork URIs or bitmaps, foreground/background/PiP state, screen state, Google or YouTube account identity, likes, subscriptions, comments or search history; it is never interpreted as HTML, never classified by content, never raises teacher alerts, never drives device degraded status, and never uses a hardcoded media package allowlist or denylist.

V290: Media Activity checkpointing is transition-driven: the single recurring checkpoint loop runs only while at least one MediaSession is `STATE_PLAYING`, is shared by simultaneous sessions, stops when the last session stops or is removed, restarts on later playback, and is cancelled on listener disconnect; an idle device never schedules a checkpoint timer or periodically writes DataStore.

V291: Unsynced valid Media Activity is never discarded by a local count limit. Records leave the durable outbox only when sub-threshold, fully interval-acknowledged and unable to merge again, or past the normal activity retention. A logical activity may hold any number of intervals; requests carry at most the shared 400-interval limit and a body-bounded subset, remain queued for later requests otherwise, and are acknowledged per interval id so no unsent interval is ever truncated and then marked uploaded.

V292: Media Activity is recorded only while the device holds an enrollment identity. Authoritative unenrollment clears the durable outbox and invalidates in-memory state, media observed while unenrolled never enters the outbox or uploads under a later device id, and a fresh enrollment resyncs active sessions so observation restarts at the new enrollment point.

V293: Live MediaSession identity uses token equality through a collision-safe internal index and never hash codes, so distinct active sessions cannot be conflated while multiple same-package sessions remain supported. A continuous PLAYING interval's effective persisted span always matches its monotonic played duration (`started_at + played_ms` with a 1 ms floor), so wall-clock jumps can neither fabricate nor remove Media Time and interval clipping stays consistent.

V294: Media Activity checkpoint cadence is gated on enrollment as well as playback: an unenrolled collector starts no timer even when Android reports active PLAYING sessions, unenrollment stops an active cadence immediately, playback transitions while unenrolled cannot restart it, and a fresh enrollment starts one cadence only when a session is actually playing.

V295: Media Activity uploads are bound to the enrollment that produced them. The durable outbox is stamped with a non-secret enrollment generation that changes on every enrollment, including reactivated devices that reuse the signed token payload; the media request carries the captured token explicitly and the shared interceptor never overwrites an explicit `X-Device-ID`; the worker re-verifies the exact token and generation immediately before sending and aborts otherwise; and authoritative unenrollment cancels the media upload work and clears the outbox. A batch captured under one enrollment can never be sent under another.

V296: Media Activity duration and overlap are independent of the device wall clock: monotonic elapsed time is authoritative, timestamps are projected onto an authenticated trusted anchor (see V300), sequential intervals cannot falsely overlap, genuinely concurrent sessions keep their exact overlap, process recreation preserves accounting, and an elapsedRealtime reset after reboot is handled without manufacturing or removing time.

V297: Per-interval results are complete: a valid activity with some invalid intervals persists the valid siblings, reports their ids as committed, and reports the invalid ids as rejected when safely identifiable; unparseable ids are reported back, duplicate ids are handled deterministically by the unique constraint, retries stay idempotent, and no interval is left in neither state. Batch-level HTTP 400/413/422 never deletes local telemetry: 413 splits the request size and retries, 400/422 retry with backoff and quarantine the batch locally after repeated attempts so later activity is never blocked; only item-level rejections in an HTTP 200 response remove exact items.

V298: Retention applies to the merge tail without losing merge identity: expired intervals are removed from every record, retained aggregates are recomputed, and package + exact title identity survives with zero intervals so the no-time-limit merge rule still holds while expired playback can never satisfy the 10-second threshold. Retention runs on checkpoint and whenever pending upload state is inspected or reconnected, without waiting for a MediaSession event. Continuous PLAYING intervals are accepted up to the 30-day retention horizon and are never split into separate logical activities.

V299: Media Activity uploads are bound to a server-generated enrollment instance. Core generates and returns a fresh `media_enrollment_generation` on every Android enrollment/reactivation (including reactivated rows that reuse the signed token payload) and on authenticated heartbeats; Android persists it next to the token, stamps the outbox with it, sends it in `X-Vidi-Enrollment-Generation`, and re-verifies token and generation immediately before sending. Core authenticates `X-Device-ID` normally and additionally rejects a missing, malformed or stale generation with 400/409 without persisting anything, so a batch captured under one enrollment can never be attributed to another.

V300: Media Activity UTC timestamps derive from the authenticated Vidi server-time anchor rather than the device wall clock. Each interval retains its monotonic coordinate and is projected as `trusted_server_time + (elapsed - anchor_elapsed)`; forward or backward wall-clock changes cannot alter duration, ordering or overlap, concurrent sessions keep their exact overlap, playback before any anchor is retained as untrusted and uploads only after the post-enrollment heartbeat anchor reprojects the whole local timeline, a persisted anchor from a previous boot is treated as unavailable, and reboot-orphaned intervals are finalized relative to the fresh anchor without preserving poisoned future timestamps.

V301: A continuously PLAYING session is rolled into bounded internal intervals at one-hour boundaries during the checkpoint cadence: the logical activity, package and title are unchanged, segments are contiguous with no gap, STATE_PLAYING continues uninterrupted, total duration is exact, ongoing playback becomes uploadable without a pause, and every interval stays far below Core's defensive maximum.

V302: Batch-level 400/413/422 responses bisect the request before any quarantine; only at the minimum unit, after retries, are the failing intervals quarantined. Quarantine is interval-scoped and never poisons the package + exact title merge identity, later playback on the same item uploads normally, one failing batch cannot suppress unrelated activities, and a 409 enrollment-generation closure abandons the stale batch without retry or deletion.

V303: Monotonic Media Activity coordinates and persisted trusted anchors are scoped to an explicit Android boot identity (`Settings.Global.BOOT_COUNT`). An anchor or interval from a previous boot is never projected merely because the current elapsed clock later exceeds its old value; same-boot intervals at lower elapsed coordinates still project; process restart within one boot continues normally; already-trusted previous-boot intervals keep their established UTC values; unanchored previous-boot intervals are discarded rather than uploaded with device-wall timestamps; and the Android wall clock is never authoritative media time.

V304: Local Media Activity retention never uses the device wall clock. Trusted intervals use trusted UTC retention, same-boot untrusted intervals age by monotonic elapsed time, and previous-boot untrusted data is dropped. Changing the Android clock forward or backward cannot delete or retain untrusted media by more than its real monotonic age.

V305: The 10-second upload threshold is measured over time that is represented or representable server-side: already-acknowledged intervals plus trusted, non-quarantined intervals. Quarantined, untrusted and removed intervals never satisfy the threshold, while previously uploaded time does, so returned-to playback after an acknowledged upload may upload quickly but quarantined playback must accumulate fresh trusted duration.
