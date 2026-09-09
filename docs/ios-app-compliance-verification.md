# iOS app compliance verification

Review corrections validated on 2026-09-09 on
`agent/ios-mdm-app-compliance-20260908`, continuing reviewed revision
`1dc3719e56203c867fabbb086a59dbfe68826fd2` in PR #34. The branch was fetched
before editing. Tests used Windows, Go 1.26.3,
golangci-lint 2.12.2, Ruff 0.16.0 and disposable PostgreSQL 16.4 on loopback.
No production database or student device received test traffic.

## Implementation and configuration

Profile-only Device Enrollment uses a separate filtered MDM command purpose,
encrypted persistent per-enrollment seeds, database claims, durable correlated
responses and ordered per-app evidence. The existing Alerts v2 engine owns
Warning/Attention episodes, immediate scoped absence resolution, policy/end
reasons, mutes, schedules and safe teacher presentation. Teacher push remains
disabled. Full inventory, native historical storage, Android and DNS retain
their separate behavior.

Deployment requires Admin migration `d2e3f4a5b6c7`, Core ledger migrations
`ios_app_compliance_20260908` and `ios_compliance_observation_time_20260909`,
the upgraded NanoMDM `vidi_app_compliance_queue` reader view/clock marker,
an explicitly UTC NanoMDM writer, and separately stored `IOS_COMPLIANCE_KEYS` /
`IOS_COMPLIANCE_ACTIVE_KEY`. Existing `WS_ALLOWED_ORIGINS` also protects the
confirmed developer secret action. Missing key material fails startup.
See [architecture and rollout](ios-app-compliance.md) for key retention and
rollback instructions.

The correction adds trusted observation time separately from Core acceptance
and projection; a fifteen-minute freshness bound; distinct oldest/newest due
obligation timestamps; and one coalesced fresh check for aged/unknown evidence.
Both webhook and recovery paths use the canonical NanoMDM result. The new Core
migration is additive and leaves unknown legacy source times NULL.

Shared MDM roots now deduplicate devices and OR impact across failed purposes
in one transaction, including lifecycle, delivery and post-commit broadcasts.
Initial enqueue and nudge paths consume explicit APNs push errors while keeping
the queued UUID; successful nudging is not a completed check.

## Commands and results

From `services/core`:

```sh
go test ./...
go vet ./...
golangci-lint run --timeout=3m
```

All passed; the CI-pinned linter reported zero issues.

With `VIDI_TEST_POSTGRES_URL` pointing exclusively at disposable PostgreSQL:

```sh
go test -tags=integration ./internal/api -run '^Test(DNSLogPostgresActivityPersistence|EnrollPostgresHistoryPreserved|IncidentsPostgres.*)$' -count=1
go test -tags=integration ./internal/db -run '^TestIOSComplianceMigrationPostgres$' -count=1
go test -tags=integration ./internal/api -run '^TestIncidentsPostgres(MDMSystemAggregate.*|IOSCompliance(RecoveredReceiptAge|RecentReceiptAndDuplicateOrder|RecoveryNewHourlyObligation|UntrustedReceiptTimes|APNs.*|MonitoringCatchup))$' -count=10
go test -tags=integration ./internal/api -run '^TestIncidentsPostgresMDMSystemAggregate' -count=10
go test -tags=integration ./internal/api -run '^TestIncidentsPostgresIOSComplianceRecentReceiptAndDuplicateOrder$' -count=10
```

All passed. The API suite includes the new compliance tests through the
existing `TestIncidentsPostgres` CI selection. CI also explicitly runs the new
migration test. Coverage includes replica claims, source rollback/retry, exact
UUID correlation, remote enqueue ambiguity/result recovery, malformed terminal
results, inventory isolation, per-app episodes, policy scope changes, duplicate
and pruned replay, monitoring catch-up, bypass retirement, visibility, no push,
technical failure/recovery and audited seed rotation.

New review regressions cover:

- Thirty-five-minute-old empty/positive recovery, preserved history and receipt
  time, existing violation/resolution state, separate acceptance/processing,
  unchanged hourly scheduling and exactly one coalesced follow-up.
- Recent valid recovery through the actual HMAC-authenticated HTTP webhook;
  webhook/recovery in either order; immutable first
  acceptance after NanoMDM's real update trigger restamps its copy; projection
  rollback/restart; and authoritative source ordering after newer absence.
- NULL, infinite, future, pre-dispatch and pre-clock-contract receipt times;
  a newer due check; and a new hourly slot becoming due before projection while
  an older obligation remains unmet.
- The verbatim pinned NanoMDM v0.9.0 schema with TEXT results and timezone-less
  timestamps, its real constraints/triggers, and exact init-db view upgrade SQL.
  Both fresh creation and replacement of the original five-column view are
  exercised. The writer is explicitly UTC; the restricted Core reader uses
  America/Los_Angeles. Raw command/result/certificate/metadata reads remain denied.
