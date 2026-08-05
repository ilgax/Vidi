# Production deployment

Vidi deploys only release tags. A `vX.Y.Z` tag builds the six GHCR images, then the GitHub `production` environment uploads a minimal deployment bundle and deploys the matching immutable image tags. It never pulls the TimescaleDB image during an application release.

## One-time server setup

On the production server, create a dedicated non-root deploy user with access to Docker, then create `/opt/vidi` owned by that user. The server does not need a Git checkout or GitHub repository access. Keep only these production-only runtime files there:

- `.env`
- `fcm_credentials.json`
- `certs/vidi_ca.crt`
- `certs/vidi_ca.key`
- the Let's Encrypt directory mounted by Compose

Core runs as UID/GID `65534` (nobody) and reads `fcm_credentials.json` through a
read-only bind mount. Compose pins every application service to an explicit
non-root identity: `65534:65534` for admin, core, dns, mdm, and mdm-init;
`101:101` for the nginx proxy; `1000:1000` for the backup job; and root
(`0:0`) only for the one-shot `cert-init` container that must chmod/chown the
Let's Encrypt directory. Keep the credential owned by root, readable by that
group, and inaccessible to other users:

```bash
sudo chown root:65534 /opt/vidi/fcm_credentials.json
sudo chmod 640 /opt/vidi/fcm_credentials.json
```

The deploy user needs permission to pull the private GHCR packages. Log in once as that user with a GitHub fine-grained personal access token limited to read-only `Packages` access:

```bash
docker login ghcr.io
```

The server needs Docker Engine, Docker Compose v2 with `docker compose up --wait`, Bash, and `flock` (normally provided by `util-linux`). GitHub Actions uploads `docker-compose.yml` and the deployment script for every release.

## GitHub setup

Create protected environments named `production`, `signed-apk-acceptance`, and `release-publication` in the repository settings. Require separate reviewers for production deployment and public release publication. Store these production environment secrets:

| Secret | Value |
| --- | --- |
| `PRODUCTION_HOST` | Production server hostname or IP |
| `PRODUCTION_USER` | Dedicated deploy username |
| `PRODUCTION_SSH_KEY` | Private key for that user |
| `PRODUCTION_HOST_FINGERPRINT` | SSH host key SHA-256 fingerprint |

Configure these as repository Actions secrets, not production environment secrets: `android-build` consumes them before any environment job or approval.

| Repository secret | Purpose |
| --- | --- |
| `ANDROID_GOOGLE_SERVICES_JSON_BASE64` | Firebase Android configuration input |
| `ANDROID_KEYSTORE_BASE64` | Release keystore input |
| `ANDROID_KEYSTORE_PASSWORD` | Release keystore password |
| `ANDROID_KEY_ALIAS` | Release signing key alias |
| `ANDROID_KEY_PASSWORD` | Release signing key password |
| `ANDROID_RELEASE_CERT_SHA256` | Registered release certificate SHA-256 fingerprint |

Get the host fingerprint from a trusted administrator or, when provisioning the server, with:

```bash
ssh-keyscan -t ed25519 your-server.example | ssh-keygen -lf - -E sha256
```

Do not omit the fingerprint: it prevents the CI job from accepting an unexpected SSH host.

## Release and rollback

Use the deployment script for every production service recreation. Plain
`docker compose up` does not load `.deploy/image-tag.env`; it falls back to
`VIDI_IMAGE_TAG=latest` and can combine an old image with the release Compose
file. For diagnostics that require Compose, export the active release tag
first:

```bash
export VIDI_IMAGE_TAG="$(sed -n 's/^VIDI_IMAGE_TAG=//p' .deploy/image-tag.env)"
docker compose ps
```

```bash
git tag vX.Y.Z
git push origin vX.Y.Z
```

For v1.0.15, the only publishable tag is `v1.0.15`; the APK carries version name `1.0.15`, version code `1015`, and Android 13/API 33 minimum. The workflow verifies the signed APK and Firebase package, publishes immutable semver/SHA image tags, deploys, and runs public smoke checks. On private-repository plans without required-reviewer protection, the workflow checksum-verifies the APK but does not publish a GitHub Release. After installing and testing that exact artifact on API 33 and API 35 devices, publish it manually with its recorded checksum; deployment never counts as device acceptance.

pre-deploy backup: before approving `production`, create and verify a fresh encrypted database backup and record its snapshot ID. Do not approve a deployment without a recoverable backup, a matching release tag, and a registered signing certificate.

If health checks fail, the deployment script returns containers to the preceding tagged release and restores the database revision only when it can prove the target is safe. To intentionally roll back server code, re-run deployment for the older tag. APK rollback is forward-only: Android does not accept a lower version code, so ship and distribute a newer repair APK; do not attempt to downgrade an installed `1.0.15` APK.

## Public domains, WebAuthn, and edge settings

Production uses these exact public contracts:

| Contract | Value |
| --- | --- |
| Dashboard and Android API | `https://panel.umitylmz.com` |
| MDM profile and NanoMDM host | `https://mdm.umitylmz.com` |
| WebAuthn `RP_ID` | `panel.umitylmz.com` |
| WebAuthn `RP_ORIGIN` | `https://panel.umitylmz.com` |
| Admin `CORS_ORIGINS` | `https://panel.umitylmz.com` |
| Browser WebSocket origin | `https://panel.umitylmz.com` |
| Browser WebSocket URL | `wss://panel.umitylmz.com/api/ws` |
| Core `WS_ALLOWED_ORIGINS` | `https://panel.umitylmz.com` |
| Certificate live directory | `/etc/letsencrypt/live/panel.umitylmz.com` |

Compose supplies the production Core default `WS_ALLOWED_ORIGINS=https://panel.umitylmz.com`. Core rejects browser origins when the allow-list is unset; `scripts/dev.ps1` explicitly supplies the two localhost origins for development.

Create explicit DNS records for both hosts pointing to the production origin. The Cloudflare wildcard redirect must exclude both `panel.umitylmz.com` and `mdm.umitylmz.com`; do not rely on the wildcard redirect for either host. Use TLS mode **Full (strict)**, enable WebSockets, and configure the API, WebSocket, DoH (`/dns-query`), and health routes as uncached. The Nginx configuration emits `Cache-Control: no-store` and disables proxy caching for these production paths.

`panel.umitylmz.com` may use Cloudflare proxying. Nginx restores `CF-Connecting-IP` only from Cloudflare's published proxy ranges before applying rate limits or forwarding requests to Core, so device VPN scoring uses the visitor address rather than a Cloudflare ASN. Keep `mdm.umitylmz.com` DNS-only because its MDM client-certificate flow must terminate at the origin. When Cloudflare publishes changed ranges, update `services/proxy/vidi.conf` from <https://www.cloudflare.com/ips/> before deployment.

The hostname migration invalidates the old browser origin for WebAuthn. Operators must ask every teacher to sign in with their password at the new panel, register a new passkey, and only then remove the old passkey; existing passkeys are not silently portable across origins.

Before public APK publication, register package `dev.ilgax.vidi` and the exact release certificate SHA-256 fingerprint with Android Developer Console full distribution. Back up the signing keystore and recovery material in the protected key store, verify that the signing certificate remains valid beyond 2033-10-22, and test the registered certificate against the APK emitted by the workflow.
