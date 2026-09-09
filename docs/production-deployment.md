# Production deployment

For self-hosted CI hosts, see [Runner disk-pressure protection](runner-maintenance.md)
for the standalone watchdog installation and optional `RUNNER_HEALTH_AUTH_KEY`.

Vidi deploys only release tags. A `vX.Y.Z` tag builds the six GHCR images, then the GitHub `production` environment uploads a minimal deployment bundle and deploys the matching immutable image tags. It never pulls the TimescaleDB image during an application release.

## One-time server setup

On the production server, create a dedicated non-root deploy user with access to Docker, then create `/opt/vidi` owned by that user. The server does not need a Git checkout or GitHub repository access. Keep only these production-only runtime files there:

- `.env`
- `.deploy/image-tag.env` (written by the release deployment and consumed by operational backup jobs)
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

The server needs Docker Engine, Docker Compose v2 with `docker compose up --wait`, Bash, GNU `timeout` (coreutils), and `flock` (normally provided by `util-linux`). GitHub Actions uploads `docker-compose.yml` and the deployment script for every release. A first installation must provision the PostgreSQL image locally; application releases use `--pull never --no-recreate` for PostgreSQL.

Generate `DNS_PROXY_AUTH_KEY` once with `openssl rand -hex 32` and store it only
in `/opt/vidi/.env`. Compose injects the same high-entropy value into nginx and
the private DNS service. The production iOS `/dns-query` route sends the value
alongside its mTLS certificate assertion; DNS rejects certificate headers from
any caller that cannot prove this internal proxy credential. The panel DoH route
clears all certificate assertion headers and cannot use this internal path.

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

The separate Play AAB upload key is configured independently; its certificate
must be provided as `ANDROID_PLAY_UPLOAD_CERT_SHA256` and is never compared to
the direct APK certificate.

Get the host fingerprint from a trusted administrator or, when provisioning the server, with:

```bash
ssh-keyscan -t ed25519 your-server.example | ssh-keygen -lf - -E sha256
```

Do not omit the fingerprint: it prevents the CI job from accepting an unexpected SSH host.

## Release and rollback

Use the deployment script for every production service recreation. Plain
`docker compose up` does not load `.deploy/image-tag.env`; it uses the local
development convenience default and can combine a mutable image with the
release Compose file. For production diagnostics and all recovery/watchdog
operations, load the active release tag first and never substitute `latest`:

```bash
export VIDI_IMAGE_TAG="$(sed -n 's/^VIDI_IMAGE_TAG=//p' .deploy/image-tag.env)"
docker compose ps
```

```bash
git tag vX.Y.Z
git push origin vX.Y.Z
```

The authoritative production version is the `vMAJOR.MINOR.PATCH` Git tag. The release workflow strips the leading `v`, calculates `versionCode` as `major×1000 + minor×100 + patch`, and injects both values into every Android release build through `VIDI_VERSION_NAME` and `VIDI_VERSION_CODE`. Do not manually bump the Gradle version for each Vidi release: the checked-in `1.1.1`/`1101` values are local-development fallbacks only. For example, tag `v1.1.2` produces Android version name `1.1.2` and version code `1102`; the finished APK and AAB are verified against those tag-derived values. Manual dispatches supply the `version` input instead. The workflow verifies the signed APK and Firebase package, publishes immutable semver/SHA image tags, deploys, and runs public smoke checks. On private-repository plans without required-reviewer protection, the workflow checksum-verifies the APK but does not publish a GitHub Release. After installing and testing that exact artifact on API 33, API 35, and API 36 devices, publish it manually with its recorded checksum; deployment never counts as device acceptance.

After the Compose health gate succeeds, `deploy.sh` stores only the active
application release, image tag, and database revision. It does not write
Android metadata. The server deployment and Play Internal Testing publication
run as parallel release branches; `finalize-android-release.sh` advances the
Android latest release and canonical version code only after Play publication
succeeds, the production deployment's public smoke checks succeed, and the
server's active-release tracking matches the requested tag.
If Play publishing is disabled, production deployment remains possible but the
Android latest value stays at the last known Play-installable release. No
Android version values belong in the production `.env`. The dev-only dashboard
control changes only the minimum supported version at runtime; Core reads it on
each device-policy request, so changing the minimum does not restart or
recreate Core.

### Play rollout policy

`v1.1.0` is the direct-APK release: signed APK plus production backend plus
iOS MDM, with **no Google Play publication**. Google Play distribution is an
**opt-in**, not a version or tag-specific behavior: the release workflow runs
the Play AAB lane for any tagged release only after the repository variable
`PLAY_PUBLISH_ENABLED` is set to `true` and the Play credentials are
configured. Today no release publishes (including v1.1.0, v1.1.1, and v1.1.2); when the
Play Console bootstrap and credentials are ready, set the variable and the
next release publishes in parallel with production deployment. Finalization
waits for Play publication and the deployment's public smoke gate; if either
fails, the server version may remain deployed, but an unpublished or
publicly unhealthy version cannot become the Android latest policy value.

