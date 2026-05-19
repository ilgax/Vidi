# Changelog

All notable changes to this project will be documented in this file.

## [0.5.1] - 2026-05-18
### Added
- **Android VPN Auto-Start**: `VpnService` now launches automatically after QR enrollment. Removes the manual "Enable Monitoring" step — VPN starts immediately with system consent dialog on first use.

### Changed
- **CI Dependencies**: Updated `softprops/action-gh-release` to v3.0.0 and `actions/upload-artifact` to v7.0.1.

### Fixed
- **Dashboard TypeScript**: Fixed `studentId` → `student_id` property name in `StudentDetailView.vue` schedule filter.

## [0.5.0] - 2026-05-10
### Added
- **Go Performance Overhaul**: Migrated high-frequency student traffic (DNS logs, MDM events, Heartbeats, WebSockets, IP Scoring) to a new Go-based `core` service.
- **Security Hardening**: Implemented A+ grade security headers in Nginx (HSTS, CSP, X-Frame-Options, etc.) and enforced modern TLS 1.2/1.3.
- **Automated Backups**: Implemented daily database dumps to Cloudflare R2 via a dedicated `backup` container and `rclone`.
- **Sentry Integration**: Full error tracking and performance monitoring across all 4 layers (Admin, Core, DNS, Dashboard).
- **Maintenance Mode**: Added a global "Monitoring Pause" toggle in the teacher dashboard with a persistent database flag.
- **Live Search**: Integrated reactive student filtering in the dashboard for high-volume student lists.
- **Secret Automation**: Created PowerShell and Bash scripts for one-click production secret rotation and `.env` initialization.

### Changed
- **Service Standardization**: Renamed and reorganized services into a consistent `services/` directory structure (`admin`, `core`, `dns`, `mdm`, `proxy`).
- **DevOps Pipeline**: Implemented professional GHCR-based release workflow; Docker images are now built in CI and pulled to production.
- **Alembic Squashing**: Consolidated 13 historical migrations into a single `v1_initial.py` for clean production deployment.
- **Zero-Touch Deployment**: Hardened Docker startup with auto-migration retry loops and self-healing database connections in Go.

### Fixed
- **Windows Networking**: Resolved persistent "Address already in use" errors by standardizing port bindings and implementing fast TIME_WAIT release.
- **Type Safety**: Resolved 60+ Mypy and Ruff linting errors in the admin service and fixed TypeScript "module not found" errors in the dashboard.
- **Go Stability**: Fixed missing Sentry imports and malformed module dependencies in the core service.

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
