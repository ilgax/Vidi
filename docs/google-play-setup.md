# Google Play setup checklist

An AAB containing VidiAccessibilityService also requires the manual
[Accessibility declaration and reviewer video](android-accessibility-secure-lock.md#play-console-declaration).
This feature does not submit that declaration or authorize production rollout.

Use this checklist to configure optional Play distribution and verify a
Play-installed release. Keep real credentials and deployment-specific Console
values outside the repository. For server rollout, use
[Production deployment](production-deployment.md).

## Release rollout policy

The `vMAJOR.MINOR.PATCH` Git tag is the authoritative release version. CI injects
the tag-derived `versionName` and `versionCode` into both the APK and optional
AAB; developers must not manually bump Gradle for each release. The checked-in
`1.1.1`/`1101` values are local-development fallbacks only.

Google Play distribution is **opt-in**: the release workflow runs the Play AAB
lane only when `PLAY_PUBLISH_ENABLED=true` and the required Play credentials
are configured. Otherwise the direct-APK and backend release paths remain
available. Check the repository variable and the selected workflow run for
actual publication state; it cannot be inferred from a version number.

## 1. First Play Console bootstrap (manual, once)

- Create `dev.ilgax.vidi` in Play Console.
- Enroll the app in Play App Signing.
- Import the **existing Vidi app-signing key** through Play Console's PEPK
  flow; do not generate an unrelated app-signing key.
- Register the separate Play upload certificate/key.
- Configure Internal Testing.
- Manually upload the first AAB through Play Console.
- Complete the required Play legal and account setup steps.

The Android Publisher API cannot create/bootstrap a completely new app before
Play Console has received at least one artifact. Do not enable the automated
publisher job until this first manual upload is complete.

## 2. Subsequent internal releases

After the first artifact exists, the normal path is:

```text
Release tag -> Play upload-signed AAB -> play-internal approval
-> Android Publisher API -> internal track
```

The workflow never publishes to a production track or starts a staged public
rollout.

The directly distributed APK continues to use the existing `ANDROID_KEYSTORE_*`
credentials. Play AAB uploads use the separate `ANDROID_PLAY_UPLOAD_*` key.

Before the first Play Console upload, CI verifies the built Play AAB for Android
16 KB page-size compatibility. If no native `.so` libraries are present, CI
records that no native ELF check is required; if native libraries are present,
incompatible ZIP or ELF alignment fails the Play artifact before staging or
upload.

## 3. Play Integrity

- Choose or create the Google Cloud project linked from Play Console → Play
  Integrity.
- Record its numeric cloud project number.
- Configure the Android build variable
  `PLAY_INTEGRITY_CLOUD_PROJECT_NUMBER` with that public number.
- Create a least-privilege Integrity service account for Core's runtime token
  decoding and retain its credential only in the production Core environment.
- Keep the runtime Integrity service account separate from the Play publisher
  service account.

Core accepts credentials in this order:

1. `PLAY_INTEGRITY_CREDENTIALS_JSON`
2. `PLAY_INTEGRITY_CREDENTIALS_PATH`
3. `PLAY_INTEGRITY_CREDENTIALS_JSON_BASE64`

Set `PLAY_INTEGRITY_REQUIRED=true` only after a valid credential is available.
The setting validates parsing/client construction at startup without contacting
Google. Play Integrity remains informational: failed verdicts do not stop
enrollment, heartbeat, DNS/VPN, lock handling, monitoring, or background work.

## 4. Play publishing

- Create a second service account dedicated to Google Play publishing.
- Grant only the Play Console permissions needed for Internal Testing uploads.
- Enable the Android Publisher API as required.
- Obtain its JSON credential and store it only as the protected
  `GOOGLE_PLAY_PUBLISHER_SERVICE_ACCOUNT_JSON` secret in the `play-internal`
  GitHub environment.
- Do not mount the publisher credential into Core or production containers.

The workflow uploads only to the `internal` track and never configures a
production-track upload or staged rollout.

## 5. GitHub variables and secrets

Repository variables:

```text
PLAY_PUBLISH_ENABLED
PLAY_INTEGRITY_CLOUD_PROJECT_NUMBER
```

`PLAY_PUBLISH_ENABLED` is the Play lane opt-in. Set it to `true` only when the
Play Console bootstrap and the credentials below are ready; keep it empty or
`false` otherwise. The release workflow skips the Play AAB for every release
while it is unset — no version or tag is special-cased.

Play upload signing secrets are consumed by the release build job and should be
protected as repository or organization secrets with the narrowest build access
available; the publisher credential is separately protected by the
`play-internal` environment:

```text
ANDROID_PLAY_UPLOAD_KEYSTORE_BASE64
ANDROID_PLAY_UPLOAD_KEYSTORE_PASSWORD
ANDROID_PLAY_UPLOAD_KEY_ALIAS
ANDROID_PLAY_UPLOAD_KEY_PASSWORD
ANDROID_PLAY_UPLOAD_CERT_SHA256
GOOGLE_PLAY_PUBLISHER_SERVICE_ACCOUNT_JSON
```

Existing direct APK secrets remain unchanged:

```text
ANDROID_KEYSTORE_BASE64
ANDROID_KEYSTORE_PASSWORD
ANDROID_KEY_ALIAS
ANDROID_KEY_PASSWORD
ANDROID_RELEASE_CERT_SHA256
```

The Android release workflow skips the Play AAB when `PLAY_PUBLISH_ENABLED`
is not `true`, when Play-only signing or project metadata is absent; its
publication gate then fails closed without publishing anything.

## 6. Production Core and Android update-policy values

Set these in the Core runtime environment after the credentials are ready:

```text
PLAY_INTEGRITY_REQUIRED=true
PLAY_INTEGRITY_CREDENTIALS_JSON_BASE64=<production secret value>
```

Android version policy is not configured in `.env`. When Play publication is
enabled, the release workflow publishes the matching AAB to the Internal
Testing track in parallel with the health-gated production deployment. Only the
finalization step, after Play publication and the public production smoke gate
succeed and `.deploy/active-release` matches, writes the release name and
canonical Android version code to
`system_settings`. For example, a healthy `v1.1.2` release records `v1.1.2` /
`1102`. If Play publication is disabled, production deployment still proceeds
but Android latest metadata remains at the last known Play-installable release.
A failed deployment or Play publication does not advance that metadata.

The minimum supported version is changed live by a `dev` user in the dashboard's
**Android Updates** section. It defaults to `0`, which disables mandatory
minimum-version enforcement while flexible updates to the latest release remain
available. Changing it does not restart Core, recreate containers, or require a
redeployment. A value above the automatically managed latest version is rejected.

## 7. First Play-installed acceptance test

- Upload the signed AAB to Internal Testing.
- Install Vidi from Google Play on one test Android device.
- Verify the Core update-policy request and Play Integrity check run.
- Verify the stored verdicts include `PLAY_RECOGNIZED` and
  `MEETS_DEVICE_INTEGRITY`.
- Publish a newer internal version and confirm a flexible update.
- Raise the minimum version and confirm an immediate update.
- Cancel the immediate flow and confirm the foreground remains in
  **Update required** with Retry and Open Google Play actions.
- While the foreground gate is shown, confirm heartbeat, VPN/DNS, WorkManager,
  FCM, and device-management background protection continue.
- Complete the update and confirm normal foreground navigation returns.

Real Play installation, Play Integrity verdicts, and update-flow behavior are
not verified by local repository tests; they require Play Console access and a
physical or Play-managed test device.

## 8. Background mandatory-update notification acceptance test

Run this on a physical device installed from the Internal Testing track. The
device must already be enrolled so the authenticated heartbeat can refresh the
update policy.

### Optional policy

```text
installed versionCode = 1101
latest production release = v1.1.2 / 1102
dashboard minimum = 1101
```

Expected: the background worker does not show a mandatory-update notification.
Opening the app may show the normal flexible update flow.

### Forced policy

```text
latest production release = v1.1.2 / 1102
dashboard minimum = 1102
```

Without manually opening the app, wait for the existing heartbeat WorkManager
cycle to run. A persistent **This app needs an update** notification should
appear. Tapping it opens `MainActivity`; the existing coordinator starts the
immediate Play update when available, or shows the required-update gate when
the Play flow cannot start.

Cancel the immediate update and verify that the app remains on the Update
required screen with Retry and Open Google Play actions. Confirm heartbeat,
VPN/DNS, WorkManager, FCM, and device-management monitoring remain operational.

Install versionCode 1102 from Google Play. On the next foreground or background
policy evaluation, the required notification should disappear and normal
foreground navigation should return.
