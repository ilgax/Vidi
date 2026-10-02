# Android VPN Resilience v2

## Architecture and limits

Vidi uses the shared `VpnRecoveryCoordinator` and generation-owned tunnel lifecycle. Heartbeat, the durable recovery worker, boot, user unlock, package replacement, app foreground, and authenticated teacher requests reconcile through `VidiVpnService.reconcile`. A live service owns tunnel recovery. A missing service uses the same coordinator lease to request a foreground service; service startup revalidates enrollment, monitoring expectation, developer mode and consent. Explicit stop uses `stopService` without creating a service merely to stop it. Blocking/stealth bypasses do not change the monitoring expectation.

Establishment backoff remains **2/5/15/30/60 seconds**. A persisted missing-service lease also survives process recreation. A classified Android foreground-start restriction waits for another app-foreground, boot/unlock/update or authenticated high-priority FCM callback opportunity; workers do not repeatedly attempt a forbidden start. Missing-service wakes that arrive during backoff schedule the remaining delay. WorkManager is a durable wake mechanism, not an exemption from Android policy. START_STICKY remains enabled. No consent UI launches in the background.

The interruption episode is independent of establishment retry state: **3 losses in a rolling 10 minutes** mark repeated interruption; **10 uninterrupted healthy minutes** clear the episode. Brief successful reconnects retain the history. Repeated losses keep retrying: the third loss waits **2 seconds**, then continued losses use **5/15/30/60 seconds**, capped at 60 seconds. The same bound applies if another VPN is observed; there is no five-minute protection blackout. Teacher requests share these deadlines and the coordinator lease. `onRevoke()` is recorded as `revoked_or_replaced`, never as proof of student misconduct. A separately observable VPN network after Vidi has been down for at least five seconds can add `possible_vpn_conflict`; this settling interval avoids mistaking a just-closed Vidi network for a replacement. No competing package identity is promised.

The current Alerts v2 `ObserveIncident` engine is reused: one open `vpn_repeated_interruptions` incident per device, one confirmed `vpn_always_on_disabled` setup incident, and an actionable, non-tamper `vpn_consent_required` incident. New VPN health never writes the retired `alerts` table. Existing `vpn_offline` timing remains unchanged: a transient loss stays informational for **60 seconds**, with normal sustained-loss Attention after **five minutes**. Consent-required and a confirmed repeated-interruption episode are actionable immediately; repeated episodes honor monitoring schedules. All types retain the engine's teacher preferences, muting, history and deduplication. Other protection problems retain their existing semantics. Unknown/stale Always-on does not create a disabled incident or resolve a previously confirmed setup incident. Fresh enabled observation resolves that setup incident. Explicit dev-mode suppression remains in force. An intentional monitoring stop retires VPN incidents with a monitoring-ended history entry, without claiming tunnel recovery. Generic `vpn_offline` is rooted under an open consent or repeated-interruption cause; when both apply to the outage, consent owns Attention. The generic outage retains its timeline and reappears if the specific cause clears while protection remains down. Always-on setup remains separate.

Always-on and lockdown are separately observed through the live service's public APIs on API 29+. An unavailable/failed/stale observation is `not_currently_verified`; its last values and verification time survive. Freshness is **5 minutes**, and the dashboard ages out offline health too. The student setup item opens `Settings.ACTION_VPN_SETTINGS`. Always-on is recommended; it is not a prerequisite to starting Vidi. Vidi never enables lockdown, changes routing, grants consent, or becomes a full-tunnel forwarder as part of this feature.

The local operational history is capped at **32 events and 32 interruptions**. It contains no DNS contents, browsing history, exception messages, or credentials. Command receipt/result storage contains one pending/latest request and at most 32 completed request IDs; identity binding uses a fingerprint, not a duplicate credential. Health uploads include version name/code, API level, recovery capability 2, and `VIDI_BUILD_ID` or the GitHub workflow's `GITHUB_SHA` (otherwise `local`). Diagnostics are visible in the Android developer console and the dashboard's developer-only expander. Teachers see actionable summaries.

