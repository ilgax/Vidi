# Google Play setup checklist

Vidi distributes Android releases through Google Play Internal Testing. The
release workflow no longer builds or publishes a sideload APK and no longer
creates GitHub Releases for Android binaries.

No real project number, credential, key, or Play Console identifier belongs in
the repository.

## Release rollout policy

The `vMAJOR.MINOR.PATCH` Git tag is the authoritative Android release version.
CI strips the leading `v`, derives the canonical `versionCode`, and injects both
values into the release AAB through `VIDI_VERSION_NAME` and
`VIDI_VERSION_CODE`. The checked-in Gradle version remains a local-development
fallback only.

Play publication is controlled by repository variable `PLAY_PUBLISH_ENABLED`.
When it is not `true`, the server release may still deploy, but no Android
artifact is published and Android latest-version metadata remains unchanged.

## 1. Play Console bootstrap

- Create `dev.ilgax.vidi` in Play Console.
- Enroll the app in Play App Signing.
- Register the Play upload certificate/key.
- Configure Internal Testing.
- Complete the required Play legal and account setup.
- If Play requires a first manual artifact before Publisher API automation can
  operate, upload the first AAB manually before enabling automated publishing.

## 2. Tagged Android releases

With Play publication enabled, the release path is:

```text
vX.Y.Z tag
-> Play upload-signed AAB
-> package/version/debuggable verification
-> 16 KB page-size verification
-> checksum-protected Actions artifact
-> play-internal environment
-> Android Publisher API
-> Internal Testing track
```

The workflow never targets the Play production track. It also has no parallel
APK, manual APK acceptance, or GitHub Release publication lane.

Before staging the AAB, CI checks Android 16 KB page-size compatibility. If no
native `.so` libraries are present, CI records that no native ELF check is
required. If native libraries are present, incompatible ZIP or ELF alignment
fails the artifact before upload.

## 3. Play Integrity

- Choose or create the Google Cloud project linked from Play Console to Play
  Integrity.
- Record its numeric cloud project number.
- Set repository variable `PLAY_INTEGRITY_CLOUD_PROJECT_NUMBER` to that public
  number.
- Create a least-privilege Integrity service account for Core runtime token
  decoding and keep its credential only in the production Core environment.
- Keep the runtime Integrity service account separate from the Play publisher
  service account.

Core accepts Integrity credentials in this order:

1. `PLAY_INTEGRITY_CREDENTIALS_JSON`
2. `PLAY_INTEGRITY_CREDENTIALS_PATH`
3. `PLAY_INTEGRITY_CREDENTIALS_JSON_BASE64`

Set `PLAY_INTEGRITY_REQUIRED=true` only after a valid credential is available.
Play Integrity remains informational: unavailable or negative verdicts do not
stop enrollment, heartbeat, DNS/VPN, lock handling, monitoring, or background
work.

## 4. GitHub variables and secrets

Repository variables:

```text
PLAY_PUBLISH_ENABLED
PLAY_INTEGRITY_CLOUD_PROJECT_NUMBER
```

Repository Actions secrets consumed by the Play AAB build:

```text
ANDROID_GOOGLE_SERVICES_JSON_BASE64
ANDROID_PLAY_UPLOAD_KEYSTORE_BASE64
ANDROID_PLAY_UPLOAD_KEYSTORE_PASSWORD
ANDROID_PLAY_UPLOAD_KEY_ALIAS
ANDROID_PLAY_UPLOAD_KEY_PASSWORD
ANDROID_PLAY_UPLOAD_CERT_SHA256
```

The protected `play-internal` GitHub environment holds:

```text
GOOGLE_PLAY_PUBLISHER_SERVICE_ACCOUNT_JSON
```

The old direct-APK secrets are no longer consumed by the release workflow. Once
this Play-only workflow is merged and validated with a tagged release, the
obsolete APK keystore/certificate secrets can be removed from GitHub Actions
secret storage.

## 5. Android update-policy values

Android version policy is not configured in `.env`. Play publication and the
health-gated production deployment run as independent release branches.
`finalize-production-release` is their convergence point.

Only after the Play upload succeeds, public production smoke checks succeed,
and `.deploy/active-release` matches the requested tag does
`finalize-android-release.sh` write these `system_settings` values:

```text
android_latest_release
android_latest_version_code
```

If Play publication is disabled or fails, the latest Android metadata stays at
the last known Play-installable release.

The minimum supported version is changed live by a `dev` user in the
Dashboard's **Android Updates** section. It defaults to `0`, which disables
mandatory minimum-version enforcement. Changing it does not restart Core,
recreate containers, or require a redeployment.

## 6. Play-installed acceptance test

Run release acceptance from the Internal Testing track:

- Install Vidi from Google Play on a physical test Android device.
- Verify the Core update-policy request and Play Integrity check run.
- Verify expected Play Integrity verdicts for the test device/account.
- Publish a newer internal version and confirm a flexible update.
- Raise the minimum version and confirm an immediate update.
- Cancel the immediate flow and confirm the foreground remains in
  **Update required** with Retry and Open Google Play actions.
- Confirm heartbeat, VPN/DNS, WorkManager, FCM, and device-management
  background protection continue while the foreground update gate is shown.
- Complete the update and confirm normal foreground navigation returns.

Real Play installation, Play Integrity verdicts, and in-app update behavior are
not verified by local repository tests; they require Play Console access and a
physical or Play-managed test device.

## 7. Background mandatory-update notification acceptance test

Run this on a physical device installed from the Internal Testing track. The
device must already be enrolled so authenticated heartbeat work can refresh the
update policy.

For an optional update, keep `minimumVersionCode <= installedVersionCode` and
set `latestVersionCode` above the installed version. The background worker must
not show a mandatory-update notification; opening the app may offer the normal
flexible update.

For a required update, set `minimumVersionCode` above the installed version.
Without manually opening the app, wait for the normal heartbeat WorkManager
cycle. A persistent **This app needs an update** notification should appear.
Tapping it opens `MainActivity`; the foreground coordinator starts the immediate
Play update when available, or shows the required-update gate when the Play flow
cannot start.

After installing the required version from Google Play, the next foreground or
background policy evaluation should clear the required notification and restore
normal foreground navigation.
