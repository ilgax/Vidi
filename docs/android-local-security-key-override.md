# Android local security-key override

The implementation was audited against `origin/master` at `b1462b0`, fetched
before implementation. It uses the existing Secure Lock enforcer and surface
owner. It creates no developer login, developer session, alternate teacher lock
state, background service, or local password/recovery fallback.

## Audit and integration decisions

| Existing path | Finding and integration |
| --- | --- |
| `SecureLockEnforcer` / `EnforcementRuntime` | One process owner applies authenticated revisions and reconciles local OS events. Previously, keyguard dismissal relocked both surfaces immediately. Surface deadlines and the ephemeral ceremony now belong to this same enforcer. |
| `SecureLockOverlay` / `SecureLockSurfaceHost` | One opaque, touch-consuming window, preferring the connected Accessibility service and falling back to the application context. Attachment failures and service disconnects already reconcile. The artwork now receives touch-down and click callbacks; normal presentation has no override controls, hints, or tap counts. |
| Device Admin | The initial teacher lock still requests `lockNow()` after observed attachment. Unusable surfaces retain the system-lock safety fallback. Pending attachment is bounded to one second so a window that never attaches cannot suppress system locking indefinitely. |
| `DeviceStore` / `LockStateReconciler` | Existing lock ordering rejects stale and conflicting equal revisions. A separate bound override revision changes only effective enforcement. Equal authoritative snapshots preserve an override, including presentation repair. |
| Direct Boot marker / handoff | Device-protected state originally held only authoritative active intent and revision. It now also holds a successful override revision and a hash binding it to the signed token and server enrollment generation. Teacher content, tokens, keys, assertions, and audit payloads remain credential protected. Runtime adoption still precedes all surface callbacks; restoring an already accepted lock does not act as a new teacher Lock command after the boot PIN. |
| Developer passkey / dashboard login | Master already uses native Credential Manager on Android; Admin verifies existing COSE keys with required user verification and configured Android signing origins. The local flow uses the same Credential Manager API and registered row without calling the developer authentication endpoints. Normal passkey login/registration/removal remain intact. |
| Enrollment lifecycle | The existing server-generated `media_enrollment_generation` identifies enrollment instances. Authorization, override, and audit are bound to that identity. Identity/generation changes and authoritative unenrollment invalidate the cached verifier and override. Ordinary cleanup still cannot clear teacher lock intent. |

## Surface and gesture policy

A teacher Lock initially attaches its blocker and requests the Android system
lock. After Android PIN dismissal:

- An attached Accessibility overlay remains primary containment. Keyguard
  disappearance alone does not request another system lock.
- `TYPE_ACCESSIBILITY_OVERLAY` is layered above the keyguard, so after the
  initial `lockNow()` the Accessibility blocker covers a keyguard that stays
  locked underneath it. Its artwork taps therefore count while the keyguard is
  locked. The application overlay sits below the keyguard and only counts taps
  after PIN dismissal.
- An attached application overlay remains opaque and consumes input. The
  observed locked-to-unlocked transition starts a two-second relock deadline.
- The first artwork touch-down before that deadline cancels it and starts one
  fixed ten-second gesture deadline. Further touches never move this deadline.
- Ten completed consecutive artwork clicks, each less than 500 ms apart as in
  the existing developer artwork gesture, open the override flow. Accessibility
  users can perform that gesture without a short relock deadline.
- Application gesture expiry requests `lockNow()` immediately. Fewer taps do
  not enter authentication. Taps/holds on other parts of the blocker do not
  reserve the gesture window.
- Accessibility loss reconciles through the existing application fallback;
  if usable, it adopts conservative application timing. No usable blocker
  retains Device Admin locking. Android/OEM restrictions are still best effort.

The enforcer uses elapsed realtime and schedules its own deadlines on the main
Handler. It does not depend on network, heartbeat cadence, or a UsageStats
monitoring lease for timer expiry. The blocker stays attached during both
application deadlines and the Activity launch.

## Explicit server designation and synchronization

Apply the additive Admin Alembic migration `73d1fa2b5e84` before deploying the
updated backend services, then deploy the updated Android client. Nothing is automatically designated.

A real, active developer account can designate **one of its existing credential
row UUIDs** under Account › Android developer authentication › Lock override
security key in the dashboard, or with an authenticated request:

