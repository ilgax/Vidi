# Changelog

All notable changes to this project will be documented in this file.

## [0.4.0] - 2026-05-09
### Added
- **Android v1 App**: Native Kotlin/Compose client with QR enrollment, local state persistence (DataStore), and background heartbeat (WorkManager).
- **Push-Based Heartbeat**: Server-initiated "poke" mechanism in backend monitor service using APNS (via NanoMDM) and FCM (prepared).
- **Backend Migrations**: Added `push_token` column to `devices` table to support active monitoring.
- **CI Modernization**: Updated GitHub Actions to Node 24 and fixed global environment variables.
- **Dependency Tracking**: Added `@sentry/vue` to dashboard and `types-python-jose` to backend.

### Fixed
- **CI Pipeline**: Resolved Ruff configuration errors and addressed 40+ linting/typing issues across the backend (Mypy).
- **Dashboard Stability**: Fixed TypeScript compilation errors in `App.vue` and `MetricsView.vue` regarding `RouterLink` and `api` client access.
- **Backend Startup**: Fixed `NameError` in `main.py` where the logger was referenced before definition, causing container restart loops.
- **Dev Access**: Manually reset and verified `dev` user credentials in the local database.

## [0.3.0] - 2026-05-08
...
