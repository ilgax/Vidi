# Vidi iOS Client Architecture (profile-only MDM and app compliance)

Vidi's production iOS enrollment remains server-driven: the existing
`.mobileconfig`, MDM device record, NanoMDM, and server-side reconciliation
are authoritative. This change does **not** add a second enrollment flow or
replace the bootstrap profile.

The supported workflow requires no native Vidi app. Automated filtered
**App compliance** checks use MDM and the real Alerts v2 incident lifecycle.
iOS detects reported installed prohibited apps; it does not prevent launches
or establish usage. See [App compliance](ios-app-compliance.md) for scheduling,
visibility, deployment, secret controls and real-iPad acceptance.

Dormant native source and historical data remain for compatibility; they are
not provisioned or required by enrollment, compliance or repair.

The current production client baseline consists of:

1. a manually installed enrollment `.mobileconfig` (the bootstrap profile),
2. NanoMDM (the Apple MDM protocol server),
3. server-side MDM inventory and reconciliation.

This document describes the architecture, the security model, and the exact
manual steps required to verify a first real-device enrollment.

## Supported Apple client OS

Vidi supports **iOS 16 or newer** and **iPadOS 16 or newer** for this
server-driven enrollment design. The floor is required by the managed
encrypted-DNS identity bootstrap using `DNSSettings.PayloadCertificateUUID`;
iOS/iPadOS 15 is not supported, and no legacy authentication path is
maintained.

## 1. Which profile is manually installed

The student (or teacher) manually installs **one** combined profile fetched
from `GET /api/mdm/profile/{token}`. It contains:

- `com.apple.mdm` — the MDM enrollment payload (`ServerURL`,
  `CheckInURL`, `IdentityCertificateUUID`, `CheckOutWhenRemoved=true`,
  `Topic=<MDM_PUSH_TOPIC>`; `SignMessage` is intentionally **omitted**
  because NanoMDM authenticates with the `-cert-header` X-Ssl-Client-Cert
  flow),
- `com.apple.dnsSettings.managed` — Vidi's managed DoH configuration
  (DNSProtocol HTTPS, `ServerURL=https://mdm.umitylmz.com/dns-query`, and
  `PayloadCertificateUUID` referencing the same PKCS#12 payload; it has no
  custom `ServerName`, `HTTPExtraHeaders`, or device token),
- `com.apple.security.pkcs12` — the Vidi device identity (a PKCS#12 with a
  per-device client certificate signed by the Vidi CA).

The downloaded profile is attached inside DER CMS `SignedData` and is signed
by the publicly trusted TLS leaf certificate. The Vidi CA is not used as the
outer signer; it remains the private issuer for the device identity inside the
PKCS#12 payload.

This single manually installed profile is what enrollment looks like on
unsupervised iOS. Vidi deliberately keeps the managed DNS configuration in
**this** profile rather than pushing it later through MDM: on unsupervised
devices Apple's encrypted-DNS payload behaves differently depending on
installation method, and the manually installed combined profile is the
correct place for the main DNS configuration. Nothing else (policies,
restrictions) goes into the bootstrap profile.

`ProhibitDisablement` is **not** set anywhere — it requires supervision and
Vidi supports ordinary unsupervised profile-based Device Enrollment only.

The production `mdm.umitylmz.com/dns-query` route forwards verified client
certificate material to DNS. DNS authorizes the certificate Common Name as the
device UUID and also retains the existing signed `X-Device-ID` path for Android
clients. It accepts both RFC 8484 POST `application/dns-message` and GET
`?dns=<base64url-without-padding>` requests.

## 2. MDM-managed profiles

Vidi no longer installs any extra managed profile on iOS. The only profile on
the device is the manually installed bootstrap profile (MDM + identity +
managed DoH); reconciliation/repair never touches it.

The front-end for the repair workflow is the public Fix Issue page
(`/fix-issue/{token}` — see §7), which serves the same-origin static assets
in `services/core/internal/api/assets` (`vidi.css`, `vidi.js`). A device
opens it by navigating to the per-device repair URL; the previous
home-screen launcher (a managed Web Clip) has been removed.

## 3. Why managed DNS stays in the original manual profile

On unsupervised iOS, a DNS payload delivered via an MDM-installed profile may
not activate the same way as one present in a user-installed configuration
profile. The manually installed combined profile is Vidi's only mechanism
that reliably configures the DNS settings at enrollment time. Moving the DNS
payload out would risk silent DoH deactivation — and Vidi cannot detect the
difference on an unsupervised device. Therefore:

