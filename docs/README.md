# Documentation

Start with the [project overview](../README.md). These guides describe current
behavior and how Vidi's production service is run. Plans, PR records and test
results live in Git history, not here.

## Features

| Guide | Covers |
| --- | --- |
| [Alerts v2](alerts-v2.md) | Incident types, lifecycle and delivery |
| [Android protection health](android-protection-health.md) | Permissions, incidents, lock reconciliation and recovery |
| [Android Accessibility and Secure Lock](android-accessibility-secure-lock.md) | Lock enforcement and Accessibility requirements |
| [Android local security-key override](android-local-security-key-override.md) | Offline designated-key verification and revision-bound local release |
| [Android VPN resilience](android-vpn-resilience-v2.md) | VPN recovery and DNS fallback |
| [Android media activity](android-media-activity.md) | Playback collection and privacy |
| [Temporary app access](android-app-access.md) | Student requests and teacher grants |
| [App history](app-history.md) | Installed and removed apps on Android and iOS |
| [Browsing classification](browser-aware-dns-classification.md) | DNS-derived browsing evidence and its limits |
| [Developer controls](developer-controls.md) | Android developer authentication and remote settings |
| [Passkeys](passkeys.md) | Multiple passkeys per account and domain binding |
| [Device Blackbox](device-blackbox.md) | Per-device evidence timeline |
| [Teacher branding](teacher-branding.md) | Per-teacher images and app icons |
| [Teacher lifecycle](teacher-lifecycle.md) | Disabling and purging teacher accounts |
| [iOS MDM architecture](ios-client.md) | Profile enrollment and MDM commands |
| [iOS app compliance](ios-app-compliance.md) | Prohibited-app detection and remediation |
| [iOS profile integrity](ios-profile-integrity.md) | Profile drift evidence and repair |
| [iOS DNS settings](ios-dns-runtime-configuration.md) | Enrollment DNS payload configuration |
| [iOS Network Relay](ios-network-relay.md) | Relay dataplane, identities and acceptance matrix |
| [DNS v2](dns-v2.md) | URL-credential DoH and its rollout order |

## Contracts

Stable requirement IDs referenced from code and tests:
[Android](contracts-android.md), [iOS](contracts-ios.md),
[services](contracts-services.md) and [operations](contracts-operations.md).

## Development and testing

- [Android emulator development](android-emulator.md)
- [Android policy testing](android-policy-testing.md)
- [CI runner selection](ci-runners.md)

## Running production

| Guide | Covers |
| --- | --- |
| [Production deployment](production-deployment.md) | Releases, migrations, rollback and MDM activation |
| [Operations access and recovery](operations-recovery.md) | Operations service, passkeys and offline recovery |
| [Backup and recovery](backup-recovery.md) | Backup schedule, restore and verification |
| [Proxy certificates](proxy-certificates.md) | TLS delivery and renewal |
| [Database capacity](database-capacity.md) | Connection budgets and checks |
| [Google Play setup](google-play-setup.md) | Signing, publishing and Play Integrity |
| [Runner maintenance](runner-maintenance.md) | CI host disk-pressure protection |

Configuration templates: [application](.env.example),
[backup verifier](backup-verifier.env.example),
[recovery host](backup-recovery.env.example) and
[Operations](operations.env.example). Keep real values outside Git.
