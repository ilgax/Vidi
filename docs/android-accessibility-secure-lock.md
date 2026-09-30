# Android Accessibility and Secure Lock

The current behavior includes [local security-key override](android-local-security-key-override.md).
That document records the implementation audit, explicit credential designation,
offline verification, revision-bound override and physical-device acceptance.

This change is Android-specific. Device Admin plus ordinary Android permissions
provide best-effort protection, not Device Owner enforcement. Vidi cannot override
system UI, force-stop, app-data removal, permission revocation or OS process
scheduling. There is no forensic or zero-frame guarantee. Physical-device checks
below remain required; automated tests are not evidence of OEM acceptance.

## Runtime and foreground detection

`EnforcementRuntime` is one process-scoped owner of the existing foreground
tracker and app-block monitor, plus `SecureLockEnforcer`. VPN lifecycle retains
network ownership and an idempotent monitoring lease. An Accessibility lease
can keep ordinary app enforcement running across VPN restarts. There is no IPC,
new Android process or new foreground service.

The 500 ms UsageStats loop is lease-driven, never construction-driven. Merely
existing, opening `MainActivity` or constructing `EnforcementRuntime` does not
start it. It runs only while a consumer needs foreground discovery:

- VPN/DNS monitoring is active (the existing UsageEvents foreground-evidence
  contract is unchanged), or
- an app-block policy is active and Accessibility is not connected, so
  UsageStats must serve as the blocking fallback.

When Accessibility is connected, `TYPE_WINDOW_STATE_CHANGED` events drive
blocking immediately regardless of polling. When the service disconnects while
a policy is active, the UsageStats fallback lease starts promptly; when the last
consumer disappears the loop stops.

Accessibility accepts only `TYPE_WINDOW_STATE_CHANGED` and reads only
`AccessibilityEvent.packageName`. The event updates the shared foreground tracker
and wakes the existing app-policy loop without waiting for its 500 ms poll.
UsageStats stays available for fallback and newer-transition reconciliation.
Duplicate package observations retain the session boundary. The blocker's own
window does not become a new foreground app. Existing policy evaluation,
trusted time, quotas, requests and attempt ledger remain in use. DNS evidence
continues using its existing UsageEvents contract; Accessibility does not add
foreground-event uploads or new browsing evidence.

Ordinary app blocking always uses its existing application overlay. Secure Lock
temporarily pauses that surface while its own blocker is active.

## Local lock state and ordering

The existing `lock_revision` and nullable `locked_until` remain the protocol.
Android server writes use the existing year-9999 sentinel, ignoring supplied
durations for compatibility. Android check-in preserves any non-null desired
lock independently of its timestamp. iOS continues its existing timed behavior.

FCM carries only `action=checkin`. All authenticated check-in consumers apply
received lock state through the same runtime. FCM failure does not prevent the
server from committing Lock or Unlock: it reports pending delivery instead.

Application of a newer authenticated revision is serialized:

1. Synchronously commit only `active` and `revision` to device-protected storage.
2. Persist message/image and lock snapshot in the existing credential-protected
   DataStore. Recover from the marker if this second write is interrupted.
3. Mark the enforcer active and attach one opaque, full-screen, touch-consuming
   blocker. Remote image loading never delays attachment; local focus artwork
   is the placeholder. There is no student unlock control.
4. Observe attachment (`isAttachedToWindow`/attachment callback).
5. Invoke `DevicePolicyManager.lockNow()` when Device Admin is active.

If attachment fails, attempt the application-overlay fallback when permitted.
If no surface can attach, still request the Device Admin system lock and report
missing enforcement. System-lock errors do not clear accepted intent. The local
application sequence is non-cancellable once persistence begins.

Equal revisions can re-present persisted state but cannot change lock intent.
Older revisions are ignored. Only a newer authenticated unlocked state clears
the marker and removes the blocker. Time, network loss, FCM loss, VPN loss,
reboot, notification interaction and local enrollment cleanup cannot unlock.
If teacher Unlock occurs offline, local blocking remains until authenticated
reconciliation receives the newer revision.

### Authoritative unenrollment

An authenticated server-side device removal (the authoritative
`404 device not found` / `CheckinOutcome.DEVICE_REMOVED` response) is a terminal
local lifecycle event and is the one explicit exception to "only a newer
authenticated Unlock revision releases Secure Lock": authoritative enrollment
termination also releases all enrollment-owned enforcement.

The ordered shutdown is:

1. release Secure Lock locally (`EnforcementRuntime.clearForAuthoritativeUnenrollment()`):
   reset the in-memory `SecureLockEnforcer`, remove the attached Secure Lock
   surface, clear the device-protected `SecureLockMarker` and reset the local
   lock revision/message/image state;
