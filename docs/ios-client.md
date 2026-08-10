# Vidi iOS Client Architecture (server-driven)

Vidi's iOS client is **not a native iOS application**. There is no Xcode
project, no Swift, no App Store app, no VPN, and nothing runs in the
background on the student's iPhone except Apple's own MDM/APNs machinery.
Everything else lives on the Vidi server.

The client consists of:

1. a manually installed enrollment `.mobileconfig` (the bootstrap profile),
2. NanoMDM (the Apple MDM protocol server),
3. MDM-installed Vidi configuration profiles (the "Vidi Repair Web Clip"),
4. a lightweight student-facing "Fix Issue" Web Clip,
5. server-side MDM inventory and reconciliation.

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
correct place for the main DNS configuration. Nothing else (policies, web
clips, restrictions) goes into the bootstrap profile.

`ProhibitDisablement` is **not** set anywhere — it requires supervision and
Vidi supports ordinary unsupervised profile-based Device Enrollment only.

The production `mdm.umitylmz.com/dns-query` route forwards verified client
certificate material to DNS. DNS authorizes the certificate Common Name as the
device UUID and also retains the existing signed `X-Device-ID` path for Android
clients. It accepts both RFC 8484 POST `application/dns-message` and GET
`?dns=<base64url-without-padding>` requests.

## 2. Which profiles are MDM-managed

After the device completes Authenticate + TokenUpdate, Vidi installs extra
profiles **through NanoMDM** (never inside the bootstrap profile). The first
managed profile is:

- `com.vidi.repair.webclip` — the "Fix Issue" Web Clip
  (`com.apple.webClip.managed`, label "Vidi", FullScreen, Precomposed,
  IsRemovable=false, with Vidi's square PNG icon embedded, pointing at a
  per-device repair URL carrying a scoped capability token).

Future profiles (e.g. a web filter or managed Wi-Fi) plug into the same
trusted desired-profile registry, but none are implemented yet.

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
POST /v1/enqueue/{enrollmentID}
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

The initial Web Clip enqueue is retried at most four times (immediately, then
after 2 s, 10 s, and 30 s), and only transient NanoMDM transport/status errors
are retried. A `push_error` from NanoMDM leaves the command pending for the
next device check-in; a `command_error` fails the command.

Supported commands: `InstallProfile`, `RemoveProfile`, `ProfileList`,
`DeviceInformation`, `InstalledApplicationList`, `DeviceLock`.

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
  InstallProfile plist because that URL must be reused during reconciliation;
  older terminal Web Clip command bodies are scrubbed after a successful
  install. Command bodies are sensitive server-side data, are not public API
  output, and are never logged.
- `repair_jobs` — the Fix Issue workflow state machine.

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
   persisted command row's `request_type`, not a response `RequestType` key,
4. persists the outcome (`Acknowledged` → acknowledged + profile-presence
   update; `Error` → failed with the first error description; `NotNow` →
   not_now, never success; `CommandFormatError` and unknown/Idle statuses →
   terminal failure),
5. runs follow-up inventory/profile reconciliation in a deliberately
   short-lived background task so the webhook reply is never blocked,
6. keeps raw payload storage bounded and does not log payload contents.

The `status` field in the pinned event schema is the **device-reported MDM
status**, not the HTTP check-in status; Vidi distinguishes the two.

Apple ProfileList responses use a top-level `ProfileList` array whose entries
carry `PayloadIdentifier`, `PayloadDisplayName`, `PayloadUUID`, and
`PayloadVersion`. A missing or malformed `ProfileList` is rejected without
clearing stored inventory. RemoveProfile uses `Identifier` with
`RequestType=RemoveProfile` and does not include `PayloadUUID`.

## 7. Fix Issue Web Clip flow

The managed Web Clip stores a URL of the form

```
https://panel.umitylmz.com/fix-issue/<repair-token>
```

Opening it never triggers MDM traffic. The page shows, from the *cached*
profile inventory, either "Everything is working" or "Checking…". Only
pressing **Check Again / Fix Issue** creates a repair job:

