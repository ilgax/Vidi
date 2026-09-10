# Android screen time and policy testing

This runbook exercises teacher-triggered screen-time snapshots, per-app blocking, and DNS category policy on the [isolated emulator stack](android-emulator.md). It does not contact production, publish images, or collect usage continuously.

## Prerequisites

- Start the isolated stack with `./scripts/dev.ps1 up` and confirm `./scripts/dev.ps1 status` reports the gateway, Admin, Core, DNS, and Dashboard ready.
- Use an API 35 Google Play emulator with Vidi enrolled through `http://10.0.2.2:8000`.
- In Vidi, repair every Protection Health item. Android Usage Access requires manual approval under **Settings > Apps > Special app access > Usage access > Vidi**.
- For new enrollment, also grant **Display over other apps**; existing enrollments remain valid and can repair the overlay permission from Protection Health.
- Keep system Private DNS **Off**. Chrome Secure DNS is not observable by an unmanaged Android app and must also remain disabled manually.
- Use only disposable student/device records.

## Pull screen time

1. Open the enrolled Android device in the Dashboard.
2. Confirm Protection Health shows **Usage Access: Allowed**.
3. Select **Request Screen Time**. An immediate Firebase delivery shows a waiting state; missing or failed Firebase delivery shows that the request is waiting for device reconciliation.
4. The Dashboard polls every three seconds while the request is pending. The result should arrive without waiting for the 15-minute heartbeat.
5. Confirm the captured time, device timezone, total foreground time, and applications sorted by foreground duration. Only aggregate durations are uploaded; raw `UsageEvents` are never sent.
6. Leave the Dashboard and Vidi idle. No new snapshot should appear without another teacher request.

Requests expire after ten minutes. Only one pending request exists per device. The latest completed snapshot is retained for 24 hours; a denied or failed refresh may coexist with the previous still-valid snapshot.

## Configure per-app blocking

1. Open **Blocks > Apps**. The catalog is built from recent completed Android screen-time snapshots; search by package or reported application label.
2. Select **Teacher-wide**, **Student-wide**, or **Device-specific** scope. A device policy resolves each rule field from device, then student, then teacher scope.
3. For each app, set **Always block**, **Temporary block**, **Daily allowance**, **Weekly allowance**, or **Curfew** to **Configured**, **Disabled**, or **Inherit**. Curfew days use `0=Monday` through `6=Sunday`, and overnight windows use the day on which the window starts.
4. Confirm the authoritative check-in carries a newer policy revision to the device. The device enforces the cached policy offline; FCM only requests an earlier check-in.
5. Launch the selected app on the enrolled device. The full-screen overlay must show the app label and blocked message, and **Go Home** must return to the launcher. Settings, the launcher, permission screens, and Vidi remain usable.
6. Confirm that temporary blocks outrank always blocks, curfews outrank quota exhaustion, and time spent while a stronger block is active does not consume the daily or weekly allowance.
7. Review **Recent block attempts** after the device reconnects. Attempts are queued while offline, deduplicated per package/reason for a short window, and acknowledged only after authenticated check-in persistence.

### Permission and offline recovery

1. Revoke Vidi Usage Access and request a snapshot. Confirm the request ends as **permission denied** and Protection Health degrades.
2. Restore Usage Access from Vidi's repair action, return to Vidi, and request again.
3. Disconnect the emulator, request another snapshot, and confirm the Dashboard shows reconciliation pending.
4. Reconnect within ten minutes. Heartbeat reconciliation must start the same unique work item and upload the result once.
5. If a request expires, request a fresh snapshot. Do not extend or reuse the expired request ID.

Useful diagnostics:

```powershell
./scripts/dev.ps1 status
docker compose --env-file day2.env -p vidi-day2 -f docker-compose.yml -f docker-compose.dev.yml logs --tail 100 core dns
adb shell appops get dev.ilgax.vidi GET_USAGE_STATS
adb shell dumpsys jobscheduler dev.ilgax.vidi
python scripts/tests/day45_emulator_smoke.py --adb "$env:LOCALAPPDATA\Android\Sdk\platform-tools\adb.exe"
```

The headless emulator smoke selects the most recently checked-in non-smoke Android device unless `--device-id` is supplied. It temporarily revokes and restores Usage Access and temporarily blocks only Vidi's network access to prove offline reconciliation; its cleanup restores both settings even after an assertion failure.

## Configure categories

1. Open **Blocks > Categories**. The catalog must show all 18 pinned categories in Security, Content, Social, and Privacy groups, plus the embedded dataset version and revision.
2. With **All students (global)** selected, enable one category. All categories default off.
3. Select a disposable student and confirm the effective state is inherited. Set the student override to **Off**, then **On**, then **Inherit**, confirming the effective state each time.
4. Generate a DNS lookup from the student's emulator for a domain known to the selected pinned feed. Confirm the DNS log shows **Blocked** and the primary category badge. Hovering the badge shows every matched category.
5. Add a more-specific **Allow** domain rule for that student. Confirm it overrides category filtering for that suffix and its descendants without allowing sibling domains.
6. Add a broader **Block** rule and a more-specific **Allow** rule. The longest suffix wins; at equal specificity the student rule wins over the teacher-wide rule.
7. Confirm another student is unaffected by the student-scoped override.

Policy changes notify DNS through PostgreSQL `LISTEN/NOTIFY`. DNS also refreshes once per minute to recover from a lost notification. If a refresh is invalid, DNS retains the last valid policy instead of installing a partial map.

## Restart recovery

While a category is enabled and a screen-time request or lock is pending:

1. Restart Vidi and confirm enrollment and Protection Health remain intact.
2. Recreate Core, DNS, and the gateway with `./scripts/dev.ps1 up`.
3. Confirm DNS starts healthy only after validating the embedded pinned index.
4. Confirm category policy, DNS visibility, screen-time pulls, and server-authoritative lock reconciliation still work.

## Boundaries and cleanup

- Screen time is Android-reported foreground usage, not billing-grade wall-clock activity.
- Category filtering sees DNS names, not URLs or page content. It cannot cover Chrome Secure DNS, another VPN, or hard-coded IP traffic outside Vidi.
- App blocking uses Usage Access and a `TYPE_APPLICATION_OVERLAY` owned by the existing VPN service; it does not use Device Owner, Profile Owner, AccessibilityService, package suspension, root, or `QUERY_ALL_PACKAGES`.
- App blocking is not a substitute for DNS filtering, automatic device locking, historical usage charts, or category schedules.
- Reset only the disposable development environment with `./scripts/dev.ps1 reset -ConfirmReset`. The command removes the named `vidi-day2-postgres-data` volume; it does not read or mutate production `.env` or production storage.

## Overview analytics

The overview date selector applies to DNS and screen time. Screen time uses the latest completed report per device/school day. Each student's reported days are averaged first, then students are weighted equally; missing days are excluded. Reports remain teacher-requested, so this is not continuous collection. The backend retains daily reports for 31 days; history deleted by older versions cannot be recovered.

App categories come from Android `ApplicationInfo.category`. Unknown, Uncategorized, and missing categories appear as Other. Apply the nullable `app_category` migration before updating Core; install the updated Android app and request a fresh snapshot to populate categories on existing devices.

Domain icons are discovered from the domain's HTTPS site and cached by Admin. Only public HTTPS destinations and bounded raster images are accepted. Sites without a usable icon display a globe.
