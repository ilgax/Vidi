# Vidi

Vidi is an open-source student device monitoring and policy platform for tutoring and coaching environments. It combines monitored DNS, teacher-controlled device policy, real-time device health, Android enforcement, Apple MDM, and a web dashboard in one self-hosted stack.

The project is designed for a small managed fleet, currently centered around Android tablets and iPads, while keeping platform limits explicit instead of pretending unmanaged devices provide full MDM-grade control.

## What Vidi does

### Teacher dashboard

- Real-time device status and alerts over WebSockets
- Student and device enrollment
- DNS activity, history, charts, top domains, and block attribution
- Manual domain allow/block rules
- Category-based DNS filtering using pinned offline datasets
- Android app-blocking policy management
- On-demand Android screen-time snapshots
- Remote lock and unlock controls
- Android Protection Health reporting and repair guidance
- Android full-user-switch evidence and reviewable alerts
- Device maintenance and operational controls for developer users
- English and Turkish UI

### Android client

The Android app is a Kotlin/Jetpack Compose device agent for Android 13+.

It supports:

- QR and manual-token enrollment
- DNS-only local VPN monitoring with fail-closed DoH forwarding
- Automatic monitoring recovery after app restart, boot, and user unlock when consent remains valid
- Firebase Cloud Messaging for remote commands
- Best-effort remote lock using Android full-screen presentation and screen pinning
- Server-authoritative lock reconciliation through heartbeat state
- Protection Health checks for VPN, Device Admin, notifications, full-screen intent access, Private DNS, Usage Access, and overlay readiness
- Per-app blocking using Usage Access plus a Vidi-owned application overlay
- Teacher-configured app rules including always-block, temporary block, curfew, daily allowance, and weekly allowance
- Offline continuation of the last valid app policy
- Pull-only screen-time collection using aggregate foreground duration rather than continuous history upload
- Full-user foreground/background switch detection while Vidi monitoring is active
- Informational Play Integrity telemetry
- Google Play in-app update handling plus server-driven minimum/latest version policy
- Background mandatory-update awareness while keeping update-flow decisions in the foreground coordinator
- Direct signed APK and Google Play AAB release paths

> [!IMPORTANT]
> Android enforcement is intentionally best-effort because Vidi does not require Device Owner, Profile Owner, root, AccessibilityService, package suspension, or `QUERY_ALL_PACKAGES`. A determined user with physical access can still defeat protections by revoking permissions, force-stopping or uninstalling the app, or using other OS-level escape paths. Vidi reports those degradations instead of claiming stronger control than Android actually provides.

### iOS and iPadOS

Vidi uses NanoMDM for Apple device management and supports iOS/iPadOS 16+ for the current managed encrypted-DNS enrollment path.

The Apple stack includes:

- MDM enrollment and device inventory
- Native MDM `DeviceLock`
- Managed DNS/profile delivery
- Tracked MDM commands with acknowledgement and retry handling
- App inventory and app-policy plumbing
- A native Swift/Xcode client for managed configuration, authenticated policy reconciliation, Keychain credential storage, and Family Controls integration work

Native Family Controls enforcement remains intentionally conservative: Vidi does not fabricate private mappings between MDM bundle identifiers and Family Controls tokens. Real-device enforcement depends on Apple-supported entitlement/API behavior being validated for the deployed configuration. See [`docs/ios-client.md`](docs/ios-client.md) and [`ios/README.md`](ios/README.md).

## Architecture

| Component | Technology | Responsibility |
| --- | --- | --- |
| **Dashboard** | Vue 3, TypeScript, Tailwind CSS | Teacher UI, live device state, analytics, policy controls |
| **vidi-admin** | Python, FastAPI, PostgreSQL | Authentication, WebAuthn/passkeys, teacher/student data, selected management APIs |
| **vidi-core** | Go | Device state, enrollment, policy resolution, alerts, FCM, MDM orchestration, WebSocket hub |
| **vidi-dns** | Go | Monitored DoH forwarding, explicit domain policy, category filtering, DNS telemetry |
| **vidi-mdm** | NanoMDM | Apple MDM protocol handling and APNs command transport |
| **Android app** | Kotlin, Jetpack Compose | Enrollment, DNS VPN, protection health, lock recovery, app enforcement, screen-time snapshots |
| **iOS app** | Swift, Xcode project | Native managed configuration and Family Controls policy reconciliation |
| **vidi-proxy** | Nginx | TLS termination, routing, hardened public edge, bundled Dashboard |
| **Backup stack** | PostgreSQL physical backup, age, Ed25519, rclone/R2 | Encrypted signed whole-cluster backups and recovery verification |

## Policy model

Vidi keeps policy server-authoritative and sends resolved device policy to clients.

### DNS policy

DNS filtering supports:

- Explicit allow/block domain rules
- Teacher-wide and student-scoped policy
- 18 stable category feeds grouped under Security, Content, Social, and Privacy
- Pinned feed revisions and hashes
- No production-time category downloads
- Atomic policy replacement with last-known-good fallback

### Android app policy

App rules can be applied at teacher, student, or device scope. Effective resolution follows:

`device → student → teacher`

The Android policy engine can evaluate:

1. Temporary block
2. Always block
3. Curfew
4. Daily allowance
5. Weekly allowance
6. Allowed

Quota accounting uses the configured school timezone and advances only during allowed foreground use.

## Protection Health

Android devices continuously report whether the permissions and OS settings needed by Vidi are actually available. The Dashboard surfaces degraded states and repair actions instead of silently assuming enforcement is active.

Health currently covers relevant signals such as:

- Vidi VPN state
- Device Admin
- Notification permission
- Full-screen intent readiness
- System Private DNS
- Usage Access
- Application overlay permission
- Associated Android profile count, including the current profile