- the bootstrap profile keeps MDM + identity + managed DoH,
- reconciliation/repair never touches the bootstrap profile,
- ProfileList can prove the profile is *present* but (on unsupervised iOS)
  cannot prove the student has not disabled the encrypted-DNS setting; the
  UI therefore never claims "DNS disabled" unless it can prove it.

## 4. NanoMDM command flow

All Vidi→device commands go through NanoMDM's management API:

```
PUT /v1/enqueue/{enrollmentID}
Body: raw Apple MDM command plist
Auth: HTTP Basic  (user "nanomdm", password = NANOMDM_API_KEY)
```

NanoMDM is pinned to v0.9.0 (commit 54b9eaf). It stores the command and, when
a push certificate is installed, pushes via APNs; the device picks the command
up at its next check-in. Vidi's command layer (in `services/core`) is the only
caller; NanoMDM is never exposed to browsers or public clients, and the API
key exists only in the server environment.

Every command is:

- generated by a trusted Vidi builder (no arbitrary-plist upload API exists),
- given a unique `CommandUUID`,
- recorded in `mdm_commands` as durable `pending` **before** NanoMDM is
  contacted,
- enqueued through NanoMDM; a transport/enqueue failure conditionally changes
  that row to `failed`, while a concurrent device acknowledgement wins,
- completed/correlated later from the webhook (`acknowledged`, `failed`, or
  `not_now`).

Equivalent pending commands for the same device/purpose are suppressed
(`SELECT EXISTS ... state IN ('queued','pending','not_now')`), so a repair
flow never double-installs a profile.

The initial DeviceInformation/ProfileList enqueue after enrollment is
retried at most four times (immediately, then after 2 s, 10 s, and 30 s),
and only transient NanoMDM transport/status errors are retried. A
`push_error` from NanoMDM leaves the command pending for the next device
check-in; a `command_error` fails the command.

Supported commands: `InstallProfile`, `RemoveProfile`, `ProfileList`,
`DeviceInformation`, `InstalledApplicationList`, `DeviceLock`, and (only when
the optional native-app settings are fully configured) trusted
`InstallApplication` and `Settings` / `ApplicationConfiguration` commands.

## 5. Command/inventory storage

Core-owned schema (created idempotently at Core startup by the versioned
migration ledger `publish_schema_migrations`):

- `mdm_commands` — one row per command: Vidi device id, NanoMDM enrollment
  id, CommandUUID, request type, purpose, profile identifier, raw plist,
  state machine, timestamps, error message.
- `mdm_inventory` — the latest DeviceInformation QueryResponses as JSONB per
  device plus capture time.
- `mdm_profiles` — per-device profile presence, Vidi desired revision, and
  observed Apple `PayloadIdentifier`/`PayloadUUID`/`PayloadVersion` derived
  from valid ProfileList reports, with the last ProfileList timestamp. Apple
  `PayloadVersion` is not Vidi's reconciliation revision; cached ProfileList
  health is trusted for only 15 minutes.
- `mdm_installed_apps` — the latest on-demand InstalledApplicationList
  snapshot per device (bundle id, name, version, capture time).
- `repair_tokens` — SHA-256 hashes of per-device repair capability tokens.
  The active raw token can also be recovered from the latest persisted
  InstallProfile plist because that URL may be reused during reconciliation.
  Command bodies are sensitive server-side data, are not public API output,
  and are never logged.
- `repair_jobs` — the Fix Issue workflow state machine.
- `ios_native_clients` — one Core-owned row per configured native app:
  SHA-256 hashes of the current, pending, and short-lived previous device
  credential, native contact/status/revision state, and an optional APNs
  token. It never stores a plaintext native credential and no teacher/dashboard
  response includes a credential hash or command configuration secret. See
  §5.1 for the staged-credential lifecycle and the treatment of the plaintext
  that exists transiently in MDM command bodies.

### 5.1 Native credential lifecycle and secret storage

The native per-device credential is staged, not replaced in place, so a delayed
or failed MDM delivery can never strand a running client. The lifecycle is:

1. **current** — one hash stored in `ios_native_clients.credential_hash`,
   authoritative for authentication.
2. **pending delivery** — `rotateIOSNativeCredential` generates a new random
   value and stores *only its hash* in `pending_credential_hash`, leaving the
   current hash untouched. The raw value exists only in the trusted MDM
   `InstallApplication` / `ApplicationConfiguration` command body queued to
   deliver it.
3. **pending possession proof** — the command is delivered through NanoMDM.
   NanoMDM accepting the enqueue does **not** mark the credential delivered.
4. **promoted** — the native app authenticates with the pending credential;
   Core atomically (under an advisory lock) moves `pending_credential_hash`
   into `credential_hash` and clears the pending slot.
