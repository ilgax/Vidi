# Google Play setup checklist

This checklist is the operator work that remains after the code-side release
changes. No real project number, credential, key, or Play Console identifier
belongs in the repository.

## 1. Play Console

- Create or select the app with package name `dev.ilgax.vidi`.
- Enroll the app in Play App Signing.
- Choose the flow to provide a copy of the existing app-signing key.
- Use Play Console's PEPK flow to import the existing Vidi release/app-signing
  key; do not generate an unrelated app-signing key.
- Create and register a separate Play upload key.
- Create the `internal` testing track; do not use Internal App Sharing as the
  release path.

The directly distributed APK continues to use the existing `ANDROID_KEYSTORE_*`
credentials. Play AAB uploads use the separate `ANDROID_PLAY_UPLOAD_*` key.

## 2. Play Integrity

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

## 3. Play publishing

- Create a second service account dedicated to Google Play publishing.
- Grant only the Play Console permissions needed for Internal Testing uploads.
- Enable the Android Publisher API as required.
- Obtain its JSON credential and store it only as the protected
  `GOOGLE_PLAY_PUBLISHER_SERVICE_ACCOUNT_JSON` secret in the `play-internal`
  GitHub environment.
- Do not mount the publisher credential into Core or production containers.

The workflow uploads only to the `internal` track and never configures a
production-track upload or staged rollout.

## 4. GitHub variables and secrets

Repository variable:

```text
PLAY_INTEGRITY_CLOUD_PROJECT_NUMBER
```

Play upload signing secrets are consumed by the release build job and should be
protected as repository or organization secrets with the narrowest build access
available; the publisher credential is separately protected by the
`play-internal` environment:

```text
ANDROID_PLAY_UPLOAD_KEYSTORE_BASE64
ANDROID_PLAY_UPLOAD_KEYSTORE_PASSWORD
ANDROID_PLAY_UPLOAD_KEY_ALIAS
ANDROID_PLAY_UPLOAD_KEY_PASSWORD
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

The Android release workflow skips the Play AAB when Play-only signing or
project metadata is absent; its publication gate then fails closed without
publishing anything.

## 5. Production Core values

Set these in the Core runtime environment after the credentials are ready:

```text
PLAY_INTEGRITY_REQUIRED=true
PLAY_INTEGRITY_CREDENTIALS_JSON_BASE64=<production secret value>
ANDROID_LATEST_VERSION_CODE=<latest Play version code>
ANDROID_MINIMUM_VERSION_CODE=<minimum supported version code>
```

Unset both Android version variables to disable remote update policy. If only
`ANDROID_LATEST_VERSION_CODE` is set, Core uses minimum `0`, which cannot create
a mandatory foreground block for normal positive Android version codes.

## 6. First Play acceptance test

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
