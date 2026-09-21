# Relay v1 dedicated-identity verification

Verified locally on 2026-09-16 on existing `feat/ios-network-relay` / draft PR #46.
This supersedes the earlier authentication-gated audit. **Physical-iPad acceptance
is NOT RUN.** No production deployment, DNS change, real profile installation or
merge was performed.

## Automated verification

| Check | Result |
| --- | --- |
| Core full unit/race and full PostgreSQL integration suites | Passed across 11 packages; enrollment, iDNS v2, ownership, policy, Alerts and Operations projection included |
| Core Relay integration/race | Passed: concurrent issuance/reuse, encryption and keyring rewrap/missing versions, dedicated same-profile identity, renewal activated on ACK, terminal scrubbing, late/lost ACK recovery, OS upgrade, pending disable/cancellation/removal, manual repair registry routing, authorization and runtime bounds |
| Patched NanoMDM adapter against real PostgreSQL | Passed with race detection: encrypted enqueue, decrypted delivery, NotNow retry, terminal scrubbing, safe result metadata, correlation, unrelated-command isolation and restricted reader access |
| NanoMDM identity isolation | Passed: Relay CN or URI certificates cannot reach MDM verification/association; bootstrap certificate verification remains unchanged |
| NanoMDM diagnostic guard | Passed: sensitive command/report material is not dumped on success or storage error |
| Relay full race suite with PostgreSQL | Passed: real mTLS H3 TCP/CONNECT-UDP IPv4/IPv6, required client certificate, repeated sessions, chain/time/binding/revocation validation, bounded concurrent snapshots, cancellation/cleanup, LKG/fail-open, periodic accounting/backpressure, replay and retention |
| DNS full race suite / PostgreSQL credential coverage | Passed; bootstrap and iDNS v2 unchanged by this continuation |
| Admin full suite with PostgreSQL and compiled Core transfer probe | 467 passed; final migration upgrade/replay/downgrade and Blackbox privacy checks passed |
| Dashboard full build | 380 tests passed, service-worker syntax, Vue/TypeScript and production build passed |
| Operations full suite | 469 passed, 9 existing opt-in/host checks skipped |
| Deployment/security/proxy/release contract selection | 92 passed |
| Backup recovery unit checks | Passed, including optional Relay recovery files, restrictive permissions and incomplete-set rejection |
| Go formatting, Core/DNS/Relay lint and vet | Passed |
| Python Ruff / changed-file formatting / Admin mypy | Passed; mypy checked 66 files |
| Shell syntax/shellcheck, actionlint, git diff check | Passed |
| Core, Relay, backup and patched NanoMDM Docker images | Built locally; never published or deployed |
| Disposable NanoMDM/backup containers | Init/schema migration and `/version` passed as non-root; actual reader grants allow metadata/cancellation and deny raw command reads; backup CLI passed as non-root |
| Disposable enabled Relay container | Liveness 200, readiness 200 with an empty valid authorization snapshot, executable healthcheck passed; policy absence reported separately as fail-open |

CI runs `scripts/tests/relay-nanomdm.sh` against the pinned NanoMDM commit with the
same dependency overrides as its Dockerfile. That test creates isolated schemas
in a dedicated test PostgreSQL instance. Core Relay transaction/race tests and
Relay's full race suite run alongside existing Core/DNS checks.

Tests used a disposable PostgreSQL container on loopback port 15545, localhost
HTTP/TCP/UDP fixtures, and throwaway certificates. No real Apple device or production
management service was contacted. Fixture updates account for the additive Core
migration and NanoMDM's root build context, which shares the encryption codec.

## Acceptance boundaries

- Automated mTLS/loopback tests do not establish Apple's certificate selection,
  profile installation, school networking, VPN resistance or control-plane recovery.
- PR #46 stays **draft** until the minimum physical iPadOS 26+ sequence in the
  [runbook](ios-network-relay.md) passes. Every full matrix row remains NOT RUN.
- H2 fallback is intentionally deferred. V1 needs working UDP/443/QUIC.
- Authentication snapshots expire after two minutes (fail closed); policy snapshots
  retain last known good or fail open independently. Telemetry loss never blocks flows.
- Renewal keeps old authorization until replacement ACK; new authorization becomes
  usable on snapshot refresh. Validate that transition on hardware before fleet use.
- Unsupervised enrollment can be removed. Pre-26 Relay remains user-disableable.
- Telemetry is bounded best effort; full queues, exhausted retries and process loss
  can drop data. Retention may be delayed while its backend worker is unavailable.
- Public Relay DNS, the dedicated TLS certificate, protected issuer/keyring
  mounts and the least-privilege Relay DB role/grants have since been provisioned
  on the production host. Physical-iPad profile installation, H3 transport and
  CONNECT-UDP acceptance remain **NOT RUN**; automated loopback tests are still
  not device evidence. Encrypted backup recovery and operational alert
  provisioning remain deployment work.
- The Relay service is a normal production service and always runs its real
  listener. Global `fleet_enabled` remains **disabled** by default; activation
  starts with one explicit device override, then a small batch, and only later a
  global enable after evidence. There is no delivery/listener boolean.
