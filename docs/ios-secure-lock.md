# Persistent iOS Secure Lock

While Vidi's desired iOS Secure Lock remains active, Vidi repeatedly reasserts
Apple's native `DeviceLock` command. This does **not** provide supervised Managed
Lost Mode or an absolute, non-bypassable lock on unsupervised iOS. A student who
knows the passcode may have a small interval after unlocking before the next
command is processed. The normal successful-ACK reassertion delay is approximately
five seconds, plus MDM delivery time.

Supervision requirements and the teacher workflow are unchanged. There is no iOS
application, unlock detection, Relay/DNS dependency, Family Controls, Single App
Mode, or Managed Lost Mode involved.

## Desired state and durable command lifecycle

Teacher Lock still updates `devices.locked_until`, message/image fields, and
increments `lock_revision`. Duration semantics are unchanged, including the
existing far-future value when no positive iOS duration is supplied. The desired
state, `device_operations` revision/enrollment identity, and initial
`mdm_commands` child commit together before immediate delivery is attempted.

The existing MDM command ledger also stores the repetition schedule, using the
database clock for command ordering, ACK delay and expiry:

1. A pending command owns the active revision. Reconciliation recovers that same
   UUID after a crash or uncertain transport; it does not allocate future work.
2. An authenticated device `Acknowledged` result completes that command. APNs
   acceptance, enqueue acceptance, and `NotNow` do not complete enforcement.
3. At least five seconds after the persisted terminal ACK timestamp, the lock
   reconciler can prepare one new command with a fresh `CommandUUID` for the same
   still-active revision. Duplicate/late reports cannot change the timestamp or
   revive a completed command.
4. Each fresh command waits for its own terminal result before another is made.
   Device-reported terminal errors permit a new command after five minutes.

`StartProfileIntegrityRefresh` starts the lock reconciliation owner alongside
the existing inventory/profile worker. Locks have a one-second fleet scan,
including a startup pass and a bounded number of concurrent device attempts:
a quarter of Core's database pool (`CORE_DB_MAX_CONNS`, default 12, so three
workers), capped at eight. Each attempt can hold a pooled connection across
NanoMDM enqueue/APNs, and each final handoff holds another, so the bound keeps
reassertion from starving API requests. Raise `CORE_DB_MAX_CONNS` for large
concurrently locked fleets; inventory/profile timing remains unchanged. There is
no per-lock timer or dashboard polling dependency. The successful target is
roughly five to six seconds from the server recording an ACK to re-enqueue,
subject to worker/transport load. A lost webhook is recovered from NanoMDM's
durable result view on the existing command's next retry.

## Revision and delivery fencing

Preparation locks the device row and re-reads desired state. Competing workers
cannot prepare two relevant commands. Transport uses a durable 30-second claim,
rechecks revision, expiry, enrollment ID/generation, enrolled timestamp, active
student/ownership and removal state, then holds device/student row locks through
enqueue or APNs retry. Before transport, obsolete lock UUIDs are cancelled so
their offline backoff cannot delay a replacement at the NanoMDM queue head.
Ownership transfer protection remains in use.

NanoMDM additionally authorizes **every DeviceLock at the final HTTP response
write**, after its service/webhook chain. The private, Basic-authenticated
`/api/mdm/secure-lock/delivery` endpoint checks the exact UUID, current revision,
unexpired intent, eligibility, enrollment and unresolved command state. Core
holds device, student and command row locks while NanoMDM keeps the authorization
response open. The permit is a duration (`valid_for_ms`, at most eight seconds and
never beyond `locked_until`) measured on the database clock. NanoMDM anchors it
to its own monotonic clock at the moment it asked, so wall-clock skew between
hosts cannot extend or prematurely void it. NanoMDM writes and flushes the small
native command response with a one-second write deadline and a one-second expiry
margin, then closes the permit. Unlock/replacement cannot commit between
authorization and this handoff. Unavailable authorization fails closed.

A stale queue head gets an empty MDM response and is cancelled through the narrow
`vidi_cancel_lock_command` capability; its Core row ends as `lock_intent_ended`.
If that cancellation cannot be applied, Core answers 503 and NanoMDM fails the
check-in visibly instead of silently leaving a stale head that would block every
later command for the device. Background reconciliation also retires
stale pending work. A delayed APNs wakeup never grants permission to deliver a
stale command. Commands already handed to the device transport cannot be
recalled from the network or iPad.

