# Vidi — Student Device Monitor

Open-source DNS-level student device monitoring for coaching and tutoring environments. ~80 students, iPads. DNS logging, VPN detection, MDM enrollment, real-time teacher dashboard with push alerts.

## Quick Start (Dev)

```bash
# 1. Clone and env
cp .env.example .env
# Fill in SECRET_KEY, DNS_API_KEY, DEV_PASSWORD (see .env.example)

# 2. Start services
docker-compose up -d --build

# 3. Dashboard (separate terminal)
cd dashboard && npm install && npm run dev

# 4. Login
# Open http://localhost:5173 → username: dev, password: (DEV_PASSWORD from .env)
```

**Ports:** Dashboard `:5173`, Backend `:8001`, DNS `:8054`, Postgres `:5433`

## Architecture

| Component | Tech | Port |
|-----------|------|------|
| Backend API | FastAPI + SQLAlchemy async | 8000 |
| Dashboard | Vue 3 + Tailwind v4 + PWA | 5173 |
| MDM Engine | NanoMDM (Go) | 9000 |
| DNS Proxy | Go DoH server + caching | 8053 |
| Database | PostgreSQL 16 | 5432 |
| Reverse Proxy | Nginx + Let's Encrypt | 443 |

```
iOS Device (DNS DoH) → dns-plugin → Backend → PostgreSQL
iOS Device (MDM)     → nginx → NanoMDM → Backend (webhook)
Browser (Dashboard)  → nginx → Vue SPA → Backend API → PostgreSQL
```

## Key Features

- **DNS-level monitoring** — DoH proxy captures domain queries per device, root-domain normalised, 5-min deduplication
- **Response caching** — In-memory DNS cache keyed by (domain, type), TTL-capped at 5 min
- **Auto-enrollment** — DNS queries from pre-assigned `pre_device_id` create the device row automatically
- **Profile removal detection** — `CheckOutWhenRemoved: True` fires immediately, no grace period wait
- **Multi-signal suspicion scoring** — IP type, country, ASN, DNS silence, prior alerts → score + alert + FCM push
- **Passkey/WebAuthn auth** — Teachers/devs sign in with biometrics (no password sharing)
- **Real-time dashboard** — WebSocket push for DNS logs and alerts, installable as PWA on Android tablet
- **Error tracking** — Sentry on backend (Python), frontend (Vue), and DNS proxy (Go)
- **Rate limiting** — Login 5/min, teacher routes 100/min, enrollment 10/min (slowapi)
- **Device identity certs** — Per-device RSA-2048 cert (SignMessage: True) prevents replay attacks

## Detection Signals

| Signal | Default Score | Source |
|--------|--------------|--------|
| Datacenter ASN | +3 | ipapi.is |
| VPN provider | +3 | ipapi.is |
| Foreign country | +4 | ipapi.is |
| Foreign residential | +2 | ipapi.is |
| DNS silence (during schedule) | +2 | dns_logs |
| Prior unresolved alert | +1 | alerts |

Alert threshold: score ≥ 4 (env: `ALERT_THRESHOLD`). FCM push: score ≥ 6 (env: `FCM_THRESHOLD`).

## Project Layout

```
vidi/
├── backend/          FastAPI (Python 3.12)
│   ├── app/
│   │   ├── routers/  auth, dev, dns, mdm, student, teacher
│   │   ├── models/   user, device, dns_log, alert, block_rule, enrollment_token
│   │   ├── services/ alert, cert, monitor, ip_intel
│   │   ├── core/     security, permissions, limiter, ws_manager
│   │   └── schemas/
│   ├── alembic/      DB migrations
│   └── tests/        39 unit tests (pytest)
├── dashboard/        Vue 3 + Vite + PWA
│   └── src/views/    9 views (Dashboard, Students, Devices, Metrics, ...)
├── dns-plugin/       Go DoH proxy + caching
├── nanomdm/          NanoMDM Dockerfile (v0.9.0)
├── nginx/            Nginx config + Let's Encrypt
├── docs/             Full technical docs
├── docker-compose.yml
└── .env.example      All 25+ settings documented
```

## Environment Variables

See `.env.example` for all settings with [REQUIRED]/[SECRET]/[OPTIONAL] markers. Key ones:

| Variable | Purpose | Default |
|----------|---------|---------|
| `DATABASE_URL` | Postgres connection | `postgresql+asyncpg://vidi:pass@postgres:5432/vidi` |
| `SECRET_KEY` | JWT signing key | (required) |
| `DNS_API_KEY` | Shared secret for dns-plugin | (required, refuses empty) |
| `DEV_PASSWORD` | Dev account password | (set on first startup) |
| `EXPECTED_COUNTRY` | Country for IP scoring | `TR` |
| `ALERT_THRESHOLD` | Score to create alert | `4` |
| `FCM_THRESHOLD` | Score to send FCM push | `6` |
| `MDM_PUSH_TOPIC` | APNS topic (optional) | (APNS disabled if empty) |

## Roles & Permissions

| Role | Access |
|------|--------|
| **dev** | Full access, impersonate any user, metrics dashboard |
| **teacher** | Own students only — create/manage students, view logs, set blocks/schedules |
| **student** | Read-only — own DNS logs, device status |

Hierarchy: `dev → teacher → student` (via `users.created_by` chain).

## Tests

```bash
# Backend unit tests (39 passing)
cd backend && python -m pytest tests/ -v

# DNS plugin tests (14 passing)
cd dns-plugin && go test ./... -v
```

## Docs

- [Full Technical Documentation](docs/vidi_technical_docs.md) — architecture, schema, security, bypass analysis
- [Android v1 Plan](docs/android_v1_plan.md) — Kotlin app for QR enrollment + heartbeat
- [Kill Switch Plan](docs/kill_switch_plan.md) — API blocking for suspicion threshold

## License

AGPL-3.0 — see [LICENSE](LICENSE) for details.
