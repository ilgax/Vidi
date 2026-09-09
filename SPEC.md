# Behavioral and security contracts

The supported implementation is described by these focused contracts and feature guides. Contract identifiers remain stable so regression references stay useful. Past task lists and bug diaries belong in Git history.

- [Android contracts](docs/contracts-android.md) and [Android development](docs/android-emulator.md)
- [iOS and MDM contracts](docs/contracts-ios.md), [profile architecture](docs/ios-client.md), and [app compliance](docs/ios-app-compliance.md)
- [Service, authentication and incident contracts](docs/contracts-services.md) and [Alerts v2](docs/alerts-v2.md)
- [Deployment and recovery contracts](docs/contracts-operations.md), [production deployment](docs/production-deployment.md), and [public checkout configuration](docs/public-release.md)

Android remains an unmanaged, DNS-only VPN. DNS authorization/identity failures fail closed; sustained eligible infrastructure failures permit explicitly degraded underlying-network fallback as described in [VPN resilience](docs/android-vpn-resilience-v2.md). FCM nudges authenticated command retrieval and one coordinator owns VPN recovery. iOS remains profile/MDM based; inventory is evidence of presence, not launch prevention. Alerts v2 activation is mandatory. Native iOS application compatibility and legacy alert generation are retired. Historical migration chains remain append-only.
