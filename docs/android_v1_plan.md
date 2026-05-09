# Vidi Android App v1 — Implementation Plan

## Context
The backend endpoints for Android enrollment (`POST /api/mdm/enroll`) and heartbeat (`POST /api/mdm/checkin`) already exist but there is no Android client. V1 delivers a minimal pure-Kotlin app: QR enrollment + periodic heartbeat. DNS routing via VpnService is deferred to v2.

The app will be sideloaded to ~80 student iPads/Android devices in a tutoring context.

## Scope
- QR code scanning to enroll (reuses existing dashboard QR codes)
- Persistent `X-Device-ID` storage
- Background heartbeat via WorkManager (15-min interval)
- Simple status screen showing enrollment state
- **Not in v1**: DNS routing, Device Admin, tamper detection

## Project Structure
```
android/
  app/src/main/java/com/vidi/android/
    VidiApp.kt                    # Application class
    MainActivity.kt                # Single-activity Compose host
    ui/
      theme/Theme.kt, Color.kt
      screens/EnrollScreen.kt      # QR scanner + enrollment call
      screens/StatusScreen.kt      # Post-enrollment status display
      navigation/NavGraph.kt
    data/
      api/VidiApi.kt             # Retrofit interface (2 endpoints)
      api/ApiClient.kt            # OkHttp + X-Device-ID interceptor
      api/Models.kt               # DTOs mirroring backend schemas
      local/DeviceStore.kt        # DataStore preferences wrapper
    worker/HeartbeatWorker.kt     # WorkManager periodic worker
    util/DeviceInfo.kt            # ANDROID_ID, Build.MODEL, VERSION.RELEASE
  app/src/main/AndroidManifest.xml
  app/src/main/res/xml/network_security_config.xml  # cleartext for debug
  app/build.gradle.kts
  build.gradle.kts
  settings.gradle.kts
  gradle/libs.versions.toml
```

## Key Dependencies
- Jetpack Compose (Material 3) via BOM
- Navigation Compose
- Retrofit + kotlinx-serialization converter
- OkHttp logging interceptor (debug)
- DataStore Preferences
- WorkManager
- CameraX + ML Kit barcode scanning
- Firebase Cloud Messaging (FCM) for push-based heartbeat

## Implementation Steps

### Step 1: Project Scaffold
- Create `android/` Gradle project skeleton
- `libs.versions.toml` with all dependencies
- `build.gradle.kts` — minSdk 26, targetSdk 35, serialization plugin
- `BuildConfig.API_BASE_URL`: debug=`http://10.0.2.2:8000`, release=production URL
- `network_security_config.xml` allowing cleartext to `10.0.2.2` in debug only
- Empty `MainActivity.kt` with Compose scaffold
- Add Android entries to root `.gitignore`
- Configure Firebase app and add `google-services.json`.

### Step 2: Networking + Data Layer
- `Models.kt` — DTOs matching backend schemas:
  - `EnrollRequestBody(token, udid, platform, name, model, os_version, push_token)`
  - `CheckinRequestBody(os_version, model, name)` (all nullable)
  - `DataResponse<T>(data, error)` wrapper
  - `EnrollResponseData(id, student_id, status, ...)`
  - `CheckinResponseData(status, commands)`
- `VidiApi.kt` — Retrofit interface with `enroll()` and `checkin()`
- `ApiClient.kt` — singleton, OkHttp interceptor injects `X-Device-ID` header from DataStore
- `DeviceStore.kt` — DataStore Preferences: `device_id`, `enrolled_at`, `last_status`, `push_token`
- `DeviceInfo.kt` — reads `Settings.Secure.ANDROID_ID`, `Build.MODEL`, `Build.VERSION.RELEASE`

### Step 3: Enrollment Screen
- `EnrollScreen.kt` with CameraX preview + ML Kit barcode scanner
- Get FCM token via `FirebaseMessaging.getInstance().token`.
- QR parsing: extract token from existing dashboard URL format (`/api/mdm/profile/{token}` — take last path segment) or treat as raw token string
- On scan: call `POST /api/mdm/enroll` (including the FCM token), persist `device_id` to DataStore, schedule heartbeat worker, navigate to StatusScreen
- Error handling: 404 (invalid token), 409 (already used / UDID exists), 410 (expired), network errors
- Camera permission runtime request

### Step 4: Status Screen
- Show: enrollment status badge, device ID (truncated), last checkin time
- Pull-to-refresh: trigger manual checkin
- "Unenroll" button: clears DataStore, cancels WorkManager, navigates back to EnrollScreen

### Step 5: Background Heartbeat (FCM + WorkManager Fallback)
- `VidiMessagingService.kt` — extends `FirebaseMessagingService`.
  - On `onMessageReceived` (silent data payload with `action=checkin`): wake up and execute `POST /api/mdm/checkin`.
  - On `onNewToken`: potentially update backend with the new token.
- `HeartbeatWorker.kt` — fallback mechanism. Reads device ID from DataStore, calls `POST /api/mdm/checkin`.
- Enqueued as `PeriodicWorkRequest(15, MINUTES, flex=5, MINUTES)` to ensure check-ins happen even if FCM is delayed by Doze.
- Cancelled on unenroll
- On 404 response: auto-unenroll (device removed server-side)

### Step 6: Backend Adjustment
- **File**: `backend/app/models/device.py`
- Increase default `grace_period_mins` from 10 to 20, OR make it platform-dependent so Android devices get 20 and iOS stays at 10
- This prevents false "removed" alerts since WorkManager's minimum interval is 15 minutes

## Critical Backend Files (reference)
- `backend/app/routers/mdm.py` — enroll (line 422), checkin (line 484)
- `backend/app/schemas/device.py` — CheckinRequest, CheckinResponse, DeviceRead
- `backend/app/schemas/token.py` — EnrollRequest
- `backend/app/services/alert_service.py` — scoring logic, grace period check

## QR Code Compatibility
The dashboard currently encodes `https://host/api/mdm/profile/{token}` into QR codes (for iOS mobileconfig download). The Android app will parse the last path segment as the enrollment token. **No dashboard changes needed for v1.**

## Manifest Permissions
```xml
<uses-permission android:name="android.permission.INTERNET" />
<uses-permission android:name="android.permission.CAMERA" />
```

## Verification
1. `docker compose up backend postgres` to start the backend
2. Run Android emulator (API 26+), debug build points to `10.0.2.2:8000`
3. Create enrollment token via dashboard or API
4. Scan QR in the app → verify device appears in DB with `platform=android`
5. Force heartbeat: `adb shell cmd jobscheduler run -f com.vidi.android <job-id>`
6. Verify `last_checkin` updates in the `devices` table
7. Test unenroll flow clears state and cancels worker
8. Build release APK: `./gradlew assembleRelease`
