# Temporary Android app access

Students can request access from the existing blocked-app overlay. Requests use
four reasons, an optional 280-character message, and 10 minutes, 30 minutes, one
hour, or the end of the school day. Teachers handle them under **Blocks > Access
Requests**, or open a specific request from Teacher Attention or its push.

## Authority and policy precedence

`app_access_requests` and `app_access_grants` are separate PostgreSQL tables.
Creating, approving, denying, expiring, or revoking access never changes an
`app_block_rules` row. The additive Core migration is
`android_app_access_20260910`, applied by the existing transactional migration
ledger before Core starts serving requests.

The existing per-rule precedence is unchanged: device overrides student, which
overrides teacher; `inherit` falls through and `disabled` disables that rule at
the selected scope. Temporary access applies only after that normal app decision
would block. A configured applicable rule with
`config.allow_access_requests=false` at **any** scope vetoes temporary access for
that package, including when another scope has a more specific rule. The app
policy editor exposes this setting. App rules owned by a developer are treated
as non-overridable even if their config says otherwise. Remote device locks, DNS
policies, protected system packages, and the existing developer bypass retain
their separate behavior.

The backend derives student and device from the signed `X-Device-ID` token and
current enrollment. Students cannot submit an alternative student or device ID.
Every grant binds request, student, device, package, grant ID and expiry; the
database enforces the composite request binding. Teacher authorization uses the
student's current `users.created_by` relationship, including developer accounts
acting in the teacher UI. This schema has one responsible teacher per student.
Grant use also requires the original responsible teacher to remain responsible
and the approving account to remain active.

## Lifecycle and concurrency

Requests expire after 30 minutes. A partial unique index and a device transaction
lock prevent concurrent duplicate pending requests. Repeated submissions return
the existing pending request; submissions during an active grant return its
approved request instead of creating overlapping grants. New requests have a
10-second device-wide cooldown and a five-minute cooldown after denial for the
same device, student and package.

Approve, deny and revoke use the same device lock. The first valid request
resolution wins; later actions return current state. Approval after expiry
cannot create a grant. If policy no longer permits requests, approval cancels
the pending request instead. End of day uses midnight in `SCHOOL_TIMEZONE`, with
calendar arithmetic across daylight-saving transitions.

Request creation, audit, Teacher Attention, and the teacher push outbox entry
commit together. A rollback cannot leave a notification for a nonexistent
request. Approval, denial, cancellation and expiry resolve the Attention item.
Audit actions `app_access.requested`, `approved`, `denied`, `cancelled`, `expired`,
`revoked`, and `grant_expired` reference the request ID. That record provides the
student/device/package context without copying student messages into audit logs.

The existing incident worker records automatic expiry once per lifecycle.
Authorization compares the server deadline directly, independently of worker
timing. Expiry audit and Attention cleanup can lag by the worker's one-minute
interval; teacher request reads also reconcile expiry.

## Push and student decisions

New requests use the existing `incident_deliveries` outbox and per-token delivery
receipts. Only the responsible teacher's active registrations are selected, and
ownership is checked again before delivery. The push includes student/app,
duration, optional message, and a validated link to the specific request. English
and Turkish teacher locales are supported. These are important action pushes
with high urgency and a stable collapse tag, separate from routine telemetry.
Dispatch is triggered after creation; the existing worker retries provider
failures. As with the existing outbox, provider acceptance followed by a process
crash can redeliver; the stable notification tag limits duplicate presentation.

Decisions send an FCM check-in nudge through the existing Android infrastructure.
Android fetches the authenticated response before presenting approval or denial.
The last 50 decisions from the previous day are also included in regular
heartbeats, allowing recovery from a lost nudge. No resolver identity, teacher
name, incident ID or student message is included in that student projection.
Android keeps a bounded 200-entry notification receipt list to suppress repeats.

## Online enforcement and restart

Android checks the authenticated access-state endpoint during the existing
500 ms foreground evaluation loop when an otherwise blocked app permits
requests. Each check has a 750 ms network budget. Responses are accepted only for
the current enrollment and exact package, with a nonempty student/grant binding,
and for less than one second after the request began. Server expiry is advanced
using elapsed realtime; the full request round trip is subtracted from the
remaining lifetime. Device wall time never extends a grant.

There is no persisted authorization or offline grant cache. A network error,
timeout, malformed response or unavailable grant restores the ordinary block.
The durable server grant survives reboot, but Android must reconnect and validate
it before resuming access. Revocation is seen on the next online evaluation;
normal polling plus a failed network check can take about 1.25 seconds, in
addition to Android scheduling delays. This is not a claim of instantaneous
remote revocation on an offline device. Vidi's existing Usage Access, overlay,
VPN lifecycle, and unmanaged-device limitations still apply.

## API

All responses use the existing `{ "data": ... }` envelope.

| Endpoint | Authentication | Behavior |
| --- | --- | --- |
| `POST /api/mdm/app-access` | Signed device token | Submit `package_name`, `reason`, `student_message`, `requested_duration`; return existing pending/active request on repetition |
| `GET /api/mdm/app-access?package=...` | Signed device token | Fresh eligibility, student-safe latest request, bound grant and server time; `Cache-Control: no-store` |
| `GET /api/teacher/access-requests` | Teacher JWT | Pending, active and recent requests for responsible students; 200 per page via `offset`, prioritizing actionable items |
| `GET /api/teacher/access-requests?request=UUID` | Teacher JWT | Current state of a specific request, including older notification targets |
| `POST /api/teacher/access-requests/UUID` | Teacher JWT | `action=approve|deny|revoke`; approval also supplies `requested_duration=10m|30m|1h|day` |

Both production proxy listeners and the development proxy route the device
endpoint to Core; teacher route ownership includes `access-requests`.

## Verification

Run Core unit/integration tests with `VIDI_TEST_POSTGRES_URL` pointing to an
isolated PostgreSQL database, then `go test -tags integration ./...` and
`golangci-lint run`. Run `npm run build` in Dashboard, and
`gradlew :app:testDebugUnitTest :app:lintDebug :app:assembleDebug` in Android.
Proxy contracts are covered by Admin's Day 2 and deployment-security tests.

The new tests exercise transactional deduplication, recipient scoping, delivery
receipts, approve/deny races, rollback, cooldown, grant and request expiry,
revocation, device/package binding, developer/non-overridable policies, ownership
changes, DST boundaries, frontend stale decisions, and Android monotonic expiry
and fail-closed behavior.

Before production acceptance, test real FCM delivery and overlay interaction on
an enrolled Android device: approve while blocked, revoke while foreground,
disconnect networking, restart before and after expiry, and verify denied and
non-overridable cases. Automated tests and a debug build do not replace those
physical-device checks. Notification permission and provider availability can
prevent visible delivery; the backend state remains authoritative.