```http
PUT /api/auth/passkey/secure-lock-credential
Content-Type: application/json
Authorization: Bearer <developer dashboard token>

{"credential_id":"<existing passkey row UUID>"}
```

Send `{"credential_id":null}` to revoke. Teachers, impersonated sessions,
unknown keys and credentials owned by another account cannot designate a key.
This is one explicit deployment-wide designation, rather than every developer
credential. Changing it advances a monotonic authorization version and writes an
Admin audit event. Credential deletion, account deactivation and loss of the
`dev` role revoke it and advance the version as well. No key name, AAGUID,
transport, device type, or registration order selects a credential.

Admin converts the stored COSE public key into SPKI public verifier material
and preserves its COSE algorithm. Supported local algorithms are ES256/P-256
and RS256 with RSA keys of at least 2048 bits. Unsupported keys cannot be
designated; their normal dashboard/developer authentication is unaffected.

Core obtains the snapshot using the existing authenticated internal Admin
channel, adds device UUID and enrollment generation, and returns
`local_lock_authorization` on authenticated check-in. The credential ID, public
key, RP ID, approved Android signing origins, account user handle, backup policy,
reference UUID, and authorization version are non-secret verifier material.
The tablet stores this in credential-protected DataStore. A lower version or
mismatched enrollment snapshot is rejected.

An explicit null verifier revokes local use at the next successful synchronized
snapshot. Internal service/network failure omits the snapshot, retaining the
last cache. There is no offline expiry. Revocation cannot reach an offline tablet
until synchronization; a previously successful override of revision N remains
valid for N, but future authentication uses the updated authorization.

The RP identity and signing certificate association use the existing Admin
`RP_ID`, `RP_ORIGIN`, `ANDROID_PACKAGE_NAME`, `ANDROID_RELEASE_CERT_SHA256`,
`ANDROID_PLAY_APP_SIGNING_CERT_SHA256` and Digital Asset Links deployment. No permissive debug origin is added.

## Offline assertion verification

Each request generates a new 32-byte SecureRandom challenge, requires user
verification and supplies exactly one `allowCredentials` entry. Credential
Manager is the transport/UI; a returned credential alone never releases a lock.

Android verifies both credential ID representations, the bound account handle when returned,
`webauthn.get`, challenge, approved Android origin, non-cross-origin operation,
RP ID hash, user presence, user verification, backup flag consistency, eligible
backup policy when known, and the cryptographic signature over authenticator
data plus SHA-256(clientDataJSON). It enforces the cached algorithm and key
parameters, bounds input, rejects invalid encodings/duplicate JSON members,
attestation flags, reserved flags, and unsupported extensions/trailing data.
No extensions are requested. Incomplete responses and missing verifiers fail
closed. Every response consumes its challenge, including failed responses;
retries require a fresh gesture and challenge. Replay across attempts fails.
Offline signature counters are not written back into normal server login state;
fresh challenges supply replay protection without conflicting with other
legitimate online uses of the same credential.

