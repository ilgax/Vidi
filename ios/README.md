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
| `native_credential` | Per-device random bearer capability. The server keeps only its SHA-256 hash. |

The client never constructs a device credential from its UUID. The managed
configuration refresh path replaces the Keychain copy when Core rotates the
credential; Core accepts the immediately previous hash only for its short
server-controlled rotation grace period.

## ManagedSettings feasibility boundary

Core policy intentionally uses MDM inventory bundle IDs. Apple Family Controls
and ManagedSettings commonly use opaque `ApplicationToken` values. This source
does **not** manufacture a token from a bundle ID, use a private API, or claim
that the two identifiers are interchangeable. `ManagedSettingsEnforcer` ships
with an unavailable resolver and reports enforcement as unavailable until a
macOS/Xcode validation establishes an authorized public resolution route for
the deployed entitlement model. That validation must cover authorization,
bundle-ID-to-token feasibility, shield removal, policy refresh, and real-device
enforcement before enabling native installation in production.

## Endpoint contract

The skeleton calls these capability-authenticated endpoints:

- `GET /api/native/ios/policy`
- `POST /api/native/ios/status`
- `POST /api/native/ios/policy/ack`

It reconciles on launch and exposes explicit user actions for Family Controls
authorization and manual refresh. APNs is a later nudge mechanism, never the
only path to policy convergence.
