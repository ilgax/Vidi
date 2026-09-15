# Relay groundwork verification

Local verification on 2026-09-16 (Europe/Istanbul), based on `origin/master`
`3bdab59`. This record covers the **blocked groundwork**, not a completed Relay
feature. All physical-iPad acceptance remains NOT RUN. No production changes were
made. PostgreSQL ran in a task-owned, ephemeral container on loopback port 15545.

## Passing checks

| Check | Actual result |
| --- | --- |
| Core `go test ./...` | 9 packages passed |
| Core `VIDI_TEST_POSTGRES_URL=… go test -tags=integration ./...` | 9 packages passed, including existing MDM, iDNS v2 and incident transactions |
| Core new profile/config package `go test -race ./internal/relayconfig` | Passed |
| Core final command-boundary tests `go test ./internal/api -run TestRelay` | Passed; rejected before database/network access |
| Additional Core opt-in fixtures | `TestScreenTimeHistoryPostgres`, `TestPoolBudgetPostgres`, `TestIncidentsPostgresOperationsProjectionContract` passed with all required local fixture variables |
| DNS `go test ./...` | 3 packages passed |
| DNS `go test -tags=integration -run '^TestURLCredentialPostgres$' .` | Passed against isolated PostgreSQL |
| Relay `go test -race ./...` | 2 packages passed, including real local HTTP/3 UDP echo and the pinned HTTP/2 incompatibility contract |
| Admin `pytest tests -q` with PostgreSQL and compiled `VIDI_TRANSFER_CORE_PROBE` | 466 passed |
| Dashboard `npm run build` | 375 tests passed; service-worker syntax, Vue/TypeScript checking and production build passed |
| Operations `pytest services/operations/tests -q` | 468 passed, 9 existing opt-in/host-dependent cases skipped |
| Deployment/proxy/release selection below | 90 passed, including live local nginx DNS TLS/redaction contract |
| New standalone Compose contracts | 3 passed; also included in the 90-test selection |
| Core, DNS and Relay golangci-lint | 0 issues in each module |
| Core and Relay `go vet ./...` | Passed |
| Admin Ruff and mypy | Passed; mypy checked 65 source files |
| Changed Python Ruff formatting/lint, Go formatting, actionlint, `git diff --check` | Passed |
| Relay Dockerfile | Local image built successfully; no image push |
| Local monitor container | `/livez` 200, `/readyz` 503, `/metrics` readiness 0; unknown path 404 with no reflection |
| Local image activation attempt | `RELAY_ENABLED=true` refused startup with exit 1 and a static credential-free diagnostic |
| Container healthcheck | `/relay --healthcheck` passed |

The deployment selection was:

```sh
pytest scripts/tests/test_relay_contract.py \
  scripts/tests/test_dns_v2_proxy.py \
  scripts/tests/test_operations_release.py \
  scripts/tests/test_release_bundle.py \
  scripts/tests/test_runner_maintenance.py \
  scripts/tests/test_systemd_units.py -q
```

The initial Admin run reported eight skipped transfer-probe cases and one failed
workflow assertion that assumed exactly two race-test steps. The assertion now
checks Relay's additional mandatory step; the final full run used the compiled
Core probe and passed all 466 tests. The initial Operations package fixture failed
under the shell's restrictive umask; the complete rerun with `umask 022` passed.
The initial network tests could not bind sockets inside the sandbox; final network
runs used authorized local fixtures. The first QUIC fixture lacked explicit ALPN
on both client/server; that fixture was corrected and the final race run passed.

## Scope and limitations

- Profile/reconciliation tests verify a pure candidate planner. They do **not**
  establish that production desired-profile reconciliation installs, upgrades or
  removes Relay; that adapter is deliberately unwired.
- The HTTP/2 test records a precise library incompatibility. It is **not** a
  successful HTTP/2 UDP transport test. No public forwarding endpoint exists.
- No Relay credential issuance, verifier storage, rotation/revocation service,
  canonical policy integration, fail-open behavior, telemetry, runtime API,
  teacher Network Activity, Alerts v2 or device Blackbox integration was implemented.
  Therefore none of those feature-specific tests is claimed passed.
- No database migration was added. Existing migration/lifecycle tests ran as part
  of the Core/Admin regressions; there is no Relay migration to replay.
- Core's cross-service application acceptance runs via the Admin probe. Additional
  environment-gated pool/history/Operations-projection fixtures also passed above.
- Operations' nine pre-existing opt-in/host acceptance skips remain; no physical
  host install, production deployment, public TLS or public DNS test is claimed.
- Manual live-server enrollment/iOS/IP scripts are not pytest suites. They were
  excluded after a collection attempt encountered their CLI argument parser.
  Automated Core/Admin enrollment and iDNS tests passed; no live-server smoke test
  or physical enrollment is claimed.
- Dashboard used the existing local node_modules installation from the iDNS v2
  worktree. No dependency or lockfile changes were made.

See [architecture and the complete remaining acceptance contract](ios-network-relay.md).