2. clear enrollment identity (`DeviceStore.clear()`);
3. cancel heartbeat/recovery WorkManager work;
4. stop VPN/monitoring as before.

`SecureLockMarkerPersistence.clearForAuthoritativeUnenrollment()` is the only
operation allowed to bypass the marker's monotonic-revision protection.
Ordinary lock/unlock handling keeps the existing monotonic guarantees, and
ordinary local cleanup (`clearLockState`, `clearLockStateAtRevision`, `clear`)
still cannot release an accepted lock. A previous enrollment's revision never
poisons the next enrollment: after authoritative removal, a fresh enrollment is
accepted normally even at revision `0` or another lower revision.

If the teacher removes a device while the tablet is offline, there is no remote
bypass. The tablet stays in its current local Secure Lock state until it
reconnects and the authenticated old identity receives the authoritative 404;
only then is local enrollment plus Secure Lock cleared. Ordinary backend
failures (503/5xx, transport errors) never clear the lock or identity.

## Surface selection and enforcement

Connected Accessibility is the preferred window context, using
`WindowManager.LayoutParams.TYPE_ACCESSIBILITY_OVERLAY`. Otherwise use
`TYPE_APPLICATION_OVERLAY` with the existing Draw Over Other Apps permission.
If the connected service cannot attach, the normal overlay is a degraded
fallback. Removal is synchronous before replacement; two Secure Lock surfaces
are never intentionally rendered together.

Every accepted window event reconciles the local blocker. An attached
Accessibility overlay remains the primary containment after keyguard dismissal.
An application overlay starts a two-second relock deadline on an observed
locked-to-unlocked transition; artwork interaction can reserve a fixed ten-second
hidden gesture window while the blocker stays attached. Duplicate
events are debounced using elapsed realtime; sleeping devices are not repeatedly
locked for unrelated polling. Screen/user lifecycle events, committed revisions
and the lease-driven foreground poll (when a lease is active) also reconcile
local state. None of these paths waits for a network response. Notification
remains a status/tappable LockActivity fallback, without automatic full-screen
Activity launch. LockActivity and screen pinning remain in the repository
pending separate real-device parity validation.

## Boot recovery and Direct Boot enforcement

Secure Lock enforcement is pre-armed before the first credential unlock as far
as plain Android (non-Device-Owner) permits:

1. `ACTION_LOCKED_BOOT_COMPLETED` reads only the minimal device-protected marker
   (`active`, `revision`, bound successful override revision) and never clears it or accesses credentials.
2. If the marker says Secure Lock is active, the Direct Boot path attaches the
   best available blocker through the process-scoped `SecureLockSurfaceHost`.
   `VidiAccessibilityService` is declared `android:directBootAware="true"`, so a
   connected service supplies the already-approved `TYPE_ACCESSIBILITY_OVERLAY`.
   Otherwise, when `SYSTEM_ALERT_WINDOW` is available, the normal
   `TYPE_APPLICATION_OVERLAY` fallback is pre-armed where Android permits it.
3. Pre-unlock presentation is generic and localized only (bundled focus artwork
   and lock text). Teacher message/image and other credential-protected
   presentation are never read and are never copied into device-protected
   storage.
4. Lock intent stays active across the credential keyguard.
5. At `ACTION_USER_UNLOCKED`, the credential-aware runtime hydrates the active
   device-protected marker into the in-memory `SecureLockEnforcer`
   synchronously (`initializeSecureLockHandoff`) **before** it adopts a
   pre-unlock Accessibility connection or registers any surface callback that
   can reconcile. Surface reconciliation therefore always sees the locked
   revision and cannot execute the unlocked cleanup path. The runtime then
   adopts the same overlay instance, loads full persisted presentation and
   re-renders it in place, reconciles the same active revision and attaches
   normal blocking/system-lock enforcement before any Direct Boot-only
   presentation is replaced. Ordinary app UI is not intentionally exposed
   during the handoff; the pre-armed blocker is never intentionally removed or
   recreated between generic and full presentation, and two independent
   blockers are not intentionally shown. If the marker is missing or inactive,
   the enforcer is not hydrated with an unlocked revision, so a fresh
   enrollment still accepts its first lock at revision 0.

The pre-unlock path uses only the device-protected marker, Direct Boot-safe
Android system services, generic local presentation and the approved
Accessibility overlay. Before `UserManager.isUserUnlocked == true` it must not
initialize or depend on credential-protected `DeviceStore`, credential-protected
presentation, WorkManager, authenticated API calls or heartbeat execution. This
is unchanged: there is no `SecureLockService`, no additional foreground service
and no additional Android process.

Application initialization waits for user credential availability. On normal
boot/user unlock, the process runtime restores enforcement from the marker before
loading optional presentation. WorkManager initializes lazily after credentials
are available; it is not responsible for maintaining the local lock.

