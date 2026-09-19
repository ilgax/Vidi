# Android Protection Health and recovery

For current Android lock and Accessibility acceptance use
[Accessibility and Secure Lock](android-accessibility-secure-lock.md). Android
Secure Lock is unlock-only, enforced locally by a pre-attached overlay and Device
Admin system locking. The legacy LockActivity presentation checks below remain
historical compatibility checks, not the primary Secure Lock acceptance path.

This runbook exercises protection-health reporting, alert recovery, revisioned
lock reconciliation, and restart behavior against the isolated development stack. It
does not contact production, publish an image, create a release, or change
production data.

## Prerequisites

- Complete the setup in
  [Android emulator development](android-emulator.md), including matching local
  Firebase client and Admin credentials.
- Use a Google Play-enabled API 35 emulator and the Android debug build.
- Set Android **Private DNS** to **Off**.
- Turn Chrome Secure DNS off (`Settings > Privacy and security > Use Secure
  DNS`). Vidi cannot inspect Chrome's setting from an unmanaged Android app, so
  this remains a manual prerequisite.
- Grant notification, VPN, Device Admin, Usage Access, overlay, and
  full-screen-intent access. Enable Notification Access when testing notification
  suppression; it is separate from permission to show Vidi notifications.

Start the isolated stack without resetting its database:

```powershell
.\scripts\dev.ps1 init
.\scripts\dev.ps1 up
.\scripts\dev.ps1 status
```

Open `http://localhost:5173`, sign in, and open the enrolled Android device.
The Vidi status screen and dashboard Protection Health panel should show a
recent server-generated report time. Check the applicable health signals:

1. VPN active
2. Device Admin active
3. notifications allowed
4. full-screen intent allowed
5. system Private DNS off
6. Usage Access allowed
7. overlay permission allowed
8. Notification Access allowed when required for notification suppression
9. DNS protection monitored, rather than emergency fallback

The DNS protection row shows **Monitored DNS active** in the healthy state and
**Emergency fallback active** in the degraded state. It is driven by the same
server-derived `dns_status` as the top badge, so a "Degraded protection" badge
always comes with a red DNS row. System Private DNS remains a separate check
because it validates a different Android setting. "DNS degraded" specifically
means Vidi DoH repeatedly failed while Android had a validated non-VPN
Internet connection; missing/unvalidated connectivity never degrades DNS
protection. Teachers can send **Retry DNS check** from the dashboard for
Android devices that currently show degraded DNS.

VPN diagnostics also report Always-on/lockdown observations, monitoring
expectation and recovery state. Always-on is recommended, not required to start
monitoring. Unknown or stale observations do not prove it was disabled. Use the
[VPN resilience guide](android-vpn-resilience-v2.md) for those acceptance cases.

The status screen provides a repair action for each check. Returning from
Android Settings refreshes health and schedules an immediate check-in.

## Permission failure and recovery

Exercise one check at a time. After each revocation, keep the device online and
confirm the dashboard updates live before repairing it.

| Check | Degrade | Repair |
| --- | --- | --- |
| Device Admin | Settings > Security and privacy > More security settings > Device admin apps; disable Vidi | Use **Grant Device Admin** in Vidi and activate it |
| VPN | Settings > Network & internet > VPN; forget or disconnect Vidi | Use **Start monitoring** in Vidi and approve VPN consent |
| Notifications | Settings > Apps > Vidi > Notifications; disable notifications | Use **Allow notifications** in Vidi |
| Full-screen intent | Settings > Apps > Special app access > Full screen alerts; disable Vidi | Use **Allow full-screen lock alerts** in Vidi |
| Private DNS | Settings > Network & internet > Private DNS; choose Automatic or a provider hostname | Use **Set Private DNS to Off** in Vidi, select **Off**, and save |
| Usage Access | Disable Vidi under Special app access > Usage access | Restore Usage Access and return to Vidi |
| Overlay | Disable Display over other apps for Vidi | Restore overlay permission and return to Vidi |
| Notification Access | Disable Vidi's notification-listener access | Restore Notification Access and return to Vidi |

For every individual failure, confirm that the health item changes without
clearing enrollment or triggering an automatic lock. Current
[Alerts v2](alerts-v2.md) uses separate incidents, not a generic
`protection_degraded` row or score-driven alerts:

- Explicit Device Admin loss creates immediate Critical Attention and teacher
  push; Usage Access loss creates immediate Critical Attention without push.
- Explicit Accessibility disabled after its disclosure was presented creates
  immediate Critical Attention and teacher push; restoration resolves immediately.
  Unreported/setup-incomplete/offline status alone never creates this incident.
