# Changelog

Selected release notes are recorded here; this is not a complete release
inventory. Use Git tags and their commits for exact version contents, and the
[documentation index](README.md) for current behavior and operating procedures.

## [Unreleased]
### Added
- **Android DNS degradation gating and teacher retry**: eligible Vidi DoH failures now count toward DNS degradation only while Android has a validated, non-VPN Internet connection; offline/unvalidated connectivity resets the sequence and never degrades protection, restored validation forces an immediate probe, and an existing DEGRADED circuit survives connectivity loss. The Android status screen exposes a dedicated DNS protection row, and teachers can send a durable, ownership-checked **Retry DNS check** (one pending request, 60-second cooldown, five-minute expiry) with offline devices remaining truthfully pending and fail-closed probes reported as `check_failed` rather than recovery. See [VPN/DNS resilience](android-vpn-resilience-v2.md).
- **Canonical Vidi domain**: `VIDI_DOMAIN` is now the canonical Vidi web/product/API hostname used for browser API and WebSocket calls, generated enrollment/fix-issue links, and the Android release API base. The alternate personalized frontend (`PANEL_DOMAIN`) serves the same dashboard build with no redirect between hosts. CORS/WebSocket allow-lists accept both exact origins and expose `X-New-Token`; passkeys remain intentionally bound to the configured panel RP origin with explicit EN/TR UI guidance. Existing installed clients keep working through the legacy proxy routes while new builds target the canonical origin. See [production deployment](production-deployment.md) and [passkeys](passkeys.md).
- **Canonical Vidi Relay hostname**: the gated iOS Relay endpoint is now `relay.vidi.ilgax.dev`, and mandatory direct exclusions cover both `umitylmz.com` and `vidi.ilgax.dev`. The retired `relay.umitylmz.com` default is rewritten narrowly by an additive migration without touching custom configuration. See [network relay](ios-network-relay.md).
- **Production certificate-hook packaging**: the bounded production release bundle now ships the pre, deploy, and post Certbot renewal hooks together so operators can install the documented proxy stop/synchronize/restore sequence.

## [1.4.0] - 2026-09-09
### Added
- **Android VPN Resilience v2**: verified Always-on/lockdown health, shared missing-service reconciliation, authenticated teacher Restart VPN requests/results, bounded recovery diagnostics and build metadata, repeated-interruption incidents with sustained-stability resolution, and an SM-X610 test matrix. Core applies a transactional startup migration; see [deployment and testing](android-vpn-resilience-v2.md).
### Changed
- **VPN recovery review fixes**: continued bounded retries replace the five-minute blackout; explicit teacher requests use notification-backed high-priority wake hints with authenticated command fetch. Specific VPN incidents own outage Attention, authorized stops retire incidents, asynchronous results are reported, and request timing/history races are corrected.

## Earlier changes without recorded release assignments

- **Server-driven iOS client**: generic NanoMDM commands, command-result tracking, on-demand inventory, teacher reconciliation and the Fix Issue backend. The native companion was subsequently retired; current behavior is in [iOS MDM architecture](ios-client.md) and [app compliance](ios-app-compliance.md).
- **Path-scoped CI**: The main workflow now runs only the jobs affected by the changed paths — a dashboard-only change skips Android, Go, admin, and backup checks, and skips all module jobs for docs-only changes. Manual dispatches and changes to workflow files still run the full verification suite. Uses `dorny/paths-filter@v4`.
- **iOS repair Web Clip removed**: Vidi no longer installs a `com.apple.webClip.managed` profile or treats `com.vidi.repair.webclip` as a desired profile; the MDM-installed launcher is gone. The generic InstallProfile/RemoveProfile/ProfileList command layer, the Fix Issue repair backend, DNS payloads, and enrollment behavior are unchanged. Existing historical `mdm_commands` rows (e.g. purpose `ios:InstallProfile:webclip`) are left in place as audit data.

## [1.0.25] - 2026-08-07
### Fixed
- **DNS-only IPv6 VPN for battery efficiency**: The tunnel no longer captures `::/0` IPv6; it routes only the virtual IPv6 DNS address (`fd00:0:0:1::1/128`) like the IPv4 DNS-only route, so ordinary IPv6 traffic bypasses the Vidi TUN normally instead of being rejected with ICMPv6. UDP DNS queries to the virtual IPv6 resolver are forwarded to Vidi DoH (with a correctly checksummed IPv6 UDP response), and the fail-closed SERVFAIL path works over both IP families.
- **MDM Enrollment Profile**: `SignMessage` is omitted from the enrollment profile when certificate-header auth is in use, so NanoMDM sign-required handling matches the cert-header flow.
### Changed
- **IPv4/IPv6 fallback contract**: Alignment of the day2 readiness contract with the IPv4-only tunnel fallback introduced in 1.0.23, keeping the release verification suites green.

## [1.0.23] - 2026-08-07
### Fixed
- **VPN Activation on IPv4-Only Networks**: The tunnel now falls back to an IPv4-only configuration when the device network stack rejects the full IPv6 route set (`::/0`), restoring activation on carriers and VPN-aware devices where the v1.0.19 IPv6 capture change prevented the interface from establishing. Dual-stack capture is still preferred where supported.