References: [Android Credential Manager passkey authentication](https://developer.android.com/identity/passkeys/sign-in-with-passkeys)
and [WebAuthn assertion verification](https://www.w3.org/TR/webauthn-3/#sctn-verifying-assertion).

## Ceremony containment and lifetime

Ten taps create an in-memory capability tied to the current lock revision and
a fixed 60-second maximum, including Activity launch. The non-exported override
Activity presents an opaque secure Vidi window. The existing overlay is removed
only after that Activity commits its first complete drawn frame. If that handoff
cannot complete, the overlay and system-lock safety behavior remain in place.

The Activity offers only the minimal security-key description, one action and
Cancel. A verification failure shows a generic message and restores the normal
blocker/system lock; retry starts with the hidden artwork gesture again. It
never shows account identity, credential IDs, key metadata or diagnostics.

The Activity is shown over the keyguard. Before Credential Manager it asks
Android to dismiss a locked keyguard (the device PIN), since Credential Manager
and the security-key UI cannot run over it.

Window-focus loss outside a keyguard/Credential Manager request, Activity
stop/destruction outside such a request, cancellation, verification failure,
timeout, missing containment and a newer teacher revision revoke the capability.
The real blocker is restored before finishing the Activity or relocking.

The keyguard bouncer, Credential Manager and the USB/NFC security-key UI may
take focus or stop the Activity (Google Play services may show the security-key
step as a full-screen Activity). While such a requested surface is in front, the
Activity remains the ceremony owner, bounded by the 60-second deadline. If
Accessibility reports a home screen or any launchable app in front during that
time, the capability is revoked immediately. A returned assertion is committed
only after the Activity is visible again. Process recreation cannot restore a
capability. There is no persisted ceremony suppression.

A revocable in-memory lease serializes Activity cancellation against the final
durable release. Audit is staged durably first. Only a still-authorized commit
writes the independent boot override and promotes that audit to an uploadable
success. An interrupted final credential write recovers the bound override and
audit from the boot marker; an interrupted initial audit write leaves the lock
active. New locks still use the authoritative revision ordering and no
successful override writes `devices.locked_until`, `devices.lock_revision`, or
developer settings.

## Audit and health

Successful local releases queue `local_lock_overrides` for existing authenticated
check-in. Core records idempotent, device-reported audit events in
`secure_lock_override_events`, with device, enrollment generation, client event
UUID, lock revision, timestamp, authorized credential reference and authorization
version. Device time is reported context, not a trusted server timestamp;
`received_at` records server receipt. Generation mismatch and removed devices
cannot ingest stale events. Acknowledgment removes committed events locally;
network/database failure leaves them queued. The bounded local queue fails
closed when full rather than dropping a success to create space.

No raw challenges, signatures, authenticator data or client data are cached or
uploaded. Audit is evidence of a device-reported local success, never a server
assertion verification or developer login proof.

Enforcement health adds `local_override_revision`. Fresh evidence of an override
matching the current desired revision displays **Locally overridden** on the
dashboard. A new teacher revision restores enforcement. Accessibility containment
remains securely locked after keyguard dismissal when its other capabilities
are healthy; absent/stale containment retains existing degraded/lost reporting.

## Validation and physical-device acceptance

Automated coverage includes surface deadlines, fixed gesture maximum, hidden
rendered entry, assertion signatures and negative/replay cases, current/new lock
revisions, cancellation/containment/timeouts/process loss, persistent boot
recovery, interrupted writes, enrollment isolation, authoritative revocation,
real passkey registration/designation/removal, and idempotent audit ingestion.

Physical-device checks are **not yet executed**. Record device/OEM, Android
version, signing/build identity and enabled capabilities for each:

- [ ] Accessibility blocker remains opaque and consumes input after entering
  Android PIN. Ordinary applications cannot receive touches; keyguard dismissal
  alone does not relock.
- [ ] With Accessibility disabled, enter Android PIN; application blocker remains
  visible/input-consuming and system relock occurs about two seconds after the
  observed unlock. Measure monotonic timestamps and allow for OS scheduling.
- [ ] Verify artwork ACTION_DOWN delivery during that two-second window. Hold,
  tap nine times, pause, tap elsewhere and repeat: the ten-second deadline never
  extends and failed gestures relock. Ten valid taps enter authentication.
- [ ] With the designated physical key, disable all networking and authenticate
  through Credential Manager. Validate USB/NFC availability, RP/app association
  caching offline, UP/UV interaction and fullscreen/bottom-sheet behavior.
- [ ] Cancel or unplug the key; use another credential from the same developer
  and a different developer. Verify generic failure and restored containment.
- [ ] Press Home, open recents, rotate, screen off, stop/recreate/kill the process
  during handoff and during Credential Manager. The lock remains active on all
  interruptions and no student's app is intentionally exposed.
- [ ] Apply a newer teacher Lock while authentication is underway. The old
  assertion cannot release the new revision. Teacher Unlock still works.
- [ ] Disable/disconnect Accessibility during an active lock and gesture. Verify
  immediate application fallback and conservative timing; revoke application
  overlay too and confirm system-lock safety behavior.
- [ ] Reboot before and after a successful override. Before credentials are
  available, only bound device-protected enforcement metadata is accessed.
  Overridden revision N stays released; a teacher lock N+1 enforces normally.
- [ ] Revoke/rotate/delete the designation online and synchronize; subsequent
  local use follows that authorization. Repeat offline before synchronization
  to verify the intended cached authorization behavior.
- [ ] Authoritatively unenroll, then enroll again (including same device UUID/
  signed token with a different server generation). Prior override/verifier and
  telemetry never transfer into the new enrollment.
