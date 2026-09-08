# Alerts v2 integration audit

Baseline: origin/master `fda88c9` (2026-09-08). This map was made before implementation by searching all Core, Admin, dashboard, Android and iOS sources.

| Path | Existing behavior | Integration boundary |
| --- | --- | --- |
| Core `scoring.go` | IP intelligence plus DNS silence and prior-row scores create alerts; resolves VPN/silence; sole visible teacher FCM sender | Replace detection entry point with structured observations; never use score for incident severity or delivery |
| `device_state.go`, `monitor/monitor.go` | Management absence, minute scans, silent device pokes | Reuse contact evidence, keep device-status calculation independent from incident timing |
| `protection_health.go`, `checkin.go` | Persists Android permission/VPN/DNS health; one generic degraded row; recovery updates DNS grace | Preserve health persistence and DNS recovery grace; emit separate reliable conditions |
| `device_removal.go`, `mdm.go` | Explicit MDM CheckOut or authorized teacher unenroll; resolves operational rows | Positive removal signal, never inferred from timeout |
| `teacher_enroll.go` | Reactivates same-owner removed devices and resolves removal alerts | Real enrollment restoration resolves incident |
| `user_switch.go` | Deduplicated client intervals, overflow count, summary broadcast, legacy alert on new switch | Preserve interval ledger, use observed foreground/background state |
| Admin `teacher_students.py` | Student deactivation removes devices, expires enrollment tokens, inserts/remediates legacy removal rows | Database cutover fence prevents legacy writes; current removed state is reconciled by Core |
| `teacher_alerts.go` and teacher device/student detail serializers | Legacy list, acknowledgement and arbitrary manual resolution | Read-only legacy history; new incident APIs have no arbitrary resolution mutation |
| `repair_jobs.go`, `mdm_acknowledge.go`, `mdm_enqueue.go` | Repair state machine, command acknowledgements/retries, expiry | Record actual repair transitions; do not invent successful recovery |
| Android `VpnLifecycleController`, `VpnRecoveryWorker`, `DnsCircuitBreaker`, `DnsFailOpenController` | Local VPN restart and DNS fallback/reprobe | Existing health reports prove offline/degraded and restored states, but do not report individual restart attempts |
| Android `ProtectionHealthCollector` | Device Admin, Usage/Notification/Overlay access, VPN process state, Private DNS mode | VPN inactive does not prove revoked VPN consent; Private DNS hostname alone does not prove bypass |
| Android mandatory-update coordinator and Core update-policy | Play update enforcement and minimum version policy | Preserve enforcement; only report overdue when installed-version telemetry is available |
| iOS native app/APNs + MDM | APNs nudges, policy acknowledgements, ProfileList inventory | Communication delay is not removal; native push is a device command, not a dev alert |
| `scoring.go` schedule helpers / Admin Monitoring Schedules | Per-student timezone and overnight windows, no schedule means monitored | Reuse scheduleActiveAt/isStudentInActiveHours; no second schedule system |
| dashboard Alerts/Home/StudentDetail/DeviceDetail and WS store | Legacy alert events, score badges, manual resolve; user-switch detail fetches | New Attention/Activity and System Alerts, per-user acknowledgement, scoped realtime refresh |
| FCM `SendPushWithData`, Admin auth token registration, dashboard service worker | User-owned browser tokens; foreground recipient check; background visible notification | Persist incident deliveries, recheck current token ownership, provide incident link |

Unsupported positive detectors must remain explicit: uninstall/disable intent, reset intent, VPN consent revocation, trusted-clock enforcement failure, unexpected identity/certificate mismatch without validated evidence, and individual Android recovery attempts. Existing Sentry/logging is not automatically converted to incidents: diagnostics can contain secrets and absence of a successful probe alone is not evidence of current user impact.


## PR #33 correction audit

- Production template compilation exposed newline-separated handler expressions in both the main view and legacy-history pagination. Named script handlers now preserve filter/page behavior; compiler regressions cover every new alert component.
- Saved `warning_attention=true` previously replaced the policy decision. It now permits only already-eligible warnings, including recurrence admission, and never bypasses timing or required-impact evidence. Unset frontend settings remain unset across unrelated edits.
- The v2 guard was on user-switch dropped-count persistence rather than legacy alert insertion. Accounting remains atomic/idempotent and the known legacy writer is now explicitly gated. PostgreSQL timestamp precision is normalized so identical high-precision interval replays remain idempotent.
- Current-state projection did not cover completed-first uploads. Source transactions now enqueue bounded, idempotent interval-history projection. Concurrent source/projector transactions use the same device-first lock ordering; old history cannot overwrite newer active state. No legacy alert or teacher push is emitted.
- Every send error previously became an endless provider failure. SDK v3.13.0 helpers and token-specific response evidence now separate permanent registrations from transient, configuration and payload failures. Conditional token retirement matches owner and row version. Additive terminal outcomes preserve receipts and distinguish delivered, undeliverable and no recipient; generic old failures are reclassified on retry.

## Profile-only iOS app compliance integration

The merged v2 engine is reused directly by `ios_compliance_source.go`. Core
persists final command correlation and accepted results before dispatch/webhook
completion, then applies source and incident transitions transactionally.
`ios_compliance_worker.go` owns bounded replica-safe scheduling and policy
reconciliation; `ios_compliance_dispatch.go` reuses NanoMDM and its restricted
result reader. `incident_system.go` incorporates stable-purpose technical
failures. The teacher API and dashboard use a typed app projection and the
existing `incident_updated` refetch protocol. No legacy writes, direct FCM, or
second alert framework is introduced. See [the rollout and acceptance
checklist](ios-app-compliance.md).