5. **previous grace** — on promotion, the prior current hash moves into
   `previous_credential_hash` with a short `previous_credential_expires_at`
   grace so an already-running app that still holds the old value is not
   stranded mid-rotation.

A failed or NotNow command leaves the current credential valid; a replacement
can be staged again through the explicit teacher rotation action. Pending
credentials are always scoped to the same device and never authenticate a
different device; a removed device fails closed regardless of whether it still
holds a copied credential.

A device holds at most one active pending credential. If a pending credential
already exists (for example, the MDM command has been delivered but the app has
not yet authenticated with it), a further rotation is refused and reported as
already pending rather than overwriting the existing pending credential. This
guarantees a delivered credential can never be silently replaced by a newer
one that has not yet reached the device.

A pending credential is cleared (leaving the current credential untouched) only
on one of three conditions: the associated credential-bearing MDM command
terminally fails, the enqueue itself fails immediately with no usable delivery,
or the app proves possession and the credential is promoted to current. An
`Acknowledged` or `NotNow` outcome keeps the pending credential in place, so the
credential is never cleared merely because the device briefly delayed applying
it. Command association is tied to the exact pending credential hash, and a
terminal failure only clears the pending credential whose associated command
UUID matches, so a stale/old failed command cannot clear a newer pending
credential.

**Secret storage is accurate, not "hash only".** Identity tables store hashes,
but the plaintext credential necessarily exists transiently inside the
credential-bearing MDM command body (`native_credential` key). When that
command reaches a terminal state (`acknowledged` or `failed`), Core
scrubs/redacts the plaintext value from the retained `mdm_commands.plist`,
replacing it with a fixed placeholder while preserving command UUID, device ID,
request type, purpose, state, timing, and bundle-identifier metadata. This
redaction is applied narrowly to native credential-bearing commands only; the
InstallProfile repair-token body and every other command plist are left
untouched.

The SQLAlchemy models in `services/admin/app/models/mdm.py` mirror these
tables so Admin tooling and Alembic autogenerate never drift; Core remains
the DDL owner.

## 6. Webhook response handling

NanoMDM v0.9.0 posts `mdm.Connect` events with `acknowledge_event`
containing `command_uuid`, `status`, `raw_payload` (Base64 of the device's
command-result plist), `ids.id`, `udid` and `enrollment_id`. Vidi:

1. verifies `X-Hmac-Signature` (fail-closed when the key is unset),
2. correlates by `command_uuid`,
3. parses the raw payload plist for Status / QueryResponses / ProfileList /
   InstalledApplicationList / ErrorChain; follow-up dispatch comes from the
   persisted command row's purpose/scope and `request_type`, not a response `RequestType` key,
4. persists the outcome (`Acknowledged` → acknowledged + profile-presence
   update; `Error` → failed with the first error description; `NotNow` →
   not_now, never success; `CommandFormatError` and unknown/Idle statuses →
   terminal failure),
5. persists compliance source evidence transactionally before returning, then
   projects it durably through Alerts v2; manual inventory/profile follow-up
   retains its existing short-lived background reconciliation,
6. keeps raw payload storage bounded and does not log payload contents.

The `status` field in the pinned event schema is the **device-reported MDM
status**, not the HTTP check-in status; Vidi distinguishes the two.

Apple ProfileList responses use a top-level `ProfileList` array whose entries
carry `PayloadIdentifier`, `PayloadDisplayName`, `PayloadUUID`, and
`PayloadVersion`. A missing or malformed `ProfileList` is rejected without
clearing stored inventory. RemoveProfile uses `Identifier` with
`RequestType=RemoveProfile` and does not include `PayloadUUID`.

## 7. Fix Issue flow

The Fix Issue page is reached at

```
https://panel.umitylmz.com/fix-issue/<repair-token>
```

Opening it never triggers MDM traffic. The page opens on the Checking state
and only pressing **Check Again / Fix Issue** creates a repair job:

1. `POST /fix-issue/api/jobs` (token-authenticated) creates the job.
2. Vidi requests `ProfileList`; minimal `DeviceInformation` is requested only
   when the inventory is older than 24 hours. InstalledApplicationList stays
   on-demand only for full inventory; automatic filtered compliance is separate.
3. the job polls until the acknowledging webhook re-evaluates the device's
   profile state,
4. the page polls `GET /fix-issue/api/jobs/{id}` every 1.5 s and stops after
   the job becomes terminal or reaches the 90 s timeout.

Results: `healthy`, `repairing`, `repaired`, `manual_action_required`,
`device_unreachable`, `management_removed`, `error`. When iOS requires user
interaction, the job returns `manual_action_required` with concise Settings
instructions. The browser never talks to NanoMDM.