Successful local security-key verification can suppress only the current revision
without clearing authoritative lock intent. The boot marker records this separately
with a hashed enrollment binding; a new teacher revision enforces again.

Marker writes are monotonic across store instances. A newer unlocked marker wins
over stale credential data, preventing an interrupted unlock write from reviving
an old lock. Presentation and authentication tokens never enter device-protected
storage. Fresh installation without a marker retains rollout compatibility.

## Legacy timed-lock rollout: no automatic migration

This rollout is handled operationally. There is **no automatic database
migration**, no silent transformation of existing timed rows and no automatic
startup cleanup. Deployment requires the operator to confirm that no Android
device still carries legacy lock state, because the new Android semantics treat
any non-null `locked_until` as Secure Lock (until explicit teacher unlock).

**Mandatory production preflight — run before deploying this Secure Lock
version:**

```sql
SELECT id, student_id, locked_until, lock_revision
FROM devices
WHERE platform = 'android'
  AND locked_until IS NOT NULL;
```

The query **MUST return zero rows** before deployment. If it returns rows,
resolve them operationally (explicit teacher Unlock or equivalent manual
handling) before proceeding. iOS lock rows and iOS timed semantics are not
modified by this version.

## Protection, alerts and dashboard

`protection_health.accessibility` is `enabled`, `disabled`, `not_setup` or
`unknown`. The disclosure-presented marker controls when absence of enabled
access becomes explicitly `disabled`. Secure-settings observation and service
connection callbacks request a health check-in; nothing automatically enables
the service or interacts with Settings.

The Alerts v2 `accessibility_disabled` incident uses the existing confirmed
protection-removal policy: immediate Critical, Teacher Attention and durable
teacher push delivery, without schedule/mute suppression. Explicit restored
health resolves it immediately. Missing/stale/offline data cannot create or
resolve it. No other incident category is introduced. A disconnected-but-enabled
service can degrade lock health without inventing a disabled incident.

`protection_health.secure_lock` reports applied revision, active intent, Device
Admin, secure Android credential, Accessibility enabled/connected, each overlay's
active state, normal overlay availability, current keyguard state and system-lock
call success. Desired revision remains `device.lock_revision`. FCM delivery is
never proof of enforcement.

Android's remote-control panel offers Lock and Unlock with message/image inputs,
and no duration selector or duration field in its lock request. It derives:

| Display | Evidence |
| --- | --- |
| Securely locked | Current applied revision, active Accessibility blocker, Device Admin, secure credential, connected/enabled Accessibility, successful initial system-lock call |
| Lock pending | Device has not applied desired revision, including an offline Unlock |
| Locked · degraded | A blocker is active but fallback or a required security capability is missing; also a confirmed Device Admin/keyguard lock without an app-level blocker |
| Enforcement lost | Applied lock reports inactive enforcement, neither a blocker nor a confirmed system lock, or prior enforcement evidence is stale |
| Unlocked | Device reports the applied unlocked revision; a never-locked device also starts unlocked |

Freshness uses the existing five-minute protection-evidence window. “Enforcement
lost” for stale data means current enforcement cannot be confirmed, not proof
that local blocking stopped. The panel explains this evidence limitation.

## Play Console declaration

After uploading the AAB containing this service, manually complete the
AccessibilityService declaration in Play Console. This document does not claim
approval or submit anything to Play. Declare exactly:

| Question | Submission |
| --- | --- |
| Accessibility tool? | No |
| Reason | App functionality |
| Core functionality | Detect foreground app changes for school-configured app restrictions; display Secure Lock overlay while an authorized lock is active |
| Event | TYPE_WINDOW_STATE_CHANGED |
| Source information | AccessibilityEvent.packageName |
| Window/UI contents retrieved? | No |
| Gestures performed? | No |
| Key events filtered? | No |
| Screenshots? | No |
| Accessibility overlay? | Yes, only while Secure Lock is active |

The XML explicitly disables content retrieval, gestures and key filtering, and
declares `isAccessibilityTool=false`; it requests no additional Accessibility
flags. System locking uses Device Admin, not an Accessibility global action.

In the enrolled device's normal Status → Protection area, the Accessibility
repair action shows its own complete, scrollable disclosure, separate from the
privacy policy and other permission prompts. “Enable Accessibility” is the only
action that opens Android Accessibility Settings. “Not now” dismisses without
opening Settings, and the repair action can show the disclosure again. English
and Turkish texts and service descriptions are in the Android resources.

Update the Play declaration and Data Safety answers accurately: foreground
identification is processed locally, but blocked-app attempts already upload app
identifiers/metadata, timestamps and block reasons for enforcement/audit. Do not
claim that no app-activity data leaves the device or that the data is used for
advertising. Re-submit declarations if Accessibility usage changes later.