- Simultaneous manual/compliance failures on one device, reverse order, eight
  concurrent reconciliations, multiple devices/purposes, impact transfer, actual
  escalation, independent-purpose recovery, inapplicable rules and ended
  enrollments. Assertions inspect real incident events, membership and delivery
  tables, including rollback and deferred notification IDs.
- HTTP 200/207 nested push errors on both enqueue and nudge, sticky failure,
  retained UUID/queue correlation, unchanged-repeat delivery suppression,
  successful-nudge non-recovery, valid device acknowledgement, fast enqueue/nudge
  acknowledgement races, malformed partial responses and command errors.

From `dashboard`, after the correction's contract changes:

```sh
npm run build
```

Passed: 162 tests in 27 files, service-worker syntax, Vue production type checks
and Vite production compilation. Security tests verify safe-only initial reads,
confirmation before secret requests, developer gating, expiry and scoped
incident refetch.

From `services/admin`:

```sh
python -m pytest tests/test_ios_compliance_models.py tests/test_device_enrollment_state.py -q
ruff check .
mypy app/
```

All four relevant Admin tests passed with the disposable database, including
the enrollment backfill. Ruff passed and mypy passed for all 57 source files.
Pytest emitted existing dependency deprecations and a Windows cache-write
warning, without test failures. An initial invocation named a nonexistent
`test_core_owned_schema.py`; the corrected command above ran the actual metadata
test. No Admin migration code changed in this correction.

Additional checks passed:

- `git diff --check`.
- `bash -n services/mdm/init-db.sh` using Git Bash.
- The pinned NanoMDM fixture SHA-256 matches the upstream file; its source and
  MIT license are recorded under `services/core/internal/api/testdata`.
- Four concurrent Core migration calls on both pre-feature and already-applied
  feature schemas, followed by repeated startup. Assertions preserve encrypted
  seed bytes/key version, epoch, source watermarks, app/incident linkage and
  existing delivered receipts. Legacy observations remain NULL, and rerunning
  the ledger does not reset a subsequently completed check.

## Unrun checks and limitations

The complete `python -m alembic upgrade head` chain could not run on plain
PostgreSQL: the existing initial migration requires the TimescaleDB extension.
Docker image/runtime and complete TimescaleDB rollout checks remain unrun in
this environment. The new migration and Core delta were separately verified
as described above; this does not replace full deployment validation.

The full Admin suite was not rerun for this metadata-only correction. Its
previous feature validation recorded 256 passed, one skipped and one failure
in the existing deployment-security test invoking unavailable WSL Bash
(`E_ACCESSDENIED`). The four relevant tests above were rerun successfully.
The earlier Admin epoch migration/PowerShell checks were not repeated because
their implementation did not change. No live APNs/Firebase delivery was tested.

Rollout must drain older Core and NanoMDM writers, rerun mdm-init, restart
NanoMDM with the UTC DSN, then start corrected Core. This applies even if the
previous reader view already ran. Keep all retained encryption key versions,
the immutable clock marker and Alerts v2 cutover fences. Do not backfill
observation times or restart the earlier compliance projector as a rollback.