## 8. Unsupervised limitations

- MDM enrollment and the managed DNS payload are removable by the student;
  Vidi's model is **removable but detectable** (`CheckOutWhenRemoved=true` —
  removal triggers the existing CheckOut path: device marked `removed` plus a
  removal alert).
- ProfileList presence does not prove DNS enforcement (see §3).
- There is no passcode management, no supervised-only feature, no ADE/ASM
  dependency, and no battery-heavy VPN. The managed-DoH + APNs architecture
  is intentionally passive; inventory is event-driven or explicitly
  requested, never polled.

## 9. Repair-token security model

- 32 random bytes per device (`RawURLEncoding`), indexed by a SHA-256 hex hash
  in `repair_tokens`; the active token is also present in the latest
  InstallProfile command body so reconciliation can reuse the URL already on
  the device. Command storage is sensitive server-side data.
- Scoped to exactly one device: the token resolves only that device's
  repair status and can create repair jobs for that device.
- It cannot read teacher information, enumerate devices, lock/unlock, alter
  students, issue arbitrary MDM commands, or install arbitrary profiles.
- Revocable and rate-limited by the device-based limiter; reconciliation does
  not rotate a recoverable active token or invalidate the URL already on the
  device.
- Because the repair URL is user-inspectable, the token is treated as
  user-visible and grants only this minimal repair surface.

## 10. Teacher-side iOS status

The device detail response carries an `ios` object with:

- `mdm_state`, `last_mdm_contact`,
- `os_version`, `model`, `battery_level`, `available_storage`
  (from the latest DeviceInformation; Apple reports `battery_level` as a
  fraction from `0.0` to `1.0`, with `-1.0` unknown, and Vidi displays valid
  values as percentages),
- `profiles` (desired-profile reconciliation state per identifier:
  current/missing/outdated/unknown),
- `inventory_timestamp`, `installed_apps_timestamp`.
- App compliance is read separately at `GET /api/teacher/devices/{id}/ios/compliance`,
  with source timestamps, per-app observations and freshness. Dormant native
  telemetry is not a required health dimension.

Actions (teacher-owned, via the existing ownership checks):

- `POST /api/teacher/devices/{id}/ios/refresh` — ProfileList (+
  DeviceInformation when stale),
- `POST /api/teacher/devices/{id}/ios/apps/refresh` — full InstalledApplicationList
  (on demand only; separate from automatic filtered compliance),
- `POST /api/teacher/devices/{id}/ios/reconcile` — re-evaluate desired
  profiles and enqueue installs,
- `GET /api/teacher/devices/{id}/ios/apps` — stored app inventory (never
  exposed across teachers).
- `POST /api/teacher/devices/{id}/ios/native-app/install` — enqueue only the
  trusted Vidi `InstallApplication` builder for a configured native app.
- `POST /api/teacher/devices/{id}/ios/native-app/rotate-credential` — stage a
  new per-device capability and enqueue only the trusted application
  configuration builder. The current credential stays valid until the app
  proves possession of the new one; the raw capability is present only in the
  sensitive MDM command body needed to deliver it, and that body is redacted
  once the command reaches a terminal state.

Teachers cannot submit arbitrary MDM plists or profiles.

## 11. Dormant native Family Controls / ManagedSettings preparation

The native source skeleton is under `ios/Vidi`. It separates managed
configuration reading, Keychain credential storage, the native Core API client,
Family Controls authorization, ManagedSettings enforcement, and policy
reconciliation. Core is still authoritative for per-device policy; the native
API authenticates with the MDM-delivered per-device bearer capability, never
with `device_id` alone.

The first native phase exposes only `always_block` and `temporary_block` for
iOS bundle IDs. Daily allowance, weekly allowance, and curfew stay Android
only until the future DeviceActivity capability is independently designed and
validated. Android policy and telemetry behavior are unchanged.

The legacy manual native-install endpoint remains opt-in and is not used by
profile-only operation: Core requires both `IOS_NATIVE_APP_STORE_ID`
and `IOS_NATIVE_APP_BUNDLE_ID`, validates those values, delivers only fixed
managed configuration keys (`device_id`, `server_url`, `native_credential`),
and refuses arbitrary plist content. Credential rotation uses the staged
lifecycle in §5.1: the current hash stays valid until the app proves possession
of the pending value, and only the immediately previous hash remains valid for
the short Core-controlled grace period. A removed device fails native
authentication even if it still holds a copied capability.