## DNS degradation and recovery

**"DNS degraded" means Vidi DoH repeatedly failed while Android had a
validated, non-VPN (physical) Internet connection.** The DNS circuit breaker is
separate from tunnel restart. Five consecutive eligible DoH infrastructure
failures within fifteen seconds can enter degraded mode. Eligible failures
include transport/timeouts, HTTP 408/5xx and malformed DoH responses. Valid DNS
answers, including blocked/NXDOMAIN responses, do not open the circuit. HTTP
429 and other non-408 4xx responses never authorize fallback; missing identity
or an authorization failure disables it.

Eligible failures only count toward the threshold while a validated,
non-VPN network is available. The check is deliberately separate from fallback
network selection, which still accepts unvalidated captive-portal networks:

- If the device is offline, on an unvalidated/captive-portal network, or only
  Vidi's own VPN reports Internet, the current failure sequence resets and the
  failure does not count. Offline connectivity can no longer degrade DNS
  protection.
- Losing validation while MONITORED resets the partial sequence. Restoring
  validation starts a clean sequence and forces an immediate DoH probe instead
  of waiting for the 30-second cadence.
- Android's VALIDATED flag is sticky: a Wi-Fi network whose uplink dies (or a
  background cellular network) can still look validated. So meeting the
  threshold does not open the circuit directly. The device first requests
  HTTPS `generate_204` endpoints through the underlying network; only a 204
  confirms the Internet works and opens the circuit. Otherwise the failure
  sequence is discarded, DNS stays MONITORED (failing closed), and Android is
  asked to re-validate the network via `reportNetworkConnectivity`.
- Losing validation while already DEGRADED keeps the circuit DEGRADED with its
  emergency fallback; connectivity loss never marks protection healthy.
- A restored validated connection plus a successful forced probe recovers
  toward MONITORED through the existing state machine (a successful probe
  enters RECOVERING and one immediate confirmation probe completes recovery).
  A failed probe remains DEGRADED. The device is never briefly marked healthy
  before the retry finishes.

Degraded mode uses the current usable, non-VPN underlying network's resolver
and reports `dns_protection=degraded` with bounded reason/duration telemetry.
Vidi filtering and monitoring are unavailable for fallback queries. The tunnel
can remain active, so an active VPN alone does not prove monitored DNS.
Thirty-second probes and a successful recovery trial restore monitored DoH;
idle recovery also requires successive successful probes. A network change
re-arms probing but never marks protection healthy by itself.

The Android status screen exposes a dedicated **DNS protection** row
(`Monitored DNS active` / `Emergency fallback active`) driven by the same
server-derived `dns_status` as the top badge, so a "Degraded protection" badge
can never coexist with an all-green protection list. System Private DNS remains
a separate check.

## Authenticated teacher request lifecycle

