# Android developer authentication and controls

Android developer access uses an ordered, server-authoritative factor policy.
The default is `["passkey"]`. Available factors are `passkey` (not legacy),
`passphrase` (legacy), and `ring` (legacy pattern). Every selected factor is required;
legacy labels describe individual factors, never an entire chain. Any non-empty
ordered subset works. Failure never skips a factor or selects a weaker method.

Developers edit the global policy in Account, beneath their passkeys. Changes
are persistent and immediate for new attempts; no APK update, service redeploy,
or Android restart is needed. Existing attempts retain their policy snapshot.
Teachers, students, inactive accounts, and impersonation cannot edit policy or
use remote developer controls. Invalid input and invalid persisted policy fail
closed. All 15 ordered non-empty policies without repeated factors are supported.
An authenticated developer can deliberately select either legacy factor in any
position. Neither is silently added or used as fallback. The existing server-only
`DEV_PORTAL_PASSPHRASE` and `DEV_PORTAL_PATTERN` settings are retained. Expected
secrets are never sent to Android or returned by APIs. Passphrase verification
compares fixed-length digests in constant time and consumes the same transaction
failure budget. Android masks entry, uses a password keyboard, holds input only
in memory, and clears it on submission or a change of transaction/step.
Core excludes factor request bodies from Sentry capture, and Android never logs
request bodies. Error responses contain codes, not submitted factor values.

## Authentication and WebAuthn

Core authenticates the existing signed device identity and locks its device row
before checking eligibility and `devices.dev_portal_blocked`. It creates a
five-minute `dev_auth_transactions` row with a random 256-bit opaque ID, device,
policy snapshot, current index, completed factors, timestamps, and status.
Each factor implements a common interface. Core verifies the expected factor,
device, expiration and pending status under a database row lock. Success advances
one step. Completion is single-use even across concurrent requests, replicas,
and restarts. Five failures exhaust a transaction; at most ten transactions may
start per device in five minutes, in addition to route rate limits.

For the passkey factor, Core calls authenticated internal Admin endpoints.
Admin reuses `passkey_credentials` and its existing WebAuthn verifier, counter
handling and atomically consumed challenge store. Challenge namespaces separate
browser login, Android transactions, registration, and remote elevation.
Verification resolves credential ownership server-side and requires an active
developer, the existing RP ID, the permitted origin, and user verification.
Core rechecks the developer after verification. No alternative credential table,
Android enrollment, Yubico-specific protocol, or developer login JWT is involved.

YubiKey, Windows Hello, platform, synced and phone passkeys are standard
WebAuthn authenticators. Availability depends on the authenticator/provider's
support for discoverable credentials and required user verification. The web
login retains **Security Key or Passkey** and password-based recovery.

Android uses Credential Manager. Build `VIDI_PASSKEY_ORIGIN` with the existing
WebAuthn RP origin. On that HTTPS origin, `/.well-known/assetlinks.json` returns
the app package (`ANDROID_PACKAGE_NAME`, normally `dev.ilgax.vidi`) and the
configured `ANDROID_RELEASE_CERT_SHA256`. The fingerprint must identify the
certificate signing the installed production APK; for Play-distributed builds,
use the Play app-signing identity, not an upload key. The release workflow checks
the direct APK against its intended signing certificate. Admin derives accepted
`android:apk-key-hash:` origins exclusively from that configured identity.
Missing or malformed identity configuration fails explicitly. Debug certificates
are never added to production trust. For development, use a separate RP, database,
and runtime with that environment's explicitly chosen signing identity.