pre-deploy backup: before approving `production`, create and verify a fresh encrypted database backup and record its snapshot ID. Do not approve a deployment without a recoverable backup, a matching release tag, and a registered signing certificate.

If health checks fail, the deployment script returns containers to the preceding tagged release and restores the database revision only when it can prove the target is safe, as described below. Android latest metadata is not part of application rollback; a failed deployment cannot change it. An intentional server rollback must also use a compatible release and this deployment script. APK rollback is forward-only: Android does not accept a lower version code, so ship and distribute a newer repair APK; do not attempt to downgrade an installed `1.1.2` APK.

### Automated iOS compliance cutover

Before tagging the next release, provision `IOS_COMPLIANCE_ACTIVE_KEY` and
`IOS_COMPLIANCE_KEYS` in the protected production `.env`, keeping every retained
version and its original key material. The JSON keyring maps version names to
standard-base64 32-byte AES keys. Deployment never generates, replaces or logs
these values. Retained enrollment key-version availability is checked again at
Core worker startup. Keep the separately protected key backup and the required
verified database backup available for recovery.

The locked deployment path now enforces:

1. Validate tag/Compose and record the live Admin database revision, then pull
   all application images while the current stack remains available.
2. Verify the target Core image's `observation-v1` compatibility label and run
   its worker-free `--compliance-preflight` (60-second limit). Check the previous
   Core image's label for rollback eligibility and prepare certificates.
3. Stop Core and NanoMDM with a 30-second shutdown limit. PostgreSQL remains up;
   ending old sessions is essential because changing a role's timezone default
   cannot normalize a running writer's `TIMESTAMP WITHOUT TIME ZONE` values.
4. Start Admin alone; its entrypoint completes Alembic before Uvicorn. Wait for
   Admin health. Run the updated mdm-init as a foreground one-shot and require
   its successful exit, establishing the UTC role default, restricted result
   view and immutable `compliance_clock_started_at` marker.
5. Start NanoMDM with the explicit `timezone=UTC` DSN and wait for health. Only
   then start Core, whose serialized internal migrations run before workers,
   and wait for Core health.
6. Reconcile Admin/MDM/Core/DNS/proxy with the complete application health gate
   and no dependency traversal that could restart initializers. Read the final
   database revision; persist image-tag, revision and active-release receipts;
   install the existing backup runtime and clear `.deploy/recovery-required`.

Each initializer and Admin/MDM/Core/full health gate is bounded at 180 seconds;
timed-out initializers are explicitly stopped. Preparation failure leaves the
old application writers running. The writer cutover can interrupt DNS-backed
functionality: it does not promise zero downtime. All future deploys and retries
reuse this boundary; mdm-init preserves an existing clock marker, view upgrades
are additive, and Core's ledger does not regenerate seeds, generations or history.

At **Admin migration**, **mdm-init**, **MDM health**, or **Core health** failure,
the script collects diagnostics and stops cutover containers. Automatic rollback
requires the previous Core image's explicit
`io.vidi.compliance-deployment-contract=observation-v1` label. Only release bundles
with immutable observation timestamps, retained additive compliance/Alerts state
and the worker-free preflight may carry it. Unmarked/unavailable previous images
(including pre-fix releases) are refused: the script exits 70 with manual
recovery instructions and leaves writers stopped. The target image is checked
before preflight as well, so an old binary cannot ignore the flag and start workers.

For a marked compatible previous release, rollback restores the captured Admin
revision if necessary, completes the **new release's** mdm-init while writers
are stopped, then restores previous images behind Admin, MDM, Core and full
health gates. A failed/unknown revision, downgrade, initializer or rollback
health gate prevents further startup. The new UTC DSN/default, marker, Core
additive schema, encrypted seeds, all key versions, queue/results, incidents,
watermarks, delivery receipts and Alerts v2 fences must remain intact.

`.deploy/recovery-required` records the interrupted target; existing successful
release receipts are not a claim that the stopped stack is healthy. Recover by
deploying a corrected marked release through this script, retaining the runtime
configuration and data. Do not downgrade to an earlier acceptance-time projector,
rerun an older mdm-init, reset the marker, or clear queues to make a rollback
work. No manual Core/NanoMDM stop is needed on the normal deployment path.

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

## Apple MDM activation (APNs push certificate)

iOS device management is dormant until the APNs MDM push certificate is provisioned. While `MDM_PUSH_TOPIC` is blank in `.env`, the profile endpoint returns `503` ("MDM push topic is not configured") — the combined `.mobileconfig` is never handed out in a silently-degraded state. `-retro` is also disabled so certificate-authorization associations can only be created at `Authenticate` time, never retroactively against an existing enrollment.

