# iOS app compliance verification

Validated on 2026-09-09 from the feature branch based on Alerts v2 merge
`e1505f4cf30ff263ba649ccbb64de529490530f0`. Tests used Windows, Go 1.26.3,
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

Deployment requires Admin migration `d2e3f4a5b6c7`, Core ledger migration
`ios_app_compliance_20260908`, the NanoMDM `vidi_app_compliance_queue` reader
view/grant, and separately stored `IOS_COMPLIANCE_KEYS` /
`IOS_COMPLIANCE_ACTIVE_KEY`. Existing `WS_ALLOWED_ORIGINS` also protects the
confirmed developer secret action. Missing key material fails startup.
See [architecture and rollout](ios-app-compliance.md) for key retention and
rollback instructions.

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
go test -tags=integration ./internal/api -run '^TestIncidentsPostgresIOSComplianceMonitoringCatchup$' -count=10
```

All passed. The API suite includes the new compliance tests through the
existing `TestIncidentsPostgres` CI selection. CI also explicitly runs the new
migration test. Coverage includes replica claims, source rollback/retry, exact
UUID correlation, remote enqueue ambiguity/result recovery, malformed terminal
results, inventory isolation, per-app episodes, policy scope changes, duplicate
and pruned replay, monitoring catch-up, bypass retirement, visibility, no push,
technical failure/recovery and audited seed rotation.

From `dashboard`, after the final frontend changes:

```sh
npm run build
```

Passed: 162 tests in 27 files, service-worker syntax, Vue production type checks
and Vite production compilation. Security tests verify safe-only initial reads,
confirmation before secret requests, developer gating, expiry and scoped
incident refetch.

From `services/admin`:

```sh
python -m pytest tests/ -q
ruff check .
mypy app/
```

Pytest: 256 passed, one skipped and one failed. The existing
`test_scheduled_backup_verification_resolves_a_pinned_tag_before_compose`
invokes Windows' unavailable WSL Bash and fails with `E_ACCESSDENIED`; its code
was not changed. Ruff passed and mypy passed for all 57 source files.
The skipped PostgreSQL backfill test was then run with the disposable database:

```sh
python -m pytest tests/test_device_enrollment_state.py::test_phase_one_backfill_uses_current_lifecycle_priority -q
```

It passed.

Additional checks passed:

- `git diff --check`.
- `bash -n services/mdm/init-db.sh` using Git Bash and PowerShell parser
  validation of `scripts/dev.ps1`.
- New Admin epoch migration applied twice and its nondestructive downgrade
  executed using Alembic Operations against a disposable schema.
- The pinned NanoMDM v0.9.0 PostgreSQL schema accepted the exact new view.
  Its reader could select the view but had no SELECT permission on raw
  `commands` or `push_certs` tables.
- Concurrent Core migration calls applied one ledger entry and preserved the
  backfilled enrollment epoch across subsequent startup.

## Unrun checks and limitations

The complete `python -m alembic upgrade head` chain could not run on plain
PostgreSQL: the existing initial migration requires the TimescaleDB extension.
Docker image/runtime and complete TimescaleDB rollout checks remain unrun in
this environment. The new migration and Core delta were separately verified
as described above; this does not replace full deployment validation.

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
