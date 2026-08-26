# Vidi iOS native client

Vidi's native iOS/iPadOS client lives in this directory and is built by the
checked-in `Vidi.xcodeproj`. CI builds the app and runs the native policy tests
on macOS. The deployment target is iOS/iPadOS 16+.

The existing `.mobileconfig` and MDM enrollment remain the device identity,
DNS/profile, inventory, and managed-app delivery authority. Core remains the
policy authority. The native app reads MDM-managed configuration, stores its
per-device capability in Keychain, requests Family Controls authorization, and
applies supported app-block policy through ManagedSettings.

## Managed app configuration

Core's trusted `InstallApplication` and `Settings/ApplicationConfiguration`
commands provide exactly these fields under the app's managed configuration:

| Key | Meaning |
| --- | --- |
| `device_id` | Existing MDM device UUID; routing metadata only, not authentication. |
| `server_url` | Public HTTPS Core API base URL. |
| `native_credential` | Per-device random bearer capability. Core stores only its SHA-256 hash in identity tables; the plaintext exists transiently in the MDM command body and is redacted after the command reaches a terminal state. |

Credential rotation is staged. The current credential remains valid until the
app authenticates with the pending value, after which Core promotes the pending
credential and keeps the previous credential only for a short grace period.

## ManagedSettings enforcement

The app uses Apple's public `Application(bundleIdentifier:)` API and
`ManagedSettingsStore.application.blockedApplications` to apply the bundle-ID
policy returned by Core. The app excludes its own bundle identifier from
blocking, persists active state, and uses a monotonic trusted clock for
expiration of temporary blocks.

Production distribution still depends on Apple-side signing and entitlement
approval. In particular, the App ID and distribution provisioning profile must
contain the Family Controls distribution entitlement. Real-device acceptance
must be completed before native installation is enabled for enrolled students.

## Endpoint contract

The app calls these capability-authenticated endpoints:

- `GET /api/native/ios/policy`
- `POST /api/native/ios/status`
- `POST /api/native/ios/policy/ack`

It reconciles on launch, on return to foreground, and on manual refresh.
Reconciliation is single-flight, and Family Controls authorization remains an
explicit user action.

## Production release gate

See `PRODUCTION.md` for the release checklist and remaining rollout gates.