### Signed enrollment profiles

Core returns the combined `.mobileconfig` as DER-encoded CMS `SignedData` with
the XML plist as attached content. The signer is the leaf certificate from the
publicly trusted TLS identity synchronized by `cert-init`, not `vidi_ca.crt` or
`vidi_ca.key`; the Vidi CA remains only the issuer of the device identity inside
the PKCS#12 payload and is not a trusted outer-profile signer.

Core reads the signer on each profile request from
`/app/profile-signer/fullchain.pem` and `/app/profile-signer/privkey.pem`, which
are provided by the read-only `proxy_tls` volume. `cert-init` keeps both files
owned by UID `101`, group `65534`, and mode `0440`, allowing the unprivileged
proxy and Core to read them without making the private key world-readable.
Certificate renewal replaces the files atomically; subsequent profile requests
automatically use the renewed signer without a Core restart. Missing, invalid,
expired, or mismatched signer material returns `503` and never falls back to an
unsigned XML profile.

After deploying the Legacy PKCS#12 compatibility fix, create a **new enrollment
token and profile** for device testing. An old unused token may already have a
Modern-encoded `identity_p12` cached in the database and is intentionally not
rewritten by deployment.

### Preconditions

- The NanoMDM container is healthy and its schema matches `v0.9.0` (verified by Compose healthcheck).
- `NANOMDM_API_KEY` and `NANOMDM_WEBHOOK_KEY` are set.
- The MDM push certificate `.pem` plus its **unencrypted** private key are in `/etc/vidi/secrets/apns/` on the server (protect with `600 root:root`).
- Outbound TCP 2197 to `api.push.apple.com` is allowed. Confirm with the exact verified TLS 1.3 connection from the server before installing.

### Install the push certificate

NanoMDM stores the cert in its own PostgreSQL `push_certs` table, so nothing needs to be mounted into the container permanently. Upload the PEM certificate and unencrypted PEM private key concatenated together to `PUT /v1/pushcert` using Basic auth (`nanomdm` / `NANOMDM_API_KEY`):

```bash
cd /etc/vidi/secrets/apns
curl -u "nanomdm:${NANOMDM_API_KEY}" -T <(cat MDM__Certificate.pem MDM__Certificate.key) \
  http://127.0.0.1:9000/v1/pushcert
```

Send it through the Compose network from the server, or expose NanoMDM temporarily. The response returns the profile topic:

```json
{
  "topic": "com.apple.mgmt.External.…",
  "not_after": "…"
}
```

Record `topic` — it is the exact value required in `.env`. If the key is encrypted or the pair mismatches, NanoMDM returns `400` with a JSON error; fix the files and retry. Re-uploading the same topic renews the cert in place (NanoMDM increments `stale_token` so running instances reload it).

### Activate

1. Put the returned `topic` into `/opt/vidi/.env` as `MDM_PUSH_TOPIC=com.apple.mgmt.External.…`.
2. Recreate only Core with the pinned release tag (never `latest`):

```bash
cd /opt/vidi
export VIDI_IMAGE_TAG="$(sed -n 's/^VIDI_IMAGE_TAG=//p' .deploy/image-tag.env)"
docker compose up -d --no-deps --force-recreate core
docker compose ps core
```

3. Verify the profile now carries the topic: with a live enrollment token, request the profile and confirm the `Topic` string equals the one from `PUT /v1/pushcert`.

### Verify push and lock end-to-end

- Enroll a real iPad/iPhone (Settings → General → VPN & Device Management → install profile).
- Confirm the device appears in the dashboard and `TokenUpdate`/`Connect` heartbeats arrive.
- Poke: `curl -u "nanomdm:${NANOMDM_API_KEY}" -X PUT http://127.0.0.1:9000/v1/push/<enrollment-id>` — NanoMDM returns an `EnqueueResult` JSON containing `PushResult` with an APNs `Id` on success. A missing certificate returns a non-2xx `PushError`; do not proceed until it returns 2xx.
- Issue a teacher lock from the dashboard: the endpoint responds `202` with `command_delivery: pending_reconciliation` because NanoMDM enqueues the `DeviceLock` plist and delivery completes on the device's next check-in. Confirm the device actually locks.

### Lock semantics and rollback

iOS lock on an unsupervised device is irreversible: there is no remote `ClearPasscode` (supervised-only) and Vidi does not implement `UnlockToken`. Unlocking clears `devices.locked_until` server-side so the next check-in reports unlocked; the passcode screen itself must be cleared by the user. To deactivate MDM entirely, unset `MDM_PUSH_TOPIC` in `.env` and recreate Core; enrolled devices stop receiving pushes (polling continues) and the profile endpoint fails closed again. Disabling also leaves existing enrollments intact — NanoMDM keeps pushing only if the certificate row is deleted from `push_certs`.