The heartbeat may also include the optional `android_profile_count` field: the number of Android profiles associated with the current user as reported by `UserManager.userProfiles`, including the current profile itself. Values greater than 1 indicate that app-blocking coverage may be incomplete in additional profiles. Legacy clients omit the field, and the signal does not identify a vendor-specific profile such as Samsung Secure Folder.

Protection degradation creates a dedicated alert that automatically resolves when all required checks recover.

## Screen time

Vidi does not continuously upload raw Android usage history.

A teacher explicitly requests a screen-time snapshot. Android then collects aggregate per-package foreground duration for the server-provided school-day range and uploads the bounded result. The server keeps the latest completed snapshot for 24 hours.

## Development

### Local stack

```powershell
.\scripts\dev.ps1 init
.\scripts\dev.ps1 up
```

The local development stack serves:

- Dashboard: `http://localhost:5173`
- API gateway: `http://localhost:8000`
- Android emulator gateway: `http://10.0.2.2:8000`

Development uses the ignored `day2.env` and does not read or mutate the production `.env`.

Useful walkthroughs:

- [`docs/android-day2-demo.md`](docs/android-day2-demo.md)
- [`docs/android-day3-hardening.md`](docs/android-day3-hardening.md)
- [`docs/android-day4-5-screen-time-categories.md`](docs/android-day4-5-screen-time-categories.md)

## Android builds

The Android application currently targets API 36 with a minimum API level of 33.

Local debug builds use the emulator development gateway. Release builds use the production API endpoint and require the repository's Android signing inputs.

The release pipeline supports both:

- signed APK distribution
- Google Play AAB / Internal Testing distribution

Play Integrity configuration is separate from APK signing and Play publishing credentials.

See [`docs/google-play-setup.md`](docs/google-play-setup.md).

## Production deployment

Tagged releases are verified before publication. Production deployment uses immutable release images and a protected GitHub Environment.

The deployment flow includes:

- repository verification
- Android release validation and signing
- immutable container image publication
- production deployment
- service health checks
- rollback when the new release fails to become healthy
- public smoke verification

Android update policy follows the installable production release lifecycle: a
healthy deployment records the release name and canonical Android version code
in `system_settings` only after the matching Play publication succeeds. When
Play publishing is disabled, production can still deploy while the latest
Android policy value remains unchanged. A `dev` user changes the minimum
supported version live from the dashboard. The minimum defaults to `0` and can
be changed without restarting Core, recreating containers, or redeploying.

See [`docs/production-deployment.md`](docs/production-deployment.md).

## Backups and recovery

Vidi backs up the complete PostgreSQL cluster, including both the application and NanoMDM databases, as one physical snapshot.

Production backups are:

- encrypted with `age` before upload
- protected with detached Ed25519 signatures
- stored in Cloudflare R2
- created on a 6-hour schedule
- independently restored and verified by the recovery workflow

The production runtime does not hold the age private identity required to decrypt its own uploaded backups.

See [`docs/backup-recovery.md`](docs/backup-recovery.md).

## CI and automation

The repository uses path-aware GitHub Actions workflows running on self-hosted Linux runners.

| Workflow | Purpose |
| --- | --- |
| `ci.yml` | Core, DNS, Admin, Dashboard, Android, backup, operations, image, and release-strength verification |
| `release.yml` | Signed Android artifacts, container images, protected production deployment, release publication |
| `category-data-update.yml` | Proposes reviewed updates to pinned DNS category datasets |

CI includes language-specific linting/tests, Android verification, container checks, security scanning, Compose validation, backup/recovery checks, and production contract tests.

## Repository layout

```text
android/          Android client
ios/              Native iOS client
dashboard/        Teacher web dashboard
services/admin/   FastAPI control-plane service
services/core/    Go device/policy/event service
services/dns/     Go monitored DNS service
services/mdm/     NanoMDM integration
services/proxy/   Nginx edge
scripts/          Development, backup, verification, and operations tooling
deploy/           Production and recovery deployment assets
docs/             Technical and operator documentation
SPEC.md           Canonical implementation contract and verified behavior
```

## Documentation

| Document | Description |
| --- | --- |
| [`SPEC.md`](SPEC.md) | Canonical implementation contract and verified behavior |
| [`docs/vidi_technical_docs.md`](docs/vidi_technical_docs.md) | Technical overview |
| [`docs/android_v1_plan.md`](docs/android_v1_plan.md) | Android implementation background |
| [`docs/google-play-setup.md`](docs/google-play-setup.md) | Google Play, signing, and Integrity setup |
| [`docs/ios-client.md`](docs/ios-client.md) | Native iOS client and MDM integration |
| [`docs/production-deployment.md`](docs/production-deployment.md) | Production deployment and rollback |
| [`docs/backup-recovery.md`](docs/backup-recovery.md) | Backup, restore, and verification |
| [`docs/CHANGELOG.md`](docs/CHANGELOG.md) | Changelog |
| [`docs/.env.example`](docs/.env.example) | Environment-variable reference |

## Security model

Vidi is built around explicit trust boundaries:

- Android DNS monitoring fails closed instead of silently falling back to a public resolver.
- Android enrollment identity is preserved across ordinary protection-permission loss so the device can report and repair degraded state.
- Server-authoritative desired state is reconciled through heartbeats when push delivery is delayed or lost.
- Play Integrity is telemetry, not an enrollment or enforcement gate.
- Apple MDM and native-client credentials are scoped and rotated independently.
- Production secrets are separated by responsibility and are not embedded in the repository.
- Backups are encrypted and signed before leaving the production host.

For threat-model details and exact behavioral contracts, use [`SPEC.md`](SPEC.md) as the source of truth.

## License

AGPL-3.0