## [1.0.22] - 2026-08-07
### Fixed
- **Cold-Start Device Auth**: The API client now falls back to the persisted device ID when its in-memory cache is still empty, so the dev portal and other device-authenticated calls send `X-Device-ID` even right after process start or on a worker-only launch, instead of failing with 400.

## [1.0.21] - 2026-08-07
### Fixed
- **Dev Portal Passphrase Route**: The proxy now forwards `POST /api/mdm/devportal/passphrase` to Core instead of falling through to Admin and returning 404, so entering the developer passphrase works on devices.

### Changed
- **Tag-Driven Release Versioning**: The release workflow derives the APK version and version code from the tag instead of hardcoded pipeline values, so a mismatched `build.gradle.kts` fails fast at verification rather than producing an unreleasable artifact.
- **Single Dashboard Build**: The release workflow reuses the dashboard build verified earlier instead of rebuilding it inside the proxy image, and aligns Go setup with the module's go.mod file.

## [1.0.19] - 2026-08-06
### Added
- **Stealth Mode**: Dev-portal toggle that excludes selected apps from DNS monitoring via per-app VPN tunneling (both IPv4 and IPv6) and redacts those apps from screen-time reports, while the VPN stays active and the device remains healthy-looking to the teacher.
- **IPv6 DNS Enforcement**: The tunnel now captures all IPv6 traffic and answers non-forwarded v6 packets with ICMPv6 unreachable, so dual-stack apps fall back to the monitored IPv4 resolver instead of bypassing DNS blocking.

### Changed
- **Dev Mode Invisibility**: Dev mode no longer alarms the teacher — heartbeats report the VPN as active while dev mode is on, and the server suppresses `protection_degraded` alerts for dev-mode devices. Closing dev mode reconnects the VPN.

## [1.0.18] - 2026-08-05
### Fixed
- **Developer Prompt**: Added the final period to the developer-panel writing prompt.

## [1.0.17] - 2026-08-05
### Fixed
- **Release Image Publishing**: Serialized GHCR image pushes to avoid GitHub secondary rate-limit failures during releases.

## [1.0.16] - 2026-08-05
### Fixed
- **Refined Android Experience**: Fixed developer-panel startup crashes, moved manual enrollment above the system navigation area, and shortened device-ID display without changing the stored identity.

## [1.0.15] - 2026-08-05
### Added
- **Developer Ring Pattern**: Replaced the developer portal PIN keypad with a 16-point ring pattern that supports repeated edge traversal and server-side pattern validation.

## [1.0.14] - 2026-08-05
### Fixed
- **Android Re-enrollment**: Re-enrolling a device after removal now replaces only the retired device record, protects active devices from ownership transfer, and keeps token consumption transactional.

## [0.6.1] - 2026-05-25
### Changed
- **Go Core Admin Migration**: Migrated all Tier 1 teacher-facing endpoints (Devices, Blocks, Alerts, Maintenance, Android Enrollment) from Python FastAPI to the high-performance Go core service, achieving 100% test coverage and eliminating legacy Python routing overhead.

## [0.6.0] - 2026-05-24
### Added
- **Performance Indexes**: Implemented target indexes on high-frequency query fields (`alerts.device_id`, `block_rules.student_id`, `block_rules.created_by`, `devices.student_id`) via Alembic migration `a8f3c2e1d0b9`.

### Changed
- **Android Immersive Lock**: Upgraded FCM lock commands to trigger high-priority `fullScreenIntent` alerts, ensuring lock screens wake up sleeping devices. Declared standard `USE_FULL_SCREEN_INTENT` permission.
- **Silence Scoring Tuning**: Adjusted `SCORE_DNS_SILENCE` weight from 2 to 3 to correctly penalize persistent lack of DNS traffic during school hours.

### Fixed
- **Go Core Cursor Starvation**: Resolved background thread database locks by reading rows into local memory slices before long-running evaluation, instantly returning connection instances to the pool.
- **Go Core Alert Idempotency**: Wired a guard condition checking for active student suspicion events before emitting new alerts, eliminating high-volume duplicate notifications.
- **Go Core Auth Hardening**: Added teacher active validation (`is_active` DB status) within Go Core WebSocket JWT authorization flow.
- **Go DNS Ingestion Latency**: Shifted active O(N) mutex-controlled cache sweep tasks to standard background loop cleaners and configured parallel asynchronous batch sending of DNS logs.
- **Android VPN Consent Flow**: Restructured VpnService auto-start routines and consent dialog checks using `startForegroundService` to eliminate permission bypass scenarios.
- **Dashboard WebSocket Leaks**: Relocated real-time subscriptions to top-level setup lifecycle scripts across Home, Alerts, StudentDetail, and DeviceDetail dashboard views to avoid lingering connections on route changes.
- **Dashboard UI Graceful Failure**: Added full `try/catch/finally` hooks to the `load()` wrapper in token configuration views, preventing perpetual spinner animations on connection errors.
- **Nginx Security CSP**: Stripped `'unsafe-inline'` policies from the primary `script-src` Nginx header to prevent potential cross-site scripting vectors.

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