Teacher Unlock clears desired state and advances the revision. It sends no fake
iOS unlock command and does not dismiss Apple's lock screen; the student can
unlock normally with the existing passcode. Expiry stops reassertion without a
teacher connection. Neither stale results nor restart recovery alter intent.
Changing enrollment invalidates the old revision's operation identity rather
than silently adopting its lock in a new enrollment.

The internal iOS `/internal/device/{id}/lock` endpoint now acts as a nudge for
existing desired state, like Android's existing nudge. With no active desired
lock it returns success without creating an unrevisioned one-shot command. Core
no longer has any direct iOS DeviceLock enqueue path. The `ios_secure_lock`
migration and background reconciliation retire any unrevisioned DeviceLock rows
left by the previous one-shot endpoint in both stores.

Retiring a command because its lock ended (unlock, expiry, replacement,
unenrollment) records `lock_intent_ended`. That is a cancellation, not an MDM
pipeline failure: it is excluded from `mdm_pipeline_failure` incident evidence,
so routine class unlocks do not open fleet incidents. Device-reported DeviceLock
errors remain incident evidence.

## Failure recovery and bounded storage

Uncertain/rejected enqueue, APNs failures, offline devices and `NotNow` retain
the same unresolved command. Retry spacing grows from 30 seconds to one, two,
four and five minutes, capped at five minutes, without a lifetime retry budget.
An existing NanoMDM queue entry is pushed again at that spacing rather than
re-enqueued as a new command. Restart recovers the claim after its bounded lease
and reads the same durable desired state and ledger. Recovery never overrides
unlock, expiry or enrollment/revision changes.

Core and NanoMDM each retain a 16-result diagnostic window plus the latest
command during active repetition, along with unresolved work. Core additionally
keeps one evidence command (the first acknowledgement, otherwise the newest
result) for every lock revision whose operation is still retained, so earlier
lock operations keep their delivery proof after later locks repeat. DeviceLock terminal
results remain recoverable even if NanoMDM's `delete=1` storage option is
enabled. Successful repetitions therefore have bounded history in both stores; an offline command does not create any
additional rows. Cancelled stale queue entries/results are removed. Other MDM
command retention is unaffected.

Repeated commands remain children of the original teacher lock operation. The
public operation projection returns one aggregate lock child, preferring the
first successful ACK of the revision when present, without exposing UUIDs or
repetition history. Because that child is stable, later repetitions do not bump
the operation version or emit `vidi_device_operation` notifications; dashboards
are notified only until the first acknowledgement.
An ACK is OS acknowledgement evidence, not verification of an unbypassable lock.

## APNs volume

Each reassertion enqueues a command and sends one MDM APNs push, roughly one push
every five to six seconds per locked, responsive iPad (about 500 over a
45-minute lock). Apple may coalesce or throttle frequent pushes to the same
device, which would lengthen the effective interval rather than break
enforcement: the unresolved command keeps its UUID and retries at bounded
backoff. Measure the real cadence on physical iPads before relying on the
five-second figure, and watch APNs error rates during rollout.

## Deployment and validation

Deploy Core, the patched pinned NanoMDM image, and `mdm-init` together. The latter
installs `secure-lock-storage.sql` and grants the existing Core NanoMDM reader
only the narrow DeviceLock cancellation function. No new application table or
independent scheduler database is required. Drain old NanoMDM instances before
enabling the new Core worker; old instances lack final delivery fencing. The new
NanoMDM image fails closed if its Core delivery endpoint is unavailable, including
during a mismatched rollback. Keep the authorization connection internal and
unbuffered, as in the direct Compose `http://core:8002` route.

The production migration-chain probe in
`services/admin/tests/test_device_operations_migrated.py` runs ACK timing, UUID,
single-outstanding, bounded-history, cancellation, expiry, replacement,
enrollment/eligibility, stale-result, network/offline, competing-worker and real
process-exit recovery tests. It also retains existing Android, inventory,
profile/Relay and teacher-operation coverage. `scripts/tests/app-remediation-nanomdm.sh`
tests the final HTTP guard against the exact pinned NanoMDM source alongside the
existing profile/remediation adapter tests.
