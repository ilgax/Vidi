# Vidi v1 — Technical Documentation

> 見張る (miharu) — to keep watch, to stand guard

## 1. Project Overview

Vidi is an open-source student device monitoring platform built for coaching and tutoring environments. It provides DNS-level activity logging, device heartbeat monitoring, and remote management through a hybrid architecture designed for low-latency performance and high reliability.

### Core Principle

Deterrence through detection. Vidi makes bypass attempts (VPNs, profile removals) visible and socially costly, operating within the constraints of personal unsupervised devices.

---

## 2. System Architecture

Vidi follows a **Service-Oriented Architecture** split by traffic frequency:

| Component | Technology | Role |
|-----------|-----------|------|
| **Core Service** | Go | Full data plane & Tier 1 API — DNS ingestion, MDM webhooks, device monitoring, suspicion scoring, WebSocket push, FCM push, and admin CRUD (devices, blocks, alerts, maintenance, enrollment). |
| **Admin Service**| Python 3.12 | Core Auth (JWT + WebAuthn/Passkey), CRUD (students, tokens, schedules, DNS settings), lock image uploads, audit trail. |
| **DNS Service**  | Go | Standalone DoH proxy for student devices. Directly queries `block_rules` via DB pool for per-device blocking decisions. |
| **MDM Service**  | NanoMDM | Apple MDM protocol handler. |
| **Proxy Service**| Nginx | Reverse proxy with A+ security headers and baked-in Dashboard. |
| **Backup Service** | Rclone / R2 | Automated daily DB dumps to Cloudflare R2. |
| **Database**     | TimescaleDB | High-performance time-series logging + relational storage. |

### Data Plane (Go Core)
All high-frequency, latency-sensitive paths run in the Go **Core** service:
* **Teacher API** — (`/api/teacher/devices`, `/api/teacher/blocks`, `/api/teacher/alerts`, `/api/teacher/maintenance`) and Android enrollment now run entirely in Go.
* **`POST /api/dns/log`** — DNS log ingestion with async IP intelligence lookup
* **`POST /api/mdm/event`** — NanoMDM webhook handler (Authenticate, TokenUpdate, Connect, CheckOut, and MDM command results correlated by CommandUUID)
* **`GET /api/ws`** — WebSocket connections with JWT Bearer token auth and user active-status verification via query param
* **`GET /api/mdm/profile/{token}`** — iOS `.mobileconfig` enrollment profile generation (MDM + managed DoH + PKCS#12 identity in one manually installed profile; `SignMessage` omitted for cert-header auth)
* **Public Fix Issue page** — `GET /fix-issue/{token}` (Web Clip target), `POST /fix-issue/api/jobs`, `GET /fix-issue/api/jobs/{id}` — device-scoped repair workflow for the MDM-installed Vidi Web Clip
* **Teacher iOS endpoints** — `POST /api/teacher/devices/{id}/ios/refresh`, `.../ios/apps/refresh`, `.../ios/reconcile`, `GET .../ios/apps`
* **Background monitor** — 1-minute scan loop: checks device removal timeouts, scores DNS silence, pokes silent devices (iOS APNS via NanoMDM, Android FCM via local Firebase Admin SDK)
* **Scoring engine** — inline on every checkin/DNS-log/MDM-connect: IP type analysis, foreign country detection, DNS silence during active hours, and idempotent prior-alert stacking. Alerts fire in-process, broadcast instantly via WebSocket, and push via Firebase Admin SDK.
* **Device lock/unlock** — iOS: MDM `DeviceLock` command via NanoMDM. Android: FCM silent push via Firebase Admin SDK.

### Remote Management (Locking)
Vidi supports remote locking for both platforms:
*   **Android**: A custom full-screen immersive overlay triggered via FCM silent push from Go core. Supports custom teacher messages and branding images.
*   **iOS**: Native MDM `DeviceLock` command. Forces the device to the system passcode screen immediately.

---

## 3. Database Schema

Tables are managed via **Alembic (Python)** and squashed into a clean `v1_initial` schema for production. The iOS device-management tables are **Core-owned** and created idempotently at Core startup by a versioned migration ledger (`publish_schema_migrations`); the Python models mirror them for tooling/autogenerate stability.

*   **`dns_logs`**: Stored as a **TimescaleDB Hypertable** for 1-year data retention with efficient compression.
*   **`system_settings`**: Stores global flags like **Maintenance Mode**.
*   **`devices`**: Tracks `locked_until` timestamps for remote management.
*   **`mdm_commands`**: one row per NanoMDM command (CommandUUID, purpose, state machine, timestamps, error) for webhook correlation and duplicate suppression.
*   **`mdm_inventory` / `mdm_installed_apps`**: latest on-demand DeviceInformation / InstalledApplicationList snapshots per device.
*   **`mdm_profiles`**: presence, separate Vidi desired revision, and observed Apple payload identity/version per device, derived from valid ProfileList reports.
*   **`repair_tokens` / `repair_jobs`**: Fix Issue capability tokens (hash-indexed, with the active URL recoverable from the latest InstallProfile body) and the repair workflow state machine.
*   **Performance Indexes**: Target indexes on foreign keys (`alerts.device_id`, `block_rules.student_id`, `block_rules.created_by`, `devices.student_id`) to accelerate dashboard loading and monitoring checks.

See [ios-client.md](ios-client.md) for the full server-driven iOS client architecture and the manual first-enrollment verification steps.

---

## 4. Security Architecture

### A+ Web Security
The Nginx proxy is configured for an **A+ rating** on securityheaders.com:
*   **HSTS**: Strict-Transport-Security enforced.
*   **CSP**: Strict Content Security Policy preventing XSS and Clickjacking.
*   **TLS 1.3**: Only modern, secure cipher suites allowed.

### Authentication
*   **Passkeys (WebAuthn)**: Biometric/PIN login for teachers — handled by Python admin.
*   **JWT**: HS256-signed tokens. Used by both Python (HTTP headers) and Go core (WebSocket `?token=` query param). Same `SECRET_KEY`, zero token duplication.
*   **FCM Push**: Firebase Admin Go SDK sends push notifications directly from the core service — no HTTP forwarding to Python needed.

---

## 5. Easter Eggs & ARG Lore

Following the **Wifies ARG** theme, Vidi contains hidden "Archive" entries:
*   **Archive_Watcher_01 (DOOM)**: Accessible on Android via 10 rapid taps on the focus image.
*   **Security Gate**: Access is protected by a fuzzy-matched passphrase: *"whatever you do at the crossroads keep going forward"*.
*   **Engine**: Runs a high-performance WASM port of DOOM with mobile touch controls.

---

## 6. Deployment Workflow

1.  **Tag Release**: `git tag v0.6.0 && git push origin v0.6.0`
2.  **Build**: GitHub Actions builds **6** Docker images and pushes to GHCR.
3.  **Deploy**: 
    ```bash
    docker compose pull
    docker compose up -d
    ```
4.  **Auto-Heal**: Services automatically wait for the database and apply migrations on startup.

---
*Vidi v1 Technical Documentation — May 2026 (updated)*
