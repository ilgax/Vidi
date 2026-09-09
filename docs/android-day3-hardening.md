# Android Day 3 protection and recovery runbook

This runbook exercises protection-health reporting, alert recovery, revisioned
lock reconciliation, and restart behavior against the isolated Day 2 stack. It
does not contact production, publish an image, create a release, or change
production data.

## Prerequisites

- Complete the setup in
  [`android-day2-demo.md`](android-day2-demo.md), including matching local
  Firebase client and Admin credentials.
- Use a Google Play-enabled API 35 emulator and the Android debug build.
- Set Android **Private DNS** to **Off**.
- Turn Chrome Secure DNS off (`Settings > Privacy and security > Use Secure
  DNS`). Vidi cannot inspect Chrome's setting from an unmanaged Android app, so
  this remains a manual prerequisite.
- Grant notification, VPN, Device Admin, and full-screen-intent access.

Start the isolated stack without resetting its database:

```powershell
.\scripts\dev.ps1 init
.\scripts\dev.ps1 up
.\scripts\dev.ps1 status
```

Open `http://localhost:5173`, sign in, and open the enrolled Android device.
The Vidi status screen and dashboard Protection Health panel should show all
five checks as healthy with a recent server-generated report time:

1. VPN active
2. Device Admin active
3. notifications allowed
4. full-screen intent allowed
5. system Private DNS off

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

For every individual failure:

- the failed check becomes degraded in Vidi and the dashboard;
- Alerts v2 observes reliable protection signals as separate typed incidents, using its per-type timing and confirmation rules;
- repeated reports update the existing unresolved incident;
- no automatic lock is triggered;
- recovery resolves the incident according to its stability rule and updates the dashboard live.

See [Alerts v2](alerts-v2.md) for the current severity, attention and notification policy.

`unknown` VPN state and unreadable Private DNS state are intentionally
degraded. Full-screen intent is `not_required` below the Android version that
requires explicit access.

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

Firebase commands carry a monotonic lock revision. Duplicate, stale, and
out-of-order Firebase commands must be ignored. Every heartbeat returns the
complete server-authoritative desired state, including the revision, so a
missed Firebase command is repaired after connectivity returns. An expired
lock reconciles as unlocked without decreasing its revision.

## Restart recovery

While a custom lock is active, run each scenario separately:

1. Force-stop and reopen Vidi. Confirm enrollment persists and the next
   heartbeat restores the authoritative lock.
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

- **Health says Not reported:** verify the installed debug APK contains the Day
  3 build, reopen Vidi, and inspect the Core check-in logs.
- **Alert does not resolve:** confirm all five required checks are healthy; one
  remaining degraded or unknown check correctly keeps it open.
- **Offline command does not reconcile:** verify the underlying network
  returned, gateway health is available from the emulator, and WorkManager is
  not force-stopped.
- **Custom image appears late:** this is acceptable only for the remote image;
  the local window background and placeholder must already be visible.
- **DNS activity is absent:** recheck both system Private DNS and Chrome Secure
  DNS, then verify the Vidi VPN and DNS service.

## Safe cleanup

Stop the containers while retaining the isolated Day 2 data:

```powershell
.\scripts\dev.ps1 down
```

Use `.\scripts\dev.ps1 reset -ConfirmReset` only when disposable Day 2 server
records may be deleted. It removes only the named Day 2 PostgreSQL volume.
Emulator app data is never cleared automatically.
