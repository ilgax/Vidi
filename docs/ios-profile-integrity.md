# iOS profile integrity

Vidi observes ordinary unsupervised iOS/iPadOS Device Enrollment. There is no
native app, supervision, ADE or ASM prerequisite. The existing desired-profile
registry now has two ownership kinds:

- **bootstrap**: Enrollment + DNS, installed manually during enrollment. This
  is observation-only. Vidi never installs/replaces its MDM payload through MDM.
- **managed**: currently Network Relay. Relay desired-state reconciliation owns
  Relay install/replace/remove through the encrypted dedicated identity and
  command deduplication; it does not depend on this feature's rollout. There is
  no arbitrary-profile or arbitrary-command teacher API.

## Evidence and scope

A valid acknowledged full ProfileList, correlated to a tracked command in the
active enrollment generation, is the sole positive profile-integrity authority.
Acceptance, inventory updates, integrity transitions and Alerts v2 observations
share one transaction. Duplicate reports do not refresh timestamps. Late reports
from an older generation or older inventory request cannot supersede current
inventory. Existing pre-migration commands have no provable epoch and are ignored
for integrity; the next scheduled/teacher refresh supplies authority.

The current Apple schema was checked before implementation:

- [ProfileList response](https://developer.apple.com/documentation/devicemanagement/profilelistresponse/profilelistitem)
- [Apple's authoritative ProfileList YAML](https://github.com/apple/device-management/blob/release/mdm/commands/profile.list.yaml)

The full command uses the default `ManagedOnly=false`. Apple documents top-level
identifier/UUID, optional version, inner type/identifier/version and signer
certificates. **Inner UUID is introduced in iOS 17**. `PayloadContent` may be
unavailable, including encrypted profiles. Vidi only projects allowlisted manifest
metadata and SHA-256 of the first signing certificate, which Apple identifies as
the signer. It does not retain returned signer certificate bodies.

Missing schema dimensions are unverified, never evidence of a change. Absent
inner metadata makes bootstrap integrity unknown. Missing inner UUIDs on older
systems and unavailable signer history remain explicitly unverified; matching
available payload metadata can still establish manifest presence. A contradictory
known field or an expected payload absent from a complete inner manifest is drift.
Ambiguous multiple enrollment-profile candidates are unknown. A full authoritative
inventory with no expected enrollment-profile candidate establishes bootstrap drift.

This is **manifest comparison**, not cryptographic verification of the installed
profile. It cannot verify the actual DNS URL, DNS credential, private key, or other
configuration values not exposed by ProfileList. DNS telemetry remains the
activity/health authority; Relay telemetry remains its transport-health authority.
No student intent is inferred.

The enrollment generator supplies the expected safe manifest at profile download,
including the actual CMS signer fingerprint. The first manifest is frozen on the
enrollment token, then copied into the generation expectation when the device is
created. A changed manifest or signer on a download retry requires a new token. Expectations
store no profile bodies, private material, or URL credentials.

Existing enrollments backfill deterministic top-level and payload UUIDs/types by
calling the same generator with no private material. Historical domain identifiers
and signer are left unverified because today's configuration does not prove their
historical values. Observed contradictory metadata is never adopted as a baseline.

## Freshness and refresh

No recent evidence means **unknown**, including offline, powered off, APNs failure,
NotNow and stale inventory. Historical drift is retained and is not resolved as
healthy merely because evidence ages out.

The periodic scanner considers at most 100 active enrollments per minute. It uses
the existing command ledger with deterministic 25–35 minute per-device cadence
(roughly 30 minutes) and checks cadence again under the command deduplication lock.
A failed enqueue consumes its cadence slot. Queued/pending/NotNow ProfileList
commands prevent another equivalent command. Fleet scan lag can extend the cadence
in very large fleets. Evidence is fresh for 45 minutes, providing headroom over the
refresh interval without continually toggling healthy devices to unknown.
Teacher refresh uses the same persisted result path and pending-command deduplication;
it can bypass the periodic cadence. Relay's background refresh uses the bounded
cadence; a repair acknowledgement requests an immediate recheck. A ProfileList
prepared before repair acknowledgement cannot prove post-repair recovery.

## Repair rollout

`system_settings.ios_profile_repair` is `enabled` or `disabled`, default **disabled**.
Per-device `ios_profile_repair_devices.runtime_override` is `inherit`, `enabled`,
or `disabled`; an explicit override wins. Observation, classification, Blackbox,
and incident detection continue with rollout disabled.

Real, non-impersonated developers can change these controls in Device Detail.
Enabling globally or explicitly enabling a device requires a dashboard confirmation.
Disable/inherit does not. The UI reloads backend-confirmed values after saving.
Teachers cannot mutate rollout.

A teacher's **Repair now** action accepts no profile bytes or identifier. It uses
the trusted managed entry, checks ownership, active generation, fresh positive
missing/outdated evidence and this feature's effective rollout, and shares Relay's
locked outbox. Bootstrap and unknown/stale states are ineligible. Pending commands
are deduplicated. One failed attempt cannot loop on the same observation; another
fresh observation is required. NanoMDM rechecks the active device/generation,
desired Relay revision and Relay delivery infrastructure immediately before
handing off an install; the Profile Repair rollout is not part of that handoff
decision. Switching this feature off prevents manual repair requests and cannot
retract a command already received by Apple, but does **not** stop automatic
Relay desired-state convergence.

Relay lifecycle itself is independent: when effective Relay runtime is enabled
and authoritative inventory says the managed profile is missing/outdated, Relay's
reconciler installs or replaces it automatically, with or without Profile Repair.

InstallProfile acknowledgement records delivery progress, never healthy integrity.
Only a subsequent fresh matching ProfileList resolves the episode. Profile presence
does not establish DNS or Relay transport health.

Conservative removal policy: the new repair layer restores managed presence through
Relay installs. Existing Relay desired-disabled removal remains its trusted lifecycle
reconciliation behavior, independent of the restore rollout. It cannot remove or
replace bootstrap. Desired-disabled plus positively absent is `intentionally_absent`.

## Alerts and Blackbox

- Managed missing/outdated: durable drift transition immediately, silent repair
  when enabled, no immediate Attention or push. Warning requires a **new** positive
  report at least 10 minutes after first drift; Attention requires a **new** positive
  report at least one hour after first drift. Periodic cadence may make escalation
  later than these minimum thresholds. No teacher push for ordinary managed drift.
- Stale/offline periods cannot increase severity or prove recovery. New authoritative
  evidence resumes evaluation of the durable episode.
- Bootstrap contradiction: immediate Attention and one queued teacher push per
  durable episode. Wording is “Vidi enrollment profile changed” / “Profile integrity
  issue”; manual review or re-enrollment may be required. No automatic repair and
  no Critical solely for manifest drift.
- Confirmed CheckOut keeps the existing `mdm_removed` Critical path. Removed devices
  cannot accept integrity evidence; existing integrity incidents close on removal,
  and queued bootstrap push delivery is discarded when removal is established.

Blackbox records drift/bootstrap change, repair requested, command acknowledged,
repair failed, verified repair and recovery transitions. Repeated worker passes do
not generate events. Metadata contains identifiers, ownership, generation, command
UUID and state only, never payload bodies, credentials or signer certificates.

## First-device canary and physical acceptance

**Not run on a physical iPad as part of this PR.** Synthetic schema fixtures and
PostgreSQL tests cannot prove what an Apple device actually reports.

Keep global repair disabled. Select one owned enrolled unsupervised iPad, refresh
status, inspect the safe metadata, and enable only its device override after
review. Ensure the Relay issuing CA and storage keyring infrastructure are
mounted; Relay convergence does not wait for this feature's rollout. After each
install ACK, require a later matching ProfileList. Disable the device override to
stop subsequent Relay installs and trigger removal. Keep a separate re-enrollment
path available for bootstrap investigations; never try to reinstall bootstrap
through MDM.

| Physical test | Acceptance evidence |
| --- | --- |
| Supported OS versions | Record actual top-level ProfileList fields and versions |
| Inner manifests | Confirm PayloadContent visibility and UUID availability, including pre-iOS 17 where supported |
| Signer metadata | Confirm certificate ordering/availability; compare only SHA-256 fingerprints |
| Bootstrap representation | Expected UUIDs/types match; unknown dimensions stay unverified |
| Remove Relay | Fresh absence, one trusted reinstall when enabled, later verified recovery |
| Outdated Relay | New desired revision replaces through existing identity-gated reconciler |
| Global/device kill switch | Enabled/inherit/disabled combinations; pending install blocked after disabling |
| Teacher Repair now | Owner only, fresh drift only, no duplicate install under repeated requests |
| Offline and NotNow | No new drift evidence, no escalation solely with elapsed time, bounded refresh |
| Bootstrap change | Neutral Attention, single push, no repair command |
| Bootstrap removal / CheckOut | Existing MDM-removal Critical path; no duplicate queued bootstrap push |
| DNS / Relay health | Manifest presence never changes transport/activity health to healthy |
