# Vidi Android App v1 — Implementation Status (COMPLETE)

V1 of the Android app has been successfully implemented and verified.

## Implemented Features
- [x] **Passive UI**: Clean, focus-oriented screen showing status and Device ID.
- [x] **QR Enrollment**: Scan to link device with ML Kit.
- [x] **Reliable Heartbeats**: 15m WorkManager pings + FCM Wakeup (Pokes).
- [x] **Remote Locking**: Immersive full-screen overlay with custom teacher messages and Cloudinary-hosted images.
- [x] **Persistence**: Locked state survives reboots and app kills.
- [x] **Easter Egg**: Hidden "Archive_Watcher_01" (DOOM) with 10-tap trigger and fuzzy password gate.

## Architecture
- **Language**: Kotlin / Jetpack Compose.
- **Data**: DataStore for local state, Retrofit for API.
- **Background**: WorkManager for battery-efficient heartbeats.
- **Push**: Firebase Cloud Messaging (FCM) for real-time commands.

## How to Build
```powershell
cd android
.\gradlew.bat assembleDebug
```
APK is located at `android/app/build/outputs/apk/debug/app-debug.apk`.

## Future Roadmap (v2)
- [x] **VPN Auto-Start**: `VpnService` launches immediately after enrollment — no manual button press required.
- [ ] **Tamper Detection**: Alert if "Private DNS" is disabled by the student.
- [ ] **Device Admin**: Prevent uninstallation of the monitor app.