1. `POST /api/teacher/devices/{id}/vpn-recovery` checks teacher ownership and an enrolled Android device reporting capability 2.
2. A transaction locks the device, enforces one pending request, a **60-second cooldown** and **5-minute expiry**, and records the requester. Concurrent/duplicate clicks return the same pending request and send no additional push. After completion, clicks inside the cooldown return 429.
3. An explicit teacher request uses a dedicated high-priority, five-minute-TTL nudge carrying only `action=vpn_recovery_checkin` when the device reports that its recovery notification can be displayed. It carries no command, request ID, identity, or credentials. Otherwise it uses the existing normal-priority `action=checkin`; ordinary nudges remain normal-priority. Only a newly created request sends a nudge. Android checks delivered priority and current notification availability, immediately shows a local status notification, then fetches authenticated check-in and invokes the shared controller within a **four-second callback budget**. Original priority or a marker alone grants no start opportunity. WorkManager never inherits that callback opportunity; a slow/failed fetch, downgraded delivery or denied notification uses durable check-in instead. Android start restrictions are still caught.
4. The signed-device check-in response carries `vpn_recovery_request`. Old clients omit the optional capability and continue checking in normally.
5. Android durably records receipt and checks expiry before invoking the shared recovery controller. In the FCM callback, receipt/result delivery is deferred to preserve the short start opportunity; the result endpoint atomically records receipt if it has not arrived separately. Outside that callback, receipt is posted before reconciliation. Reports use `POST /api/mdm/checkin/vpn-recovery` with the same HMAC device-token verification. Asynchronous consent, foreground-start restrictions and intentional stops become actionable final results rather than remaining recovering until expiry.
6. Healthy devices report `already_running` without teardown. `succeeded` and `already_running` require an active Vidi tunnel observed at report time. A service-start or push result is never success. A bounded delivery worker retries receipt/results; it does not reconnect VPNs. Heartbeats can also upload the persisted result.
7. Server transactions enforce device binding, expiry, monotonic receipt and terminal-result idempotency. Requested, received and final events enter the existing activity audit trail, without internal retry spam. `GET` returns the most recent 20 requests. Per-device request storage retains at most 100; normal audit retention follows existing policy. Expiry is reconciled on request creation, authenticated command fetch/report and teacher status reads, including offline-device reads.

## Teacher DNS retry

When a teacher sees `DNS: Degraded` on an Android device, the dashboard offers
**Retry DNS check**. It reuses the VPN recovery durable-command philosophy and
never treats push delivery as recovery:

1. `POST /api/teacher/devices/{id}/dns-retry` checks teacher ownership and that
   the device is Android with currently server-derived degraded DNS. A
   transaction locks the device, enforces one pending request, a **60-second
   cooldown** and a **5-minute expiry**, and records the requester. A
   non-degraded or non-Android device returns 409.
2. A best-effort high-priority, five-minute-TTL nudge carrying only
   `action=dns_retry_checkin` wakes the device. It contains no request ID,
   identity, or credentials, and a delivered push is never reported as success.
3. The signed-device check-in response carries `dns_retry_request`. Old clients
   ignore the unknown field and remain compatible; the request simply expires.
4. Android durably records the request and runs a bounded check worker. If the
   VPN/DNS controller is running it forces an immediate DoH probe (never
   restarting the VPN); otherwise the request stays pending for a later
   authenticated check-in. The retry always performs a real DoH request even
   when the local breaker is already MONITORED, and the result is derived from
   that probe outcome: a fail-closed rejection (non-408 4xx or missing
   identity) disables emergency fallback and is reported as the distinct
   `check_failed` result, never `recovered` and never `still_degraded`
   (the breaker was intentionally taken out of degraded mode). Results are
   reported with the same HMAC device-token verification at
   `POST /api/mdm/checkin/dns-retry` using `received`, `checking`,
   `recovered`, `still_degraded`, or `check_failed`. An offline device is
   represented truthfully as still pending/waiting and cannot be marked
   recovered by a push.
5. Server transactions enforce device binding, expiry, monotonic receipt and
   terminal-result idempotency. Requested/received/final events enter the
   activity trail. `GET` returns the most recent 20 requests and reconciles
   expiry, including for offline devices.

## Deployment before tablet testing

- Deploy matching **Admin**, **Core**, and **dashboard/proxy** release builds through the [production deployment script](production-deployment.md), which enforces Admin migrations and MDM initialization before Core startup. Core appends the named transactional startup migrations `android_vpn_resilience_20260909` (`vpn_recovery_requests` and its pending-request/history indexes) and `android_dns_retry_20260919` (`dns_retry_requests`, its pending-request/history indexes, and the terminal `check_failed` result). VPN incidents use the existing Alerts v2 schema and indexes. Existing Alembic migrations must already be current; this feature introduces no separate Alembic step. Restarting Core applies the new migrations once. Do not mark migrations applied manually.
- Old Android clients remain compatible. Restart VPN becomes available after the new Android build's first authenticated protection-health check-in. Confirm the diagnostics report capability **2**, the expected app version/code and build ID.
- Use an APK signed with the certificate of the installed app, and a production/test server URL reachable by the tablet. A local debug APK defaults to `10.0.2.2` and cannot replace a production-signed install. Installing a test build does not change the server's minimum-version policy.
- Ensure the device can receive notifications and FCM is configured. Normal-priority delivery can be delayed by Doze/offline conditions; foreground check-in remains a supported path.

