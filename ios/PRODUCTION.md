# Vidi iOS production release gate

Vidi's first production iOS release keeps the existing `.mobileconfig` + NanoMDM enrollment as the device-management, identity, DNS, inventory, and managed-app delivery layer. The native App Store client is the Family Controls / ManagedSettings enforcement companion.

## Repository gates

- [x] Checked-in Xcode project and iOS/iPadOS 16+ deployment target.
- [x] Family Controls entitlement declared in `Vidi.entitlements`.
- [x] Production APNs entitlement declared for the companion app.
- [x] ManagedSettings bundle-ID enforcement implemented using public Apple APIs.
- [x] Native policy tests run in macOS CI.
- [x] Required-reason privacy manifest included for UserDefaults and system boot-time access.
- [x] Companion app registers for APNs, persists the device token, reports it to Core, and reconciles a `policy_sync` background nudge.
- [x] Core sends collapsed APNs background nudges while desired policy is ahead of applied policy, retries while the device remains stale, and clears invalid tokens returned by APNs.
- [ ] Enable **Background Modes → Remote notifications** for the Vidi target before archiving. The resulting Release Info.plist must contain `UIBackgroundModes = [remote-notification]`.
- [ ] Add signed Release archive/TestFlight verification once distribution credentials are available to the release environment.

## Apple Developer gates

- [ ] Confirm App ID `dev.ilgax.vidi` in the production Apple Developer team.
- [ ] Confirm the Family Controls distribution entitlement is enabled for the App ID.
- [ ] Confirm Push Notifications is enabled for the App ID.
- [ ] Regenerate/download the distribution provisioning profile after those capabilities are enabled.
- [ ] Confirm the signed Release archive contains both `com.apple.developer.family-controls` and production `aps-environment` entitlements.
- [ ] Create the App Store Connect app using bundle ID `dev.ilgax.vidi`.
- [ ] Complete privacy, age-rating, export-compliance, support/contact, and App Review metadata.

## APNs provider configuration

Core uses token-based APNs authentication for the native companion app. Configure:

- `IOS_NATIVE_APP_BUNDLE_ID=dev.ilgax.vidi`
- `IOS_NATIVE_APNS_KEY_ID=<Apple APNs key ID>`
- `IOS_NATIVE_APNS_TEAM_ID=<Apple Developer team ID>`
- `IOS_NATIVE_APNS_PRIVATE_KEY_BASE64=<base64 of the .p8 key>`

`IOS_NATIVE_APNS_PRIVATE_KEY_PATH` is also supported instead of the base64 value when the key is mounted into the Core container. The base64 environment form requires no additional Compose bind mount.

APNs is a nudge, never the policy authority. Core polls for native clients whose desired policy revision is ahead of their applied revision, sends a background push with collapse ID `vidi-policy-sync`, and retries while the device remains stale. Launch and foreground reconciliation remain the durable fallback because iOS may delay or coalesce background notifications.

## Real-device acceptance

Use an enrolled production-like iPhone/iPad, not only Simulator.

- [ ] Install the `.mobileconfig` and confirm MDM + managed DoH enrollment works normally.
- [ ] Install the TestFlight/distribution Vidi companion through the trusted MDM `InstallApplication` path.
- [ ] Deliver `device_id`, `server_url`, and `native_credential` through managed app configuration.
- [ ] Confirm the credential is persisted in Keychain and authenticates only the correct enrolled device.
- [ ] Confirm the app registers an APNs token and Core reports APNs registered for the native client.
- [ ] Authorize Family Controls and verify authorization survives relaunch.
- [ ] Apply an always-block policy and confirm ManagedSettings blocks the target app.
- [ ] Change a block/unblock while Vidi is backgrounded and confirm the APNs nudge causes policy reconciliation without manually opening Vidi.
- [ ] Apply a temporary block and verify expiration across foreground, relaunch, wall-clock changes, and reboot.
- [ ] Confirm Vidi cannot block itself.
- [ ] Verify status acknowledgement reaches Core and desired/applied revisions converge.
- [ ] Rotate the native credential through MDM and confirm pending → current promotion without stranding the running client.
- [ ] Remove management/enrollment and confirm native authentication fails closed.

## Production server gates

- [ ] Set `IOS_NATIVE_APP_STORE_ID` to the numeric App Store Connect application ID used by the trusted MDM `InstallApplication` command.
- [ ] Set the native bundle ID and APNs provider variables above.
- [ ] Deploy Core and verify the APNs provider configuration is accepted at startup.
- [ ] Roll out to one real enrolled test device before enabling native-app installation broadly.
