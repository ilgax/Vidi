# Vidi - Student Device Monitor

Open-source DNS-level student device monitoring for coaching and tutoring environments. ~80 students, iPads and Android. DNS logging, VPN detection, MDM enrollment, remote device lock, real-time teacher dashboard with WebSocket push alerts.

## Quick Start (Dev)

```bash
# 1. Clone and env
cp docs/.env.example .env
# Fill in SECRET_KEY, DNS_API_KEY, DEV_PASSWORD (see docs/.env.example)

# 2. Start services
docker compose up -d --build

# 3. Dashboard (separate terminal)
cd dashboard && npm install && npm run dev
```

**Local Ports:** Dashboard `:5173`, Admin API `:8001`, Core API `:8002`, DNS Proxy `:8054`, NanoMDM `:9000`, Postgres `:5433`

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
| [`docs/CHANGELOG.md`](docs/CHANGELOG.md) | Version changelog |
| [`docs/.env.example`](docs/.env.example) | Environment variable reference |

## License

AGPL-3.0
