# Documentation

Start with the [project overview](../README.md). These guides describe current
behavior and repeatable operating procedures; past PR test counts and planning
diaries are kept in Git history rather than maintained as separate guides.

## Development and device testing

| Guide | Use it for |
| --- | --- |
| [Android emulator development](android-emulator.md) | Isolated setup, enrollment and real Firebase smoke checks |
| [Android Protection Health](android-protection-health.md) | Permissions, incidents, lock reconciliation and recovery |
| [Android Media Activity](android-media-activity.md) | MediaSession collection, merge semantics, privacy and limitations |
| [Android policy testing](android-policy-testing.md) | Screen time, app blocking and DNS categories |
| [Temporary app access](android-app-access.md) | Student requests, teacher decisions, grants and online enforcement |
| [Android VPN resilience](android-vpn-resilience-v2.md) | Recovery architecture, DNS fallback and tablet acceptance |
| [iOS MDM architecture](ios-client.md) | Profile enrollment, MDM commands and repair |
| [iOS Network Relay v1](ios-network-relay.md) | H3 dataplane, authentication gate, canary rollout and acceptance |
| [iOS app compliance](ios-app-compliance.md) | Detection, scheduling, rollout and automated/real-device verification |

## Behavior and contracts

| Guide | Use it for |
| --- | --- |
| [Alerts v2](alerts-v2.md) | Incident types, lifecycle, delivery and integration boundaries |
| [Browsing classification](browser-aware-dns-classification.md) | DNS-derived evidence, dashboard display and privacy limits |
| [Contract index](../SPEC.md) | Current behavioral/security contracts and stable requirement IDs |
| [Android contracts](contracts-android.md) | Enrollment, VPN, local policies and recovery |
| [iOS contracts](contracts-ios.md) | Profile enrollment, MDM evidence and compliance |
| [Service contracts](contracts-services.md) | Authentication, persistence and incident invariants |
| [Operations contracts](contracts-operations.md) | Deployment, backup and recovery invariants |
| [Independent Operations recovery](operations-recovery.md) | Passkeys, offline codes, saved requests and host release recovery |
| [Changelog](CHANGELOG.md) | Selected historical release notes |

## Deployment and operations

| Guide | Use it for |
| --- | --- |
| [Public checkout configuration](public-release.md) | Deployment identity, Firebase, release inputs and runtime retirement |
| [Production deployment](production-deployment.md) | Releases, migration ordering, rollback and MDM activation |
| [Database capacity](database-capacity.md) | Connection budgets, idle pools and capacity checks |
| [Google Play setup](google-play-setup.md) | Signing, publishing, Integrity and update acceptance |
| [Proxy certificates](proxy-certificates.md) | TLS delivery and renewal |
| [Backup and recovery](backup-recovery.md) | Backup scheduling, restore and independent verification |
| [Runner maintenance](runner-maintenance.md) | Disk-pressure protection, installation and health reporting |

Configuration templates: [application](.env.example),
[backup verifier](backup-verifier.env.example) and
[recovery host](backup-recovery.env.example). Keep real values outside Git.

Data provenance is documented beside the
[DNS category manifest](../services/dns/data/README.md) and
[NanoMDM integration fixture](../services/core/internal/api/testdata/README.md).

## Work in progress

[Developer dashboard operations plan](dev-operations-plan.md): scope and acceptance
criteria for operating and recovering Vidi without routine server logins. It records
the implemented checkpoints and remaining work before production readiness.

- [Vidi DNS v2 architecture, security and rollout](dns-v2.md)