References: [Play AccessibilityService policy](https://support.google.com/googleplay/android-developer/answer/10964491),
[Android overlays](https://developer.android.com/reference/android/view/WindowManager.LayoutParams#TYPE_ACCESSIBILITY_OVERLAY),
[Device Admin locking](https://developer.android.com/reference/android/app/admin/DevicePolicyManager#lockNow()),
[Direct Boot](https://developer.android.com/privacy-and-security/direct-boot).

### Reviewer video

1. Open Vidi and navigate naturally to Accessibility setup in Status/Protection.
2. Show the **complete** disclosure, scrolling to include all paragraphs.
3. Tap **Not now**; show that Settings did not open.
4. Trigger the disclosure again and tap **Enable Accessibility**.
5. Enable Vidi manually in Android Accessibility Settings and return to Vidi.
6. Open a configured blocked app; show immediate event-driven blocking.
7. Demonstrate teacher Secure Lock and Android locking automatically without a tap.
8. Authenticate with the Android PIN while the server lock remains active; show
   the pre-armed Accessibility blocker remaining active without automatic relocking.
9. Demonstrate teacher Unlock and normal use after authenticated reconciliation.

## Real-device acceptance (not yet executed)

- [ ] A. Enroll Android; enable Accessibility; open an ordinary app; teacher Lock
  automatically enters Android's real lock screen without touching the tablet
  or tapping its notification.
- [ ] B. With Secure Lock active, enter the Android PIN. Ordinary apps remain
  unusable, the blocker is already present, and Device Admin relocks as appropriate.
- [ ] C. Teacher Unlock removes the overlay only after a newer authenticated
  revision is applied; normal use resumes.
- [ ] D. Apply Lock, disconnect all networking, attempt use and change the local
  clock. Local lock remains. Teacher Unlock while offline remains pending until
  connectivity returns and the newer revision is authenticated.
- [ ] E. Disable Accessibility: explicit disabled health produces Critical
  Teacher Attention and push. Teacher Lock still uses application overlay plus
  Device Admin. Restoring Accessibility resolves the incident and restores the
  primary Secure Lock surface without simultaneous blockers.
- [ ] F. With Accessibility enabled, revoke Draw Over Other Apps. Secure Lock
  uses its Accessibility overlay; ordinary app blocking reports missing normal
  overlay permission. Revoke both surfaces separately to verify degraded health
  and attempted Device Admin locking; repeat without Device Admin/secure PIN.
- [ ] G. Lock and reboot. Locked boot preserves revision/active marker. After
  credentials become available, enforcement resumes until teacher Unlock. Reboot
  after Unlock must not revive an old lock.
- [ ] H. Configure a blocked app and open it with Accessibility enabled. Confirm
  blocking occurs from the window event before the 500 ms poll and logs once.
  An allowed app stays usable; repeat with Accessibility off to verify UsageStats.
- [ ] I. **Direct Boot (Secure Lock, Accessibility enabled):** with Secure Lock
  active, reboot, do not unlock, confirm the device-protected marker is preserved
  and the Direct Boot blocker is pre-armed, then enter the device PIN and confirm
  ordinary app UI is not intentionally exposed before Vidi enforcement takes
  over. Confirm the credential-aware runtime reconciles the same revision without
  a visible gap, then Teacher Unlock releases it.
- [ ] J. **Direct Boot (Accessibility disabled, Draw Over Other Apps available):**
  repeat I with Accessibility off and confirm the `TYPE_APPLICATION_OVERLAY`
  pre-arm where Android permits it and normal takeover after unlock.
- [ ] K. **Authoritative unenrollment:** with Secure Lock active, remove/unenroll
  the device from the teacher dashboard, let the tablet reconnect and receive the
  authoritative 404. Confirm Secure Lock is released, the marker/revision are
  cleared and the Vidi enrollment identity is removed. Re-enroll the same tablet
  and confirm the old Secure Lock/revision does not return (including a new
  revision 0/1 lock). Verify an offline removal only clears after reconnection.
- [ ] L. **Polling:** through logs/profiling, confirm an idle unenrolled Vidi
  process is not querying UsageStats every 500 ms, and that the loop starts only
  with VPN monitoring, or with an active app-block policy while Accessibility is
  disconnected.
- [ ] Repeat notification taps and VPN/process restarts; no duplicate Secure Lock
  windows or duplicate system-lock calls from the notification.
- [ ] Verify complete English/Turkish disclosure, refusal/retry, message/image,
  teacher pending/degraded states, and unchanged iOS duration controls.

Record model, Android version, build SHA, enabled capabilities and observed
results. Keep LockActivity until a later change establishes practical parity on
real devices. This PR does not perform a production Play rollout.
