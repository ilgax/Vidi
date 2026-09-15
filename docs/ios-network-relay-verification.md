# Relay v1 continuation verification

Local checks on 2026-09-16, on existing `feat/ios-network-relay` / draft PR #46.
This supersedes the first-pass transport audit. **Production authentication remains
unconfigured; all physical-iPad acceptance is NOT RUN.** No deployment, DNS changes,
real MDM profile installation or merge was performed.

## Executed checks

| Check | Result |
| --- | --- |
| Core `go test ./...` and `go test -race ./...` | All 9 packages passed |
| Core `go test -tags=integration ./...` with PostgreSQL and Operations projection fixture | All 9 packages passed; existing enrollment, iDNS, policy, ownership/transfer and Alerts coverage included |
| Core integration/race `-run '^TestRelay'` | Passed: desired-state persistence, OS upgrade hash/outdated detection, gated installs, concurrent removal dedup, runtime APIs, owner/role boundaries |
| Core extra opt-in PostgreSQL fixtures | Pool budget/idle cleanup and screen-time history passed |
| DNS unit/race suites | All three existing test packages passed; shared policy package builds |
| DNS PostgreSQL URL credential test | Passed; iDNS v2 authentication unchanged |
| Relay `go test -race ./... -count=2` with PostgreSQL | All 6 packages passed: actual H3 TCP/CONNECT-UDP IPv4/IPv6 loopback, cancellation/cleanup, policy denial, quotas, auth gate/redaction, LKG/fail-open, periodic accounting, full queues, SQL priority/ownership, replay conflicts, retention |
| Admin full pytest with PostgreSQL and compiled Core transfer probe | **467 passed** |
| Dashboard `npm run build` | **380 tests passed**; service-worker syntax, Vue/TypeScript check and production build passed |
| Operations full pytest | **469 passed, 9 pre-existing opt-in/host cases skipped** |
| Deployment/security/proxy/release selection below | **91 passed**, including local nginx iDNS TLS/redaction contracts |
| Core / DNS / Relay golangci-lint | 0 issues each |
| Core / DNS / Relay vet; Relay build | Passed; local build disables VCS stamping, container builds normally |
| Python Ruff / changed-file formatting / Admin mypy | Passed; mypy checked 66 source files |
| Go formatting, actionlint, `git diff --check` | Passed |
| Final Relay Docker image | Built locally with the verified canonical DNS category dataset; not pushed/deployed |
| Disposable container smoke | `/livez` 200, `/readyz` 503, `/metrics` ready 0, unknown request 404 without reflection, healthcheck passed |
| Activation bypass attempt | `RELAY_ENABLED=true` exits 1 with `apple_identity_delivery_unresolved` |

PostgreSQL used an isolated task-owned container on loopback port 15545. Network
tests used authorized loopback sockets. No real Apple device or management server
was contacted by the tests.

```sh
pytest scripts/tests/test_relay_contract.py \
  scripts/tests/test_dns_v2_proxy.py \
  scripts/tests/test_operations_release.py \
  scripts/tests/test_release_bundle.py \
  scripts/tests/test_runner_maintenance.py \
  scripts/tests/test_systemd_units.py -q
```

The Alembic test executes upgrade → downgrade → upgrade, preserves bootstrap DNS
configuration, verifies initial fleet disablement, rejects secret-bearing Blackbox
metadata and reads a safe Relay event through the Blackbox API. Replay tests use
concurrent duplicate deliveries and reject changed content under the same UUID.

A race run caught an unsynchronized buffer in the **test log capture**; the capture
now uses a mutex and the final repeated race run passed. Two old proxy assertions
needed the new Core Relay route added; the complete final Admin rerun passed.

## Limits of this evidence

- H3 tests use a test identity adapter. They do not prove Apple's identity delivery,
  production certificate authentication/revocation/rotation, or iPad compatibility.
- Missing/outdated installs are planned and reported but blocked at every delivery
  boundary. The production identity/profile builder awaits Apple's answer. No
  production authentication completeness is claimed.
- HTTP/2 fallback is intentionally deferred, not a failed release requirement.
- The UDP bridge adds sockets/copies. Fleet throughput, real path MTU, VPN
  interactions and UDP/443-blocked networks require physical acceptance and sizing.
- Public TLS renewal, production alert provisioning and host routing remain
  deployment prerequisites. Optional Operations logs and service metrics exist.
- Telemetry is bounded best effort. Overload, exhausted retries and crashes can
  lose data. Retention runs in the Relay backend worker; downtime can postpone it.
  The UI explicitly identifies truncated 2,000-group activity windows.
- An idle open socket does not renew activity evidence. Absence incidents remain
  suppressed while authentication is gated, and use conservative evidence after
  activation.
- Operations' nine opt-in host checks and manual live enrollment/IP scripts are
  not claimed run. Existing automated Core/Admin enrollment tests did run.
- Dashboard used the existing local dependency installation; no frontend lockfile
  or dependency changes were needed.

See [architecture, identity decision, rollback and NOT RUN iPad matrix](ios-network-relay.md).
