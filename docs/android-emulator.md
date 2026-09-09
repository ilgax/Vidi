# Android emulator development

This workflow runs an isolated local Vidi stack, the real Vue dashboard, and
the Android debug app through a development-only gateway. It does not start the
production TLS proxy, certificate synchronizer, or backup job.

The existing `day2.env`, `vidi-day2-*` resources and `day2_*` smoke scripts keep
their names so existing local environments continue to work. After enrollment,
use [Protection Health and recovery](android-protection-health.md) and
[screen time and policy testing](android-policy-testing.md).

## Prerequisites

- Docker Desktop is running with Docker Compose 2.24.4 or newer.
- Android Studio has a Google Play-enabled API 35 emulator.
- Android Studio uses JDK 17 for Gradle:
  **Settings > Build, Execution, Deployment > Build Tools > Gradle > Gradle JDK**.
- `android/app/google-services.json` contains the `dev.ilgax.vidi` Android
  client.
- `fcm_credentials.json` is a Firebase Admin service account from the same
  Firebase project.

The Firebase files stay local and uncommitted. The development command
validates them without displaying credentials.

## Initialize and start

From the repository root:

```powershell
.\scripts\dev.ps1 init
.\scripts\dev.ps1 up
.\scripts\dev.ps1 status
```

Initialization creates the dedicated, ignored `day2.env` file and fills only
missing development values. It creates the development CA only when both CA
files are absent. Existing secrets and CA material are never rotated
implicitly, and the production `.env` file is not read or changed.

Open `http://localhost:5173`. Sign in with username `dev`; the password is the
local `DEV_PASSWORD` value in `day2.env`. Do not share or commit that file.

The Android debug build uses `http://10.0.2.2:8000/`, which reaches the same
gateway that the dashboard accesses through `http://localhost:8000`. Release
builds continue to use the production HTTPS URL.

## Prepare deterministic DNS visibility

Before testing DNS:

1. In Android Settings, set **Network & internet > Private DNS** to **Off**.
2. In Chrome, open **Settings > Privacy and security > Use Secure DNS** and
   turn Chrome Secure DNS off.

Android Private DNS and browser Secure DNS can bypass the scoped Vidi VPN, so
the DNS acceptance step is not valid while either is enabled or using a custom
provider.

## Acceptance flow

1. Start the Google Play-enabled API 35 emulator.
2. In Android Studio, select the `app` debug configuration and run Vidi.
3. In the dashboard, create a disposable student and generate an enrollment
   token.
4. In Vidi, expand **Manual Enrollment**, enter the token, and continue.
   QR scanning is an optional camera smoke check, not the required path.
5. Grant the prompts separately:
   - notification permission;
   - VPN consent;
   - device-admin access;
   - Usage Access and Display over other apps;
   - on Android 14+, **Allow full-screen lock alerts** from the status card.
6. Confirm Vidi reports monitoring active. In the dashboard, confirm the device
   becomes active and its initial heartbeat/check-in appears immediately; do
   not wait for the 15-minute periodic interval.
7. Browse to a normal website in Chrome and confirm its DNS activity appears on
   the device page.
8. Turn the emulator screen off so the screen is locked. From the device page,
   send a lock with a custom message and confirm the full-screen lock appears.
   When the device is already in use, Android may instead show a tappable
   heads-up notification; tapping it must open the lock.
9. Unlock from the dashboard and confirm the lock screen closes and the stored
   lock state clears.
10. Force-stop and reopen Vidi. Confirm the same device identity remains and
    monitoring resumes automatically when Android retained VPN consent. If
    Android revoked consent, grant the VPN prompt again; do not weaken the
    monitoring or permission checks.

Real Firebase delivery is required. A mocked lock or a server-only lock-state
change does not complete this acceptance flow.

## Expected local state

- `http://localhost:8000/health` reports the development gateway healthy.
- `http://localhost:5173` serves the real dashboard.
- `vidi-day2-core`, `vidi-day2-dns`, and `vidi-day2-admin` own the same routes
  they own behind the production proxy.
- The dashboard device page shows the immediate heartbeat and browser DNS
  activity.
- Lock and unlock persist the desired state before sending Firebase. Failed or
  unavailable push delivery leaves reconciliation pending; provider acceptance
  alone does not prove that the device applied the command.
- Reopening Vidi retains enrollment and restarts monitoring when VPN consent
  persists.

## Status and troubleshooting

```powershell
.\scripts\dev.ps1 status
docker compose --env-file day2.env --project-name vidi-day2 -f docker-compose.yml -f docker-compose.dev.yml logs --tail 100
python scripts/tests/day2_gateway_smoke.py
adb logcat -s VidiFCM VidiVpn HeartbeatWorker
```

- Dashboard unavailable: confirm `vidi-day2-dashboard` and
  `vidi-day2-gateway` are healthy/running.
- Enrollment unavailable: inspect `vidi-day2-core`, verify the emulator is
  running the debug variant, and verify the token belongs to the disposable
  student.
- Device is not command-ready: wait for the immediate heartbeat and confirm
  Google Play services supplied a Firebase push token.
- Lock or unlock reports delivery failure: inspect Core logs for the Firebase
  error, verify both Firebase files belong to the same project, then retry.
  Logs never include the push token or Firebase credentials.
- Full-screen lock does not appear: confirm notification and full-screen-intent
  permissions separately, then repeat while the emulator screen is locked. If
  it is unlocked, use the tappable heads-up notification.
- DNS activity is absent: confirm the Vidi VPN is active, Android Private DNS
  is off, Chrome Secure DNS is off, and `vidi-day2-dns` is healthy.
- Restart does not resume monitoring: open Vidi and regrant VPN consent if
  Android revoked it; enrollment should remain unchanged.

## Stop and reset

Stop the containers while preserving the isolated database:

```powershell
.\scripts\dev.ps1 down
```

Delete only the `vidi-day2-postgres-data` volume:

```powershell
.\scripts\dev.ps1 reset -ConfirmReset
```

Reset is server-storage-only. To deliberately clear the emulator identity
after a server reset and perform a completely fresh enrollment:

```powershell
adb shell pm clear dev.ilgax.vidi
```

That Android cleanup is optional and never runs automatically. The dashboard
npm download cache is retained so the next startup is faster.
