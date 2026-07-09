# Production deployment

Vidi deploys only release tags. A `vX.Y.Z` tag builds the six GHCR images, then the GitHub `production` environment connects to the server and deploys the matching immutable image tags. It never pulls the TimescaleDB image during an application release.

## One-time server setup

On the production server, create a dedicated non-root deploy user with access to Docker, then clone this repository at `/opt/vidi`. Keep the production-only files outside Git in that checkout:

- `.env`
- `fcm_credentials.json`
- `certs/vidi_ca.crt`
- `certs/vidi_ca.key`
- the Let's Encrypt directory mounted by Compose

The deploy user needs read access to the repository's `origin` remote so the deploy script can fetch release tags. For a private repository, add a read-only deploy key to the repository and configure that key for the server's Git remote.

It also needs permission to pull the private GHCR packages. Log in once as the deploy user with a GitHub fine-grained personal access token limited to read-only `Packages` access:

```bash
docker login ghcr.io
```

Run one initial deployment from the server after the files are in place:

```bash
cd /opt/vidi
bash ./deploy/production/deploy.sh vX.Y.Z
```

The server needs Docker Engine, Docker Compose v2 with `docker compose up --wait`, Git, Bash, and `flock` (normally provided by `util-linux`).

## GitHub setup

Create an environment named `production` in the repository settings. Add required reviewers there if production releases need approval. Store these environment secrets:

| Secret | Value |
| --- | --- |
| `PRODUCTION_HOST` | Production server hostname or IP |
| `PRODUCTION_USER` | Dedicated deploy username |
| `PRODUCTION_SSH_KEY` | Private key for that user |
| `PRODUCTION_HOST_FINGERPRINT` | SSH host key SHA-256 fingerprint |

Get the host fingerprint from a trusted administrator or, when provisioning the server, with:

```bash
ssh-keyscan -t ed25519 your-server.example | ssh-keygen -lf - -E sha256
```

Do not omit the fingerprint: it prevents the CI job from accepting an unexpected SSH host.

## Release and rollback

```bash
git tag vX.Y.Z
git push origin vX.Y.Z
```

The workflow deploys after the images finish publishing. It uses `X.Y.Z`, not `latest`, and serializes production deployments. If health checks fail, it returns the checkout and containers to the preceding tagged release. To intentionally roll back, re-run the deployment script on the server with that older tag, or re-run the release deployment for that tag.
