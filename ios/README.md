# Vidi iOS native-enforcement skeleton

This folder is intentionally source-only. It was prepared on Windows and has no
Xcode project, signing configuration, provisioning profile, or build result.
It must be copied into an iOS/iPadOS 16+ app target and validated on macOS
before it is treated as a shippable client.

## Responsibility split

- The existing `.mobileconfig` and MDM enrollment remain the device identity,
  DNS/profile, inventory, and managed-app delivery authority.
- Core remains the policy authority. Its native endpoints return only the
  authenticated device's iOS bundle-ID policy.
- The native app reads the MDM-managed configuration, stores its device
  capability in Keychain, requests Family Controls authorization, and reports
  its observed enforcement state.
- Core stores an APNs token reported by the app, but this change does not add
  APNs credentials, provisioning, or notification delivery.

## Managed app configuration

Core's trusted `InstallApplication` and `Settings/ApplicationConfiguration`
commands provide exactly these fields under the app's managed configuration:

| Key | Meaning |
| --- | --- |
| `device_id` | Existing MDM device UUID; routing metadata only, not authentication. |
| `server_url` | Public HTTPS Core API base URL. |
| `native_credential` | Per-device random bearer capability. The server keeps only its SHA-256 hash in identity tables; the plaintext exists transiently in the MDM command body and is redacted once that command reaches a terminal state. |

The client never constructs a device credential from its UUID. Rotation is
staged: Core stores only hashes of a current, a pending, and a short-lived
previous credential. The current credential stays valid until the app proves
possession of the pending credential (by authenticating with it), at which point
Core atomically promotes pending → current and moves the old current into the
previous-credential grace slot. A failed or delayed MDM delivery strands
nothing.

## ManagedSettings feasibility boundary

Core policy intentionally uses MDM inventory bundle IDs. Apple Family Controls
and ManagedSettings commonly use opaque `ApplicationToken` values. This source
does **not** manufacture a token from a bundle ID, use a private API, or claim
that the two identifiers are interchangeable. `ManagedSettingsEnforcer` ships
with an unavailable resolver and reports enforcement as unavailable until a
macOS/Xcode validation establishes an authorized public resolution route for
the deployed entitlement model. `ApplicationTokenResolving` is a temporary
feasibility boundary; the macOS/Xcode phase will investigate Apple's public
APIs resembling `Application(bundleIdentifier:)` with
`ManagedSettingsStore.application.blockedApplications` (instead of token-based
shields), and the abstraction may be removed once that is verified against the
actual Xcode SDK. That validation must cover authorization, bundle-ID
resolution feasibility, shield removal, policy refresh, and real-device
enforcement before enabling native installation in production.

## Endpoint contract

The skeleton calls these capability-authenticated endpoints:

- `GET /api/native/ios/policy`
- `POST /api/native/ios/status`
- `POST /api/native/ios/policy/ack`

It reconciles on launch, on return to foreground, and on manual refresh
(explicit user action); a future APNs nudge is a later mechanism, never the
only path to policy convergence. Reconciliation is single-flight, and Family
Controls authorization remains an explicit user action — it is never prompted
automatically.
