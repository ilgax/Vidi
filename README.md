# Vidi — Student Device Monitor

Open-source DNS-level student device monitoring for coaching and tutoring environments. ~80 students, iPads. DNS logging, VPN detection, MDM enrollment, real-time teacher dashboard with push alerts.

## Quick Start (Dev)

```bash
# 1. Clone and env
cp .env.example .env
# Fill in SECRET_KEY, DNS_API_KEY, DEV_PASSWORD (see .env.example)

# 2. Start services
docker compose up -d --build

# 3. Dashboard (separate terminal)
cd dashboard && npm install && npm run dev
```

**Local Ports:** Dashboard `:5173`, Admin API `:8001`, Core API `:8002`, DNS Proxy `:8054`, Postgres `:5433`

## Architecture

| Component | Tech | Path |
|-----------|------|------|
| **vidi-admin** | Python / FastAPI | `services/admin` |
| **vidi-core** | Go (High-perf ingestion) | `services/core` |
| **vidi-dns** | Go DoH Proxy | `services/dns` |
| **vidi-mdm** | NanoMDM (Go) | `services/mdm` |
| **Dashboard** | Vue 3 + Tailwind v4 | `dashboard` |
| **Android App**| Kotlin / Compose | `android` |

## Deployment (Production)

Vidi is designed to be built in CI and deployed via Docker.

1.  **Release**: Create a git tag (e.g. `v0.4.0`) and push to GitHub.
2.  **Build**: GitHub Actions will build production Docker images and push them to GHCR.
3.  **Deploy**: On your VM, run:
    ```bash
    docker compose pull && docker compose up -d
    ```

## License

AGPL-3.0 — see [LICENSE](LICENSE) for details.