## SM-X610 manual matrix

Use an enrolled test student. Record Android/One UI version and the build ID. On Samsung, search Settings for **VPN**, or use **Connections → More connection settings → VPN**. Vidi's **Open VPN settings** button avoids menu-name differences. Leave **Block connections without VPN** off throughout. Open teacher device details and the Android developer console before each case; use **Refresh VPN diagnostics** after the event. Never infer success solely from DNS traffic, a push, or a service-start request.

| Case | Exact steps | Expected result / recovery owner |
| --- | --- | --- |
| Baseline | Install the matching-signed release/test build, open Vidi, approve VPN if asked, browse a normal site, and open device details. | Vidi tunnel running; capability 2/build metadata visible; DNS and app blocking behave as before. |
| Vidi Always-on enabled | Open VPN settings, tap Vidi's gear, enable Always-on, leave lockdown off, return to Vidi. Refresh diagnostics and wait for check-in. | Verified enabled and lockdown false. Android Always-on can also restart the service independently. |
| Always-on disabled | Disable only Always-on while keeping Vidi connected; return to Vidi. | Confirmed disabled/setup item and one setup incident; VPN continues running. Enabling it again and returning resolves the same incident. |
| Unavailable/stale observation | While Always-on was last verified, stop/disconnect Vidi; inspect details immediately and again after five minutes without new health. | Not currently verified with last known value/time; never a fabricated disabled observation. |
| One disconnect | With Always-on off, disconnect Vidi once in system VPN settings and leave the app in background. | Live-service recovery starts after about two seconds when consent remains usable. A successful three-second recovery produces no VPN-only attention incident. If Android requires consent, tap repair notification and approve in foreground. |
| Repeated disconnects | Disconnect three times inside ten minutes, letting it reconnect between the first two losses. | One repeated-interruption incident; recovery continues at the bounded 2/5/15/30/60-second rate and never deliberately waits five minutes. A brief reconnect does not resolve it. After recovery, leave Vidi continuously healthy for ten minutes, then refresh/check in; the same incident resolves. |
| Process/service death | Optional fault injection over an already authorized test ADB connection: `adb shell am crash dev.ilgax.vidi`. Do not substitute force-stop. Test once with Always-on off and once enabled. Then reopen Vidi if needed. | Process death may prevent any immediate callback. START_STICKY/Android Always-on can restore service; next permitted Vidi reconciliation recovers or records restriction/consent-required. No duplicate tunnel. Diagnostics identify service loss when prior active state survived. |
| Reboot / unlock | Reboot the SM-X610, unlock it, wait for network, then inspect device details. Repeat with Always-on on/off. | Boot/unlock reconciliation plus Android Always-on where enabled. If Android denies background start, repair notification points to opening Vidi. No monitoring after an intentional stop. |
| App update | Install a newer matching-signed APK over this build while monitoring is running. Unlock/open the app. | Package-replacement reconciliation, enrollment retained, updated version/build metadata, one active tunnel. |
| Active apps → Stop | Open the notification shade's Active apps control, stop Vidi, inspect details, then open Vidi explicitly. | Android may terminate the whole app without lifecycle callbacks. Background recovery is best effort; opening Vidi is a permitted recovery opportunity. |
| Force stop | Settings → Apps → Vidi → Force stop. Leave the app closed; click Restart VPN on the dashboard. Then explicitly launch Vidi. | Automatic recovery/push delivery is not guaranteed or expected while force-stopped. Request waits/expires. Android intentionally blocks the app; user launch is required. Never claim a force-stop bypass. |
| Consent removed | In system VPN settings forget/revoke Vidi's authorization if exposed; otherwise authorize another test VPN. Request Restart VPN while Vidi is backgrounded. | Consent-required if Android reports preparation necessary; no background dialog. Tap Vidi's repair notification, approve in foreground, then inspect fresh tunnel confirmation. |
| Ordinary competing VPN | With Vidi Always-on off, authorize/start a second ordinary test VPN. Repeat takeover attempts within ten minutes. | Conservative revoked/replaced events; possible conflict only with observable other-VPN evidence, no student accusation or package claim. Continued competition is rate-limited to the same bounded retry delays, never a five-minute blackout. Disable the other VPN and repair Vidi. |
| Other VPN selected Always-on | In system VPN settings enable Always-on for the other VPN, then open/request Vidi recovery. | Android may refuse Vidi establishment/authorization. Action required is reported. User must change system VPN selection; Vidi cannot override it or enable lockdown. |
| Offline/delayed teacher request | Disconnect the tablet network; click Restart VPN. Reconnect within five minutes, open Vidi. Repeat, but wait over five minutes before reconnecting. | First request is fetched/authenticated and reports actual result. Second expires and is not executed; push alone never changes either to success. |
| Duplicate teacher click | Use two dashboard tabs to click Restart VPN at nearly the same time. Repeat after completion but within 60 seconds. | One pending request/push. Completed request is protected by cooldown. Requested/received/final activity appears once per real request. Requested remains visible for the first ten seconds, then Waiting for device. A delayed history read cannot erase the submitted request. |
| VPN already recovered | Disconnect once, let automatic recovery finish, then click Restart VPN. | `already_running`; last successful establishment time does not change and browsing is not interrupted. |
| Urgent missing-service delivery | With notifications enabled and capability 2 checked in, kill the process/service without Force Stop. Leave Vidi backgrounded and click Restart VPN. Repeat in Doze, with the recovery notification disabled, and with delayed network responses. | A delivered high-priority nudge shows a visible notification, fetches the authenticated command and attempts shared recovery during the callback. Normal/downgraded delivery or slow fetch falls back to durable check-in without claiming an FGS exemption. No push alone reports success. |
| Intentional stop / dev mode / unenroll | Stop monitoring through its authorized existing flow, request Restart VPN and reopen/reboot. Repeat with authorized dev mode, then with server removal/unenrollment. | No resurrection; existing VPN Attention incidents retire as monitoring ended. Teacher result is monitoring-not-expected; removed identity cannot execute/report commands. Exit dev mode/start monitoring explicitly to resume. Stealth/app-block bypass alone still keeps monitoring running. |

