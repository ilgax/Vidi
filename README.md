# Vidi

Self-hosted student device monitoring and policy management for tutoring and
coaching environments. Vidi brings Android devices, iPhones and iPads into one
teacher dashboard with monitored DNS, device health, remote controls and alerts.

[Documentation](docs/README.md) · [Local development](#development) ·
[Deployment](docs/production-deployment.md) · [License](#license)

## What Vidi does

- **Device management** — student enrollment, live device health, remote lock
  requests and server-authoritative command reconciliation.
- **DNS visibility and filtering** — domain rules, 18 pinned filtering
  categories, raw DNS history and conservative browsing activity on student
  and device pages.
- **Android protection** — a DNS-only VPN, observable recovery, teacher Restart
  VPN requests, permission health and full-user-switch reporting.
- **Android app policies** — always/temporary blocks, curfews, daily/weekly
  allowances and on-demand screen-time snapshots.
- **Apple MDM** — profile enrollment, managed DNS, inventory and scheduled
  prohibited-app compliance checks, without a native Vidi app.
- **Actionable alerts** — teacher Attention and All Activity, developer System
  Alerts, per-user acknowledgement and evidence-based recovery.
- **A focused workspace** — light/dark themes, responsive navigation, searchable
  page switching and incident details with contextual recovery actions.

The dashboard supports English and Turkish. App policies resolve from
device to student to teacher scope and reconcile through authenticated
check-ins when push delivery is delayed or lost.

## Platform boundaries

| Platform | Support and limits |
| --- | --- |
| Android | Android 13+ (API 33), targeting API 36. Uses VPN consent, Device Admin, Usage Access and application overlays; no Device Owner, root or AccessibilityService. |
| iOS / iPadOS | Version 16+ with profile-based MDM enrollment. App compliance detects reported installed apps; it does not prevent launches or prove usage. |
| Dashboard | Browser-based teacher and developer views with password/passkey authentication and scoped WebSocket updates. |

Protection is best-effort on personal, unsupervised devices. Permission removal,
force-stop, another VPN or management-profile removal can interrupt coverage.
Vidi reports supported evidence without treating every interruption as tampering.
DNS observations cannot prove that a page was viewed.

Android normally forwards DNS to authenticated Vidi DoH. Sustained eligible
infrastructure failures can temporarily use the underlying network's resolver
while health reports **degraded**. Authorization and identity failures fail
closed. See [VPN and DNS recovery](docs/android-vpn-resilience-v2.md).

## Architecture

| Component | Responsibility |
| --- | --- |
| [Dashboard](dashboard/) · Vue / TypeScript | Teacher and developer UI, policies, activity and live updates |
| [Core](services/core/) · Go | Device state, incidents, enrollment, policy, FCM and MDM orchestration |
| [Admin](services/admin/) · FastAPI | Authentication, passkeys, students, settings and database migrations |
| [DNS](services/dns/) · Go | Authenticated DoH, filtering, pinned category data and telemetry |
| [MDM](services/mdm/) · NanoMDM | Apple management protocol and APNs transport |
| [Android](android/) · Kotlin / Compose | VPN, local policy enforcement, health and aggregate screen time |
| [Proxy](services/proxy/) · Nginx | TLS, routing and dashboard delivery |

TimescaleDB/PostgreSQL stores application and management data. The backup stack
creates encrypted, signed whole-cluster snapshots every twelve hours at
00:15 and 12:15 UTC, with separate restore verification.

## Development

Follow the [Android emulator guide](docs/android-emulator.md) for Docker Compose,
JDK 17, an API 35 Google Play emulator and matching local Firebase credentials.
From the repository root:

```powershell
.\scripts\dev.ps1 init
.\scripts\dev.ps1 up
.\scripts\dev.ps1 status
```

| Service | Local address |
| --- | --- |
| Dashboard | `http://localhost:5173` |
| API gateway | `http://localhost:8000` |
| Android emulator gateway | `http://10.0.2.2:8000` |

The development stack uses an ignored `day2.env` and isolated storage.
Sign in as `dev` using its local `DEV_PASSWORD`. Stop it with
`.\scripts\dev.ps1 down`; data is retained.

For local Android builds, run `.\gradlew.bat assembleDebug` from `android/`.
The debug APK is written to `android/app/build/outputs/apk/debug/app-debug.apk`.
Device acceptance steps live in the [documentation index](docs/README.md).

For a dashboard-only preview, run `npm ci` and `npm run preview:ui` from
`dashboard/`, then open `http://127.0.0.1:5178`. It uses disposable in-memory
sample data without a backend; restarting resets it. Use the development stack
above to verify real enrollment, WebSockets and device actions.

## Deployment and operations

Tagged releases verify software, publish immutable container images
and use the protected production deployment workflow. The deployment script
enforces database/MDM ordering, health gates and compatible rollback. Use the
[deployment guide](docs/production-deployment.md) for setup and release operations.

Start with [public checkout configuration](docs/public-release.md) to set your
domains, certificate lineage, Firebase configuration and release API origin.

- [Google Play and signing](docs/google-play-setup.md) — direct APK distribution,
  optional Internal Testing publication, Integrity and Android update policy.
- [Backup and recovery](docs/backup-recovery.md) — encryption, scheduling,
  independent verification and replacement-host recovery.
- [Runner maintenance](docs/runner-maintenance.md) — safe disk-pressure cleanup
  and authenticated health reporting.

The [documentation index](docs/README.md) links every feature and operator guide.
[SPEC.md](SPEC.md) indexes the current behavioral and security contracts;
[the changelog](docs/CHANGELOG.md) records selected release notes.

## License

Vidi is licensed under the **GNU Affero General Public License, version 3 or
(at your option) any later version** (`AGPL-3.0-or-later`). See [LICENSE](LICENSE)
for the full terms. Third-party components retain their own license notices.