1. `POST /fix-issue/api/jobs` (token-authenticated) creates the job.
2. Vidi requests `ProfileList`; its cached health is trusted for 15 minutes,
   while minimal `DeviceInformation` is requested only when the inventory is
   older than 24 hours. InstalledApplicationList remains on-demand only.
3. the job polls until the acknowledging webhook re-evaluates the desired
   profile state,
4. missing/outdated profiles are reinstalled through NanoMDM,
5. the page polls `GET /fix-issue/api/jobs/{id}` every 1.5 s and stops after
   the job becomes terminal or reaches the 90 s timeout.

Results: `healthy`, `repairing`, `repaired`, `manual_action_required`,
`device_unreachable`, `management_removed`, `error`. The page shows only the
three minimal states; when iOS requires user interaction (e.g. the profile
cannot be reinstalled automatically), it returns `manual_action_required`
with concise Settings instructions. The browser never talks to NanoMDM.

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
  the device. Older terminal Web Clip bodies are scrubbed, and command
  storage is sensitive server-side data.
- Scoped to exactly one device: the token resolves only that device's
  repair status and can create repair jobs for that device.
- It cannot read teacher information, enumerate devices, lock/unlock, alter
  students, issue arbitrary MDM commands, or install arbitrary profiles.
- Revocable and rate-limited by the device-based limiter; reconciliation does
  not rotate a recoverable active token or invalidate the URL already on the
  device.
- Because the Web Clip URL is user-inspectable, the token is treated as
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

Actions (teacher-owned, via the existing ownership checks):

- `POST /api/teacher/devices/{id}/ios/refresh` — ProfileList (+
  DeviceInformation when stale),
- `POST /api/teacher/devices/{id}/ios/apps/refresh` — InstalledApplicationList
  (on demand only),
- `POST /api/teacher/devices/{id}/ios/reconcile` — re-evaluate desired
  profiles and enqueue installs,
- `GET /api/teacher/devices/{id}/ios/apps` — stored app inventory (never
  exposed across teachers).

Teachers cannot submit arbitrary MDM plists or profiles.

## 11. Manual first-enrollment test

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
   TokenUpdate; Vidi's webhook creates the device row and enqueues the Web
   Clip install.
4. Verify `mdm_commands` rows (`state=pending`), then after the device
   checks in, `state=acknowledged` and `mdm_profiles` shows the web clip.
   On the device: Settings → General → VPN & Device Management shows Vidi
   (MDM) and the "Vidi" Web Clip appears on the home screen.
5. The Fix Issue page opens and shows "Everything is working" from cached
   state.

### Verifying InstallProfile / ProfileList / DeviceInformation round trips

- Issue "Refresh iOS Status" on the device detail page; watch
  `mdm_commands` gain a `ProfileList` row; after the check-in, the `ios`
  section updates `inventory_timestamp` and `profiles`.
- Issue "Refresh Installed Apps"; the on-demand list appears under the iOS
  section.

### Verifying profile reconciliation

- Delete the Web Clip profile manually (Settings → VPN & Device Management →
  remove the Vidi profile — this triggers CheckOut; remove only the Web Clip,
  which does not trigger CheckOut is not possible on real iOS for managed
  profiles; instead test reconciliation by changing the Vidi desired revision
  in the registry or by removing the row via SQL and pressing Reconcile).
- The repair workflow reinstalls it; `mdm_profiles` flips back after the
  next acknowledged InstallProfile.

### Verifying CheckOut / removal alerts

- Settings → General → VPN & Device Management → Remove Management (enter
  the device passcode). The webhook marks the device `removed` and creates
  the `removed` alert; the dashboard shows the alert and `ios.mdm_state =
  removed`.

## 12. Environment

`.env` additions used by the iOS client:

- `MDM_PUSH_TOPIC` — required for the enrollment profile to be served.
- `NANOMDM_API_URL`, `NANOMDM_API_KEY` — NanoMDM management API (server-side
  only).
- `NANOMDM_WEBHOOK_KEY` — webhook HMAC shared secret (fail-closed).
- `FIX_ISSUE_PUBLIC_BASE` (optional) — default
  `https://panel.umitylmz.com`; set to the dev gateway URL in development so
  the Web Clip points at the local stack.