For every failure capture the developer diagnostics, request ID, requested/received/final times and build ID. ADB is optional for injecting a crash; routine diagnosis should use these views. OEM restrictions, missing consent, another Always-on selection, Active apps Stop and Android Force Stop cannot be reliably overcome by application code.

## Automated verification

Run from module roots: `go test ./...`, `go vet ./...`, `golangci-lint run ./...`; `VIDI_TEST_POSTGRES_URL=... go test -tags=integration ./internal/api -run 'Test(VPN(RecoveryPostgresLifecycle|ResilienceIncidentsPostgres)|DNSRetryPostgresLifecycle)' -count=1`; Admin `pytest tests`, Ruff and mypy checks; dashboard `npm run build`; Android `./gradlew testDebugUnitTest lintDebug assembleDebug`. The PostgreSQL tests create/drop their own random schema, run the exact migrations twice, and exercise concurrent clicks, signed results, cross-device rejection, expiry, cooldown, offline-pending requests and incident deduplication/resolution.

Platform references: [VpnService observation/preparation APIs](https://developer.android.com/reference/android/net/VpnService), [background foreground-service restrictions](https://developer.android.com/develop/background-work/services/fgs/restrictions-bg-start), [VPN lifecycle and Always-on](https://developer.android.com/develop/connectivity/vpn), [Firebase priority, notification visibility and callback limits](https://firebase.google.com/docs/cloud-messaging/android-message-priority).