- VPN loss follows its delay and recovery rules. Consent-required or repeated
  interruption incidents can own the outage; a brief reconnect is not sustained
  recovery.
- Notification Access or overlay loss becomes Warning after 30 seconds.
  Attention and Critical escalation require an applicable blocking policy.
  Notification display permission, full-screen intent and Private DNS health
  are not independent incident detectors.
- Repeated reports update the same active incident. Acknowledging it does not
  resolve it. Fresh healthy evidence resolves according to the type's stability
  window; ordinary permission incidents use five minutes.

Use All Activity as well as Attention, and account for monitoring schedules,
student mutes and developer mode when checking visibility. Unknown health
does not prove consent revocation or deliberate interference. Full-screen
intent is `not_required` below the Android version requiring explicit access.

## Offline lock reconciliation

1. Note the current wall-clock time.
2. Disable the emulator's network:

   ```powershell
   adb shell svc wifi disable
   adb shell svc data disable
   ```

3. From the dashboard send a custom lock with a unique message and image URL.
   The dashboard should report **Waiting for device reconciliation** if the
   Firebase send fails after the desired state is persisted.
4. Restore connectivity:

   ```powershell
   adb shell svc wifi enable
   adb shell svc data enable
   ```

5. Confirm the network callback schedules a debounced check-in and the exact
   persisted message and image arrive within 60 seconds. The 15-minute periodic
   worker is only the fallback.
6. Disable connectivity again, issue **Unlock**, restore connectivity, and
   confirm both the lock activity and lock notification clear within 60
   seconds.

Firebase carries only a check-in nudge. Every authenticated heartbeat returns
the complete server-authoritative desired state with its monotonic revision.
An accepted Android lock remains active offline, regardless of timestamps;
only a newer authenticated Unlock revision releases it.

## Restart recovery

While a custom lock is active, run each scenario separately:

1. Force-stop and reopen Vidi. Confirm enrollment persists and local persisted
   lock enforcement resumes without waiting for a heartbeat. Force-stop itself
   is an OS limitation; Vidi cannot guarantee execution while force-stopped.
2. Restart Core and the development gateway:

   ```powershell
   docker compose --env-file day2.env --project-name vidi-day2 -f docker-compose.yml -f docker-compose.dev.yml restart core gateway
   ```

3. Wait for both services to recover, then confirm the same lock content and
   revision remain active.
4. Restart the emulator and reopen Vidi. Confirm enrollment, monitoring,
   protection health, and the authoritative lock recover.
5. Unlock from the dashboard and confirm the activity and notification clear.

After the restart scenarios, browse a normal site in Chrome and confirm DNS
activity remains visible. Confirm the dashboard heartbeat time continues to
advance and the device identity has not changed.

## Lock presentation timing

The lock activity uses a local non-black window background and a local image
placeholder. A remote image is never on the first-frame path.

Clear Logcat, then capture timestamps:

```powershell
adb logcat -c
adb logcat -v epoch -s VidiFCM HeartbeatWorker ActivityTaskManager
```

Measure from either the Firebase receipt log or heartbeat reconciliation log to
the first `LockActivity` display event. The local presentation interval must be
under two seconds. Record Firebase send-to-receipt latency separately; external
network delivery is not part of the local render interval. A prolonged black
frame is a failure even if the remote image eventually loads.

## Diagnostics

```powershell
.\scripts\dev.ps1 status
python scripts/tests/day2_gateway_smoke.py
docker compose --env-file day2.env --project-name vidi-day2 -f docker-compose.yml -f docker-compose.dev.yml logs --tail 150 core gateway
adb logcat -s VidiFCM VidiVpn HeartbeatWorker
```

- **Health says Not reported:** install the current debug APK, reopen Vidi, and
  inspect the Core check-in logs.
- **Incident does not resolve:** confirm fresh positive recovery evidence for
  that incident and allow its stability window. Unknown or absent reports do
  not establish recovery.
- **Offline command does not reconcile:** verify the underlying network
  returned, gateway health is available from the emulator, and WorkManager is
  not force-stopped.
- **Custom image appears late:** this is acceptable only for the remote image;
  the local window background and placeholder must already be visible.
- **DNS activity is absent:** recheck both system Private DNS and Chrome Secure
  DNS, then verify the Vidi VPN and DNS service.

## Safe cleanup

Stop the containers while retaining the isolated development data:

```powershell
.\scripts\dev.ps1 down
```

Use `.\scripts\dev.ps1 reset -ConfirmReset` only when disposable development
records may be deleted. It removes only the named `vidi-day2-postgres-data` volume.
Emulator app data is never cleared automatically.