See Android's [association prerequisites](https://developer.android.com/identity/credential-manager/prerequisites)
and [passkey sign-in flow](https://developer.android.com/identity/passkeys/sign-in-with-passkeys).

Completion issues a five-minute opaque portal capability, stored hashed with
`purpose=android_dev_portal`, its device and successful transaction. It authorizes
multiple portal mutations without repeated touches. Android holds it only in
the current activity; closing/backgrounding the authenticated portal clears it
and attempts server revocation. Restart and recreation require authentication.
The backend expiry applies even when close cannot reach Core.

## Desired and actual state

The developer-only Android device detail page edits a closed schema:

| Setting | Meaning |
| --- | --- |
| Dev Mode | Bypass Vidi VPN and suppress server scoring alerts |
| Bypass Blocking | Disable app and notification blocking |
| Stealth Mode | Apply existing monitoring exclusions |
| Hidden Apps | Set of Android package names used by Stealth Mode |

Package identifiers determine correctness; names/icons are unnecessary.
Core owns one `dev_device_state` row per device. Every mutation increments its
monotonic revision and requires `expected_revision`; concurrent/stale edits get
`stale_revision` without overwriting newer state. The desired and reported actual
settings, applied revision, report time, and error remain separate. Synced means
the device has confirmed the current revision and matching values. Offline edits
remain pending and collapse to the latest desired state, with no command queue.
Server scoring reads persistent desired Dev Mode, including after Core restarts.

Android's repository serializes physical edits and heartbeat reconciliation.
Physical edits require the portal capability and first update Core's desired
state; offline physical edits fail explicitly. A single atomic DeviceStore
snapshot feeds VPN, app/notification blocking, stealth and screen-time consumers.
Older revisions are rejected. Equal revisions can retry after a crash. VPN
application is confirmed before a successful receipt; errors are reported as
`device_apply_failed` and retried at the next successful heartbeat. Lost pushes
cannot prevent convergence because no push is required. The open portal also
refreshes periodically. A changed enrollment identity resets the local revision
and settings; state requests/reports retain their captured device identity.

Remote mutations require the logged-in active developer plus an opaque,
five-minute `remote_dev_controls` elevation from a new WebAuthn ceremony. It is
bound to the same account, auth version and exact dashboard login. It cannot be
used as a login JWT or Android portal session. The dashboard keeps it in memory
for the mounted controls panel, reusing it during its short validity.

The existing dev-access block gates new transactions, factor completion and all
human state mutations. A database trigger atomically revokes portal capabilities
and pending attempts when blocking or removing the device. Blocking preserves
the entire desired/actual settings row, hidden packages, revision, timestamps,
and settings audit history. Unblocking leaves that configuration unchanged and
does not revive old authorization. Device reconciliation remains available while
blocked. Permanent device removal separately creates an audited safe reset.

## APIs

All responses use the normal `data` envelope. Typed Core failures use `error`.
Policy and human endpoints are under existing developer-checked JWT middleware.

| Endpoint | Purpose |
| --- | --- |
| `GET/PUT /api/teacher/dev-controls/policy` | Ordered factors and per-factor metadata; audited update |
| `POST /api/mdm/devportal/transactions` | Start a device-bound policy snapshot |
| `POST /api/mdm/devportal/transactions/{id}/factors/{factor}/begin` | Options for the current factor |
| `POST /api/mdm/devportal/transactions/{id}/factors/{factor}` | Verify `value` or WebAuthn `credential`, advance on server |
| `POST /api/mdm/devportal/close` | Revoke `X-Dev-Portal-Session` for this device |
| `GET/PATCH /api/teacher/devices/{id}/dev-controls` | Desired/actual state; mutation needs `X-Dev-Control-Elevation` |
| `GET/PATCH/POST /api/mdm/devportal/state` | Reconcile; scoped portal mutation; actual-state receipt |
| `POST /api/auth/passkey/elevation/begin`, `/complete` | Current developer's browser WebAuthn elevation |

PATCH sends `{expected_revision, settings}` with all four allowlisted fields.
Receipt POST sends `{applied_revision, actual, apply_error}`. Unknown fields,
missing/null settings, invalid package names, future/stale receipts and mismatched
successful actual state are rejected. Android device endpoints use `X-Device-ID`.
Internal passkey factor endpoints are blocked by the public proxy and separately
require `X-Internal-Key`; `ADMIN_INTERNAL_URL` optionally overrides Core's default
internal Admin address (`http://admin:8000`).

## Migration, audit and recovery

Run Admin `alembic upgrade head` through `62c0e91a4d73` before the new Core. Core's
startup schema gate rejects missing developer tables. The migration adds policy,
transactions, portal sessions, elevations, desired/actual state and
`dev_control_audit`, plus the existing-device gate trigger. It does not rewrite
passkeys or legacy secrets. Existing local-only Android overrides converge to the
initial safe false/empty desired state. Old proof/ring shortcut routes
return HTTP 426 `android_upgrade_required`; old clients cannot bypass the policy.
Deploy matching Core, Admin, proxy, dashboard and Android versions together.

Policy and settings audits commit in the same transaction as their mutations.
Entries retain actor, device, source, setting, old/new JSON values and time even
after account/device deletion. Local legacy-only sessions can have a null actor;
their device and `android_dev_portal` source are retained. Removal resets record
`device_access_revoked`. Assertions, passphrases, patterns and session tokens are
never audit values. Android redacts both device and portal capability headers.

Prefer a forward fix and retain the additive schema. A downgrade removes the
new policy, sessions, state and audit history, so export required audit evidence
and stop all new writers first. **Rolling back Core to a legacy build also
restores its legacy authentication behavior**; a schema downgrade is not a safe
authentication recovery mechanism. Use password recovery for the developer's web
account, fix the RP association, or explicitly select configured legacy factors
through the authenticated policy editor. Never auto-downgrade on passkey failure.

## Validation

The migration-chain test upgrades current-master schema, upgrades this feature,
downgrades/reapplies it, and runs real Core handlers under JWT middleware. It
covers chain snapshots, skipping/order, expiry/replay, device mismatch, roles,
blocking/revocation, elevation scope/expiry, offline state, CAS races, receipts,
package sets and audits. Real ES256/WebAuthn tests reuse the existing credential
fixture for browser login, Android origins/UV/ownership/replay and elevation.
Core and Android tests cover all 15 ordered policies, including passphrase in
every position. Migration integration coverage verifies that blocking revokes
capabilities and pending attempts without changing any settings or history, and
that unblocking cannot revive them. Android tests also cover malformed progress, atomic setting
application, stale/equal revisions, readback, failure and cancellation receipts.
Dashboard tests/build include localization and receipt/elevation behavior.

Physical YubiKey/NFC/USB, provider-specific passkey discovery and installation of
the production-signed APK still require the deployment acceptance drill. Do not
equate a debug APK build or simulated assertions with physical-device acceptance.