The Swift client reconciles policy on initial launch, on return to foreground,
and on manual refresh (APNs remains a future nudge, never the only path to
convergence). Reconciliation is single-flight (no duplicate concurrent runs)
and never prompts for Family Controls authorization automatically — that stays
an explicit user action. A missing managed configuration (before the first MDM
ApplicationConfiguration delivery) is surfaced as state, not a crash.

There is an explicit feasibility boundary: MDM inventory provides bundle IDs,
whereas Family Controls / ManagedSettings can use opaque application tokens.
Vidi does not fake a conversion, use a private API, or state that enforcement
works before Xcode validation confirms a supported entitlement-compatible
resolution path. The `ApplicationTokenResolving` abstraction in the Swift
skeleton is a **temporary feasibility boundary**, not a production mechanism:
the macOS/Xcode phase will investigate Apple's public APIs resembling
`Application(bundleIdentifier:)` with
`ManagedSettingsStore.application.blockedApplications` instead of token-based
shields, and `ApplicationTokenResolving` may be removed once that path is
verified against the actual SDK. The skeleton reports this condition as
`unavailable` rather than claiming policy is active. Core stores APNs
registration data only; it does not provision or send APNs notifications in
this phase.

Required macOS/Xcode acceptance before enabling production installation:

1. create the app target and provisioning configuration for iOS/iPadOS 16+;
2. validate Family Controls authorization and the public bundle-ID/token path
   on a real enrolled device;
3. prove ManagedSettings applies and clears shields for the selected policy;
4. verify managed configuration delivery, Keychain rotation, status/ack,
   startup/foreground reconciliation, and the fallback without APNs;
5. separately provision APNs before any push delivery is implemented.

## 12. Manual first-enrollment test

Requirements: a real iPhone on iOS 16+ or iPad on iPadOS 16+ with no MDM
profile, a push certificate installed in NanoMDM (`PUT /v1/pushcert`), `MDM_PUSH_TOPIC` set,
and the CA certificate trusted by the device (serve the CA via
`https://panel.umitylmz.com/vidi_ca.crt` and install it as a trust profile,
or use the development setup with the development CA).

1. Create a student + **new** enrollment token in the dashboard (especially
   after the Legacy PKCS#12 compatibility fix; old unused tokens may retain a
   cached Modern-encoded identity).
2. On the device, open Safari at
   `https://panel.umitylmz.com/api/mdm/profile/{token}`.
3. Install and trust the Vidi profile. The device performs Authenticate and
   TokenUpdate; Vidi's webhook creates the device row and enqueues the
   DeviceInformation / ProfileList bootstrap reports.
4. Verify `mdm_commands` rows (`state=pending`), then after the device
   checks in, `state=acknowledged`.
   On the device: Settings → General → VPN & Device Management shows the
   Vidi enrollment profile.
5. Open the per-device Fix Issue URL; the page opens on the Checking state.

### Verifying InstallProfile / ProfileList / DeviceInformation round trips

- Issue "Refresh iOS Status" on the device detail page; watch
  `mdm_commands` gain a `ProfileList` row; after the check-in, the `ios`
  section updates `inventory_timestamp` and `profiles`.
- Issue "Refresh Installed Apps"; the on-demand list appears under the iOS
  section.

### Verifying CheckOut / removal alerts

- Settings → General → VPN & Device Management → Remove Management (enter
  the device passcode). The webhook marks the device `removed` and creates
  the `removed` alert; the dashboard shows the alert and `ios.mdm_state =
  removed`.

## 13. Environment

Deployment configuration used by the iOS client:

- `IOS_COMPLIANCE_KEYS`, `IOS_COMPLIANCE_ACTIVE_KEY` — required server-side
  recoverable encryption keyring; see the [rollout guide](ios-app-compliance.md).

- `MDM_PUSH_TOPIC` — required for the enrollment profile to be served.
- `NANOMDM_API_URL`, `NANOMDM_API_KEY` — NanoMDM management API (server-side
  only).
- `NANOMDM_WEBHOOK_KEY` — webhook HMAC shared secret (fail-closed).
- `FIX_ISSUE_PUBLIC_BASE` (optional) — default
  `https://panel.umitylmz.com`; set to the dev gateway URL in development so
  the Fix Issue URL points at the local stack.
- `IOS_NATIVE_APP_STORE_ID`, `IOS_NATIVE_APP_BUNDLE_ID` (optional, together)
  — enable only after the native App Store app and its MDM installation
  contract are ready; leaving both blank keeps existing enrollment unchanged.
- `IOS_NATIVE_API_BASE` (optional) — public HTTPS Core API base placed in the
  app's managed configuration; defaults to `MDM_SERVER_URL` when omitted.
