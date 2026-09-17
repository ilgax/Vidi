# Android Accessibility and Secure Lock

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

## Surface selection and enforcement

Connected Accessibility is the preferred window context, using
`WindowManager.LayoutParams.TYPE_ACCESSIBILITY_OVERLAY`. Otherwise use
`TYPE_APPLICATION_OVERLAY` with the existing Draw Over Other Apps permission.
If the connected service cannot attach, the normal overlay is a degraded
fallback. Removal is synchronous before replacement; two Secure Lock surfaces
are never intentionally rendered together.

Every accepted window event reconciles the local blocker. An observed keyguard
locked-to-unlocked transition triggers system relocking locally. Duplicate
events are debounced using elapsed realtime; sleeping devices are not repeatedly
locked for unrelated polling. Screen/user lifecycle events and the existing
foreground poll also reconcile local state. None of these paths waits for a
network response. Notification remains a status/tappable LockActivity fallback,
without automatic full-screen Activity launch. LockActivity and screen pinning
remain in the repository pending separate real-device parity validation.

## Boot recovery

The existing boot receiver now handles locked boot. At that stage it reads only
the minimal device-protected marker and never clears it or accesses credentials.
Application initialization waits for user credential availability. On normal
boot/user unlock, the process runtime restores enforcement from the marker before
loading optional presentation. WorkManager initializes lazily after credentials
are available; it is not responsible for maintaining the local lock.

Marker writes are monotonic across store instances. A newer unlocked marker wins
over stale credential data, preventing an interrupted unlock write from reviving
an old lock. Presentation and authentication tokens never enter device-protected
storage. Fresh installation without a marker retains rollout compatibility.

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
| Securely locked | Current applied revision, active Accessibility blocker, Device Admin, secure credential, connected/enabled Accessibility, successful system-lock call and locked keyguard |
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
   the pre-armed Secure Lock blocker and local relocking.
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
- [ ] Repeat notification taps and VPN/process restarts; no duplicate Secure Lock
  windows or duplicate system-lock calls from the notification.
- [ ] Verify complete English/Turkish disclosure, refusal/retry, message/image,
  teacher pending/degraded states, and unchanged iOS duration controls.

Record model, Android version, build SHA, enabled capabilities and observed
results. Keep LockActivity until a later change establishes practical parity on
real devices. This PR does not perform a production Play rollout.
