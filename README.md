# Vidi - Student Device Monitor

Open-source DNS-level student device monitoring for coaching and tutoring environments. ~80 students, iPads and Android. DNS logging, VPN detection, MDM enrollment, remote device lock, real-time teacher dashboard with WebSocket push alerts.

> **Device lock reality check:** On unmanaged Android devices the Vidi lock is **best-effort screen pinning** delivered over an alerting full-screen intent — it is not a hard enforcement boundary. A determined user can exit the lock with the system unpin gesture/PIN, and app uninstall, force-stop, or reboot into safe mode defeats it. On iOS it uses the native MDM `DeviceLock` command instead. Treat Vidi lock as a monitoring-and-nudging control; hard lockdown requires full MDM/device-owner provisioning.

## Quick Start (Dev)

```powershell
.\scripts\dev.ps1 init
.\scripts\dev.ps1 up
```

The isolated Day 2 stack serves the Dashboard on `http://localhost:5173` and
the development API gateway on `http://localhost:8000`. Android emulators reach
the gateway through `http://10.0.2.2:8000`. See
 [`docs/android-day2-demo.md`](docs/android-day2-demo.md) for the acceptance flow
 and safe cleanup, then
 [`docs/android-day3-hardening.md`](docs/android-day3-hardening.md) for permission
 and offline-command recovery, then
 [`docs/android-day4-5-screen-time-categories.md`](docs/android-day4-5-screen-time-categories.md)
 for on-demand screen time and category policy. Development secrets live only in the ignored `day2.env`;
these commands do not read or mutate the production `.env`.

## Architecture

| Component | Tech | Role |
|-----------|------|------|
| **vidi-admin** | Python / FastAPI | Auth (JWT + Passkey/WebAuthn), CRUD (students, tokens, schedules, dns), lock image uploads, audit trail |
| **vidi-core** | Go 1.24 | Full data plane — DNS ingestion, MDM webhooks, background monitoring, WebSocket hub, FCM push, and Tier 1 Admin CRUD (devices, blocks, alerts, maintenance, enrollment) |
| **vidi-dns** | Go DoH Proxy | Student device DNS forwarding + domain blocking |
| **vidi-mdm** | NanoMDM (Go) | Apple MDM protocol handler |
| **vidi-proxy** | Nginx | Reverse proxy with A+ security headers, baked-in Dashboard |
| **vidi-backup** | Rclone / R2 | Daily automated Postgres dumps to Cloudflare R2 |
| **Dashboard** | Vue 3 + Tailwind v4 | Teacher real-time panel |
| **Android App** | Kotlin / Compose | Student device agent with QR enrollment, VPN auto-start |

## Deployment (Production)

Pushing a release tag (for example `v0.6.0`) builds the six GHCR images and deploys that exact version automatically after the protected `production` GitHub Environment approves it. Production receives only a small deployment bundle and the GHCR images—not the application source. The deployment waits for health checks and rolls back to the prior release tag when the update cannot become healthy. See [`docs/production-deployment.md`](docs/production-deployment.md) for the one-time server and GitHub setup.

## CI / Workflows

| Workflow | File | Purpose |
|----------|------|---------|
| **Lint** | `lint.yml` | ruff + mypy (Python), golangci-lint (Go), path-filtered |
| **Tests** | `test.yml` | pytest (Python), go test (core + dns), path-filtered |
| **Build** | `build.yml` | Dashboard typecheck + build + artifact, Docker build verify (6 images) |
| **Release** | `release.yml` | Android APK build + GitHub Release, Docker build & push to GHCR (tags only) |

## Documentation

| Doc | Description |
|-----|-------------|
| [`docs/vidi_technical_docs.md`](docs/vidi_technical_docs.md) | Full technical documentation |
| [`docs/android_v1_plan.md`](docs/android_v1_plan.md) | Android app implementation |
| [`docs/android-day2-demo.md`](docs/android-day2-demo.md) | Repeatable Android emulator demo |
| [`docs/android-day3-hardening.md`](docs/android-day3-hardening.md) | Android protection health and command recovery |
| [`docs/android-day4-5-screen-time-categories.md`](docs/android-day4-5-screen-time-categories.md) | On-demand Android screen time and DNS category filtering |
| [`docs/CHANGELOG.md`](docs/CHANGELOG.md) | Version changelog |
| [`docs/.env.example`](docs/.env.example) | Environment variable reference |

## License

AGPL-3.0