No real iPad validation was performed. The twelve-step acceptance checklist is
in [the architecture document](ios-app-compliance.md#real-ipad-acceptance-not-performed-by-automated-tests).
In particular, real MDM delivery and managed DNS must be checked independently.

Detection does not prevent launches or prove usage. Apps installed and removed
between checks may be missed. Random clock-hour slots can be almost two hours
apart and iOS execution can be later. User Enrollment visibility is limited;
system-app absence before iOS 26 is unknown. A device supports at most 200
active prohibited identifiers. Existing app-rule ownership remains unchanged,
including its documented developer-rule limitation. Seed-action rate limits
use the existing per-Core limiter infrastructure.

## Master cleanup integration (2026-09-09)

Standalone cleanup `d29999d64509fe87fc8115fecc1da9bb513b96bc` was created in a
separate worktree based on `origin/master` and pushed directly to master using
a normal push. It contains no compliance feature or review-correction commits.
Updated master was then merged into this feature branch. The only conflicted
file was `docs/ios-client.md`; resolution retains profile-only compliance and
the native companion's retirement. The deleted client and macOS CI job remain
absent, while both compliance PostgreSQL CI selections remain enabled.

The feature implementation, review corrections, migrations and dashboard were
unchanged by the merge. Post-merge verification passed:

- Core `go test ./...`, `go vet ./...` and pinned
  `golangci-lint run --timeout=3m` (zero issues).
- Both required PostgreSQL API/migration commands above, followed by the same
  combined review-sensitive selection with `-count=3`.
- Admin `python -m pytest tests/test_workflow_contract.py tests/test_ios_compliance_models.py tests/test_device_enrollment_state.py -q`
  (17 passed), `ruff check .`, and `mypy app/` (57 files).
- Dashboard `npm run build` (162 tests, service-worker syntax, Vue typecheck
  and production build).
- Merged workflow YAML/CI-selection checks, `bash -n services/mdm/init-db.sh`,
  and `git diff --check`. The standalone cleanup also passed all 13 workflow
  tests and seven executions of its Bash scope resolver, including rejecting
  the retired manual iOS scope.

These checks used only disposable PostgreSQL. The deployment and live-device
limitations above remain unchanged; neither branch operation deployed software.

## Automated deployment ordering and crypto update (2026-09-09)

This separate correction starts from merged master `6e3bd0b`. It automates the
writer/session boundary described in the production runbook and updates
`golang.org/x/crypto` to `v0.55.0` in Core and DNS. Go's module graph also requires
`x/net v0.57.0`, `x/sync v0.22.0`, `x/sys v0.47.0` and `x/text v0.41.0`.
No new migration, encryption value, schema reset or native client is introduced.

The real deployment script runs under the existing fake Docker rehearsal, now
with stateful writer/initializer/health checks: 20 scenarios pass twice. These
include preparation failure without writer shutdown, each cutover failure,
compatible rollback, rejection of unmarked targets/previous images, failure
during rollback, first install, and repeat deployment preserving an existing
clock. A separate Go subprocess regression exercises the actual main preflight
with ten valid/invalid key configurations and no database/telemetry setup; all
ten cases also pass with `-count=3`. The native APNs worker starts from normal
main startup so the preflight cannot start it through package initialization.

Commands run from the repository root (Bash checks used Git Bash on Windows):

```bash
bash -n deploy/production/deploy.sh services/mdm/init-db.sh scripts/tests/deploy-rollback-rehearsal.sh scripts/tests/deploy-android-policy-rehearsal.sh
shellcheck deploy/production/deploy.sh scripts/tests/deploy-rollback-rehearsal.sh scripts/tests/deploy-android-policy-rehearsal.sh
bash scripts/tests/deploy-rollback-rehearsal.sh # twice: all 20 scenarios pass
bash scripts/tests/deploy-android-policy-rehearsal.sh
docker compose config --quiet
git diff --check
```

ShellCheck was v0.11.0; Compose was v2.37.1. Configuration validation used an
isolated Docker configuration directory, an empty test `.env` and test-only
environment values. Android deployment/backup-helper assertions pass. The
existing CI and release operations jobs already execute both rehearsals.

From both `services/core` and `services/dns`, `go test ./...`, `go vet ./...` and
the CI-pinned `golangci-lint run --timeout=3m` pass using Go 1.26.3 and
golangci-lint v2.12.2 (zero issues in both modules). Windows checkout line
endings were normalized locally for lint, without unrelated Git changes.
DNS's existing public DoH canary tests required network
access on rerun; no production Vidi endpoint was contacted. From Core:

```bash
go test . -run '^TestCompliancePreflightProcess$' -count=3
go test -tags=integration ./internal/api -run '^Test(DNSLogPostgresActivityPersistence|EnrollPostgresHistoryPreserved|IncidentsPostgres.*)$' -count=1
go test -tags=integration ./internal/db -run '^TestIOSComplianceMigrationPostgres$' -count=1
go test -tags=integration ./internal/api -run '^TestIncidentsPostgres(MDMSystemAggregate.*|IOSCompliance(RecoveredReceiptAge|RecentReceiptAndDuplicateOrder|RecoveryNewHourlyObligation|UntrustedReceiptTimes|APNs.*|MonitoringCatchup))$' -count=3
```

All pass. `VIDI_TEST_POSTGRES_URL` referenced only the disposable loopback
PostgreSQL 16.4 test cluster, including the actual pinned NanoMDM schema/view
regressions. The API suite took 215 seconds; the repeated review-sensitive suite
took 94 seconds. From `services/admin`:

```bash
python -m pytest tests/test_deployment_security.py tests/test_workflow_contract.py tests/test_ios_compliance_models.py -q
ruff check .
mypy app
```

60 tests pass (two dependency deprecation warnings); Ruff passes and mypy reports
no issues in 57 files. The affected shell test now explicitly uses Git Bash on
Windows and a platform-correct PATH separator. No dashboard/Android application
code changed, so their full builds were not rerun. Full TimescaleDB application
deployment, production rollout/rollback, live APNs and real-iPad validation were
not performed. Before the next tag, provision/retain the production keyring and
verified backup, ensure GNU timeout is installed, and plan manual recovery when
the previous release predates the compatibility label. Use the updated release
script and images together; do not bypass the new cutover with plain Compose.
