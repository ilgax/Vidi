# Vidi iOS production release gate

This checklist separates repository work from Apple-account and real-device work.
Do not enable native-app installation for enrolled students until every required
gate below is complete.

## Repository gates

- [x] Checked-in Xcode project and iOS/iPadOS 16+ deployment target.
- [x] Family Controls entitlement declared in `Vidi.entitlements`.
- [x] ManagedSettings bundle-ID enforcement implemented using public Apple APIs.
- [x] Native policy tests run in macOS CI.
- [x] Required-reason privacy manifest is included for UserDefaults and system
  boot-time access used by the trusted policy clock.
- [ ] Add signed Release archive/TestFlight verification once Apple distribution
  credentials are available to the release environment.
- [ ] Implement and verify an out-of-foreground policy nudge before relying on
  Vidi for prompt remote policy changes. The current client reconciles only on
  launch, return to foreground, and manual refresh.

## Apple Developer gates

- [ ] Register/confirm App ID `dev.ilgax.vidi` in the production Apple Developer
  team.
- [ ] Request and receive Family Controls distribution entitlement approval for
  the App ID.
- [ ] Enable Family Controls for the production App ID and regenerate the
  distribution provisioning profile after approval.
- [ ] Confirm the signed Release archive contains the expected Family Controls
  entitlement.
- [ ] Create the App Store Connect app using bundle ID `dev.ilgax.vidi`.
- [ ] Complete privacy, age-rating, export-compliance, support/contact, and App
  Review metadata.

## Real-device acceptance

Use an enrolled production-like iPhone/iPad, not only Simulator.

- [ ] Install the TestFlight or distribution build.
- [ ] Deliver `device_id`, `server_url`, and `native_credential` through MDM
  managed app configuration.
- [ ] Confirm the credential is persisted in Keychain and authenticates only the
  correct enrolled device.
- [ ] Authorize Family Controls and verify the authorization survives relaunch.
- [ ] Apply an always-block policy to a known installed application and confirm
  ManagedSettings blocks it.
- [ ] Remove the always-block policy and confirm the application is restored.
- [ ] Apply a temporary block and verify expiration is correct across foreground,
  app relaunch, wall-clock changes, and a device reboot.
- [ ] Confirm Vidi cannot block itself.
- [ ] Verify policy/status acknowledgement reaches Core and the dashboard reports
  the correct desired/applied revisions.
- [ ] Rotate the native credential through MDM and confirm the pending credential
  is promoted without stranding the running client.
- [ ] Remove management/enrollment and confirm native authentication fails closed.

## Production server gates

Only after the App Store Connect application exists and the real-device gates
pass:

- [ ] Set `IOS_NATIVE_APP_BUNDLE_ID=dev.ilgax.vidi`.
- [ ] Set `IOS_NATIVE_APP_STORE_ID` to the numeric App Store Connect application
  identifier used by the trusted MDM `InstallApplication` command.
- [ ] Deploy Core with those values and verify the native-app install action
  enqueues only the trusted Vidi application.
- [ ] Roll out to a small test cohort before enabling installation broadly.

## Background policy delivery

The current app deliberately does not claim background policy convergence. It
has no native APNs registration path or Core APNs sender. ManagedSettings keeps
an already-applied policy active while the app is closed, including persisted
temporary-policy expiry handling, but a newly changed server policy is not
fetched until the app next reconciles.

For production use where teachers expect a newly issued block/unblock to reach a
student promptly without opening Vidi, add a production APNs/background nudge
path and verify it on real devices before broad rollout. Push must be treated as
a nudge only; launch/foreground reconciliation remains the durable fallback.
