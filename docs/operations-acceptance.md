# Operations acceptance and production setup

The reduced Operations scope has completed implementation and local acceptance.
The work includes student transfers, independent recovery access, diagnostics and
alerts, bounded database/service maintenance, release recovery, the frozen 19
runtime controls, backup verification and Ubuntu maintenance. This completion
checkpoint updates draft PR #40 with the final changes and acceptance evidence.
Production configuration and activation remain separate steps.

## Acceptance evidence

| Area | Completed evidence |
| --- | --- |
| Student transfers | 20 PostgreSQL cases and two Core ownership/WebSocket checks cover both source roles, Android/iOS enrollment and policy consumption, ownership races, notification routing and source-teacher purge. |
| Independent access and outage recovery | Real HTTPS password/passkey/offline-code setup; the actual six-service application was stopped and recovered through the separate manager, with outage and recovery notifications. |
| Diagnostics, resources and alerts | Linux API/worker tests, native journald/Docker log capture, actual PostgreSQL host-health ingestion, bounded history and EN/TR desktop/mobile browser checks. Missing or stale evidence remains unavailable. |
| Database and service operations | Actual PostgreSQL blocking/cancellation/termination checks, Timescale compression/retention rehearsals, reviewed pool budgets, native timer repair and coordinated database restart. Each procedure retains its identity, stale-review and concurrency safeguards. |
| All 19 runtime settings | Actual HTTPS dashboard review/apply followed by session, passkey, school-day, WebSocket, DNS, Integrity and telemetry checks. Core/DNS report their loaded pool limits; concurrent requests saturate Admin/NanoMDM at the reviewed ceilings. |
| Backups and management recovery | Actual signed encrypted physical backup and isolated restore verification, verifier scheduling/input consumption, native age-encrypted management-state backup and manual restore with old authorizations quarantined. |
| Ubuntu maintenance | Native Ubuntu 24.04 package installation, reboot, recovery and replay checks. A subsequent drill with the real six-service application confirms fresh backup, changed boot identity, automatic reconnection, ordered recovery and independent HTTPS checks. |
| Interrupted release | A real fixture deployment was interrupted after the Admin migration/health gate. Dashboard reconciliation recovered the recorded target and retained the original interrupted history. Student/device data, seven configuration/key-file hashes and the original device credential survived. |

The current Operations suite passes 426 Linux tests with eight optional integration
skips. Earlier targeted native/Docker/PostgreSQL rehearsals cover the relevant
integration boundaries separately. The dashboard passes 343 tests, service-worker
syntax checks, Vue type checking and its production build. The initial-database
rehearsal passes 12 actual database cases; deployment failure/recovery checks pass
35 scenarios plus 16 bundle checks. The final workflow contracts pass 17 checks.

The supplied CI VM was reserved only with approval. Android verification passed
on a medium runner during that reservation. After the actual-application drills,
the fixture's system units, private firewall rules, APT overrides and hosts entries
were removed or restored. Heavy and its cleanup timer are active/enabled again;
normal Android routing was restored in the CI-only commit `aebb311`. Its final CI
checks passed or were intentionally skipped, including successful Android
verification. Test data, volumes and receipts are retained. No production
application was deployed.

## Production setup still required

Use [Independent Operations access](operations-recovery.md) for the installation
and operating procedures. Production activation needs:

1. A separate management host and HTTPS origin that remain reachable when the
   application host, its database or its proxy fails.
2. The reviewed manager/dashboard and executor versions, distinct registered host
   identities, a boot-enabled executor and Ubuntu 24.04 update coordination.
   Deploy matching application images and the versioned runtime bundle through
   the existing release workflow before using the new configuration write paths.
3. A recovery account, enrolled passkeys and a saved/tested offline recovery-code
   set. Store recovery material separately from the management host.
4. Independent public application health probes and a separately configured,
   tested notification destination.
5. Existing production backup/signing configuration, an isolated verifier with
   read-only object access and its own decryption identity, and verified schedules.
6. Management-state backup encryption, an off-host archive copy, offline key
   custody and the documented manual replacement-host procedure.

The test providers were local recorders. These drills do not establish production
TLS, provider access, off-host backup custody or physical Android/iOS behavior.
The production operating drill remains an activation check after setup; the
no-routine-server-login outcome applies once that setup is deployed and verified.

GitHub integration, service-credential rotation, certificate/runner dashboard
management, release rollback, DNS dataset visibility, expanded automated
setup/upgrades, recovery checklist/export, automated management restoration and
additional optional runtime settings remain outside this iteration.
