# Production deployment

For the CI runner hosts, see [Runner disk-pressure protection](runner-maintenance.md)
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

The server needs Docker Engine, Docker Compose v2 with `docker compose up --wait`, Python 3, Bash, GNU `timeout` (coreutils), and `flock` (normally provided by `util-linux`). GitHub Actions stages a checksummed deployment archive for every release. A first installation must provision the PostgreSQL image locally; application releases use `--pull never --no-recreate` for PostgreSQL.

The release job uploads only into its own `.deploy/incoming/<run>-<attempt>`
directory. `release-bundle.py` verifies the archive digest, exact file allowlist,
per-file hashes, release and commit metadata before activation. It holds both
the shared operations lock and the existing deployment lock through cutover.
The runtime's public deployment files point through one `current-bundle` symlink;
changing that pointer activates a complete immutable bundle. Initial conversion
first snapshots the old files, so interrupted conversion can resume while those
same bytes remain available. Runtime credentials are excluded from the archive.

`.deploy/bundle-attempt.json` and `.deploy/bundle-history/` retain bundle and
deployment outcomes. Preparation failures restore the previous bundle pointer;
failures requiring recovery retain the candidate alongside the existing
`recovery-required` marker. Application rollback and migration compatibility
continue to use the deployment script's existing gates. Archive checksums verify
transport/content integrity; they do not independently establish artifact
provenance, which remains the protected release workflow's responsibility.

Generate `DNS_PROXY_AUTH_KEY` once with `openssl rand -hex 32` and store it only
in `/opt/vidi/.env`. Compose injects the same high-entropy value into nginx and
the private DNS service. The legacy iOS MDM-host `/dns-query` route sends the value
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

Android dev-portal passkeys also need this same release fingerprint in the
production server's `/opt/vidi/.env` as `ANDROID_RELEASE_CERT_SHA256`. It is a
public certificate fingerprint, not private key material. Admin uses it to
publish the RP domain's Digital Asset Links statement and to derive the only
accepted release-app WebAuthn origin. Keep it identical to the repository secret
used by the signed-APK verification job. Play Store installs are signed with
Play's app-signing key instead, so also set `ANDROID_PLAY_APP_SIGNING_CERT_SHA256`
to the SHA-256 shown under Play Console > Test and release > App integrity >
App signing key certificate. Use a separate RP and runtime for debug
signing identities; never add them to production. See
[Developer controls](developer-controls.md) for app association and migration details.

Get the host fingerprint from a trusted administrator or, when provisioning the server, with:

```bash
ssh-keyscan -t ed25519 your-server.example | ssh-keygen -lf - -E sha256
```

Do not omit the fingerprint: it prevents the CI job from accepting an unexpected SSH host.

Set repository Actions variables `PRODUCTION_VIDI_URL` (canonical Vidi/API
origin), `PRODUCTION_PANEL_URL` (alternate dashboard origin) and
`PRODUCTION_MDM_URL`. `PRODUCTION_VIDI_URL` supplies the APK's
`VIDI_API_BASE_URL`, which release builds require to be an explicit HTTPS origin;
`PRODUCTION_PANEL_URL` is smoke-tested as the dashboard and must not redirect to
the canonical host.

The dashboard and its generated Firebase messaging worker share the
`VITE_FIREBASE_*` build configuration, including `VITE_FIREBASE_VAPID_KEY`. Set
the same-named repository Actions variables for releases. Incomplete
configuration disables web messaging; it never falls back to another project.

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

### iOS Network Relay service

Relay is part of the normal production topology: the `relay` service lives in
the base `docker-compose.yml` next to every other service. `deploy/production/deploy.sh`
validates its configuration, pulls the Relay image, recreates it after the rest
of the stack is healthy and includes it in the health gate and rollback, so
production deployments start and update the real H3/QUIC dataplane without a
manual opt-in invocation. Releases before this merge ran Relay as a separate
`vidi-relay` project from `deploy/relay.compose.yml`; rollback to such a release
restores that project and replaces the container, never its data or keys. Required host configuration — `RELAY_DATABASE_URL`,
`RELAY_PUBLIC_IP`, `RELAY_TLS_DIRECTORY`, `RELAY_AUTH_DIRECTORY`, plus the issuing
CA and storage keyring mounts — must be present; missing values fail the
deployment visibly. These are infrastructure configuration, not rollout gates.
The container healthcheck requires both `/livez` and `/readyz`, so a live but
unauthorized-backend process is not accepted; an empty authorization snapshot is
valid and Relay stays ready with `fleet_enabled=false`. Relay uses a fixed
4-connection budget on its dedicated least-privilege role (3 workers + 1
authorization refresh), included in the documented 41-connection total. Legacy
Relay enable/delivery keys left in an older `.env` are ignored by Core, Relay and
Compose, and may be removed later as ordinary cleanup. Which devices use Relay
is decided only by the global `ios_relay` runtime and per-device
`runtime_override`; see [iOS Network Relay](ios-network-relay.md).

The same deployment step refreshes the installed Certbot renewal hooks as stable
root-owned wrappers around the active release hooks, then verifies their
ownership, mode and routing before reporting a healthy rollout. A release
upgraded from directly copied hooks therefore needs no manual recopy, and a
failure to install the required renewal plumbing fails the deployment instead of
reporting success.

The host backup-runtime helper is upgraded as late as practical and is
cross-version safe: it always extracts the two historical installer assets and
only probes for the Certbot hook installer, so an older immutable image that
predates that asset remains a valid rollback target. A new image's embedded
installer still fails closed when its own required hook asset is missing.

### Play rollout policy

Google Play distribution is **opt-in**: `PLAY_PUBLISH_ENABLED=true`, the Play
credentials and the [Console bootstrap](google-play-setup.md) enable the AAB
publication path for tagged releases. With it disabled, direct APK and backend
releases remain available. Inspect the repository variable and workflow run
for actual publication state; version numbers do not determine it. Finalization
waits for Play publication and the deployment's public smoke gate; if either
fails, the server version may remain deployed, but an unpublished or
publicly unhealthy version cannot become the Android latest policy value.

### Android Secure Lock rollout prerequisite (legacy timed locks)

Before any production release that contains the Android Accessibility-backed
Secure Lock behavior, confirm that no Android device still carries legacy timed
lock state. The new semantics interpret any non-null `locked_until` as Secure
Lock until an explicit authenticated teacher Unlock, and there is **no
automatic database migration** and no automatic startup cleanup. Run this query
against the production database and require **zero rows**:

```sql
SELECT id, student_id, locked_until, lock_revision
FROM devices
WHERE platform = 'android'
  AND locked_until IS NOT NULL;
```

Resolve any returned rows operationally (for example, an explicit teacher
Unlock) before deploying. iOS lock rows and iOS timed semantics are unchanged.
See [Android Accessibility and Secure Lock](android-accessibility-secure-lock.md).

Pre-deploy backup: every deployment of an existing installation creates a new
whole-cluster backup before stopping writers. The gate requires physical backup
verification, encryption, signing, and successful download/checksum/signature
verification of the uploaded object. Its receipt must match the active release
and captured database revision, start within this deployment attempt, and be at
most one hour old. The exact object key is retained in
`.deploy/predeploy-backup.json`; failed attempts cannot replace that receipt.
Missing backup configuration, work storage, invalid evidence or an upload failure
blocks cutover. This uses the provisioned `/var/lib/vidi-backup-work` directory
(`BACKUP_WORK_HOST_DIR` can select the provisioned alternative).

The only exception is first provisioning, with no active release receipt, no
application tables and no additional non-template database. A missing release
receipt on an existing database blocks deployment. The bundle installer records
its successful empty-database check in `.deploy/initial-deployment.json`, bound
to the exact first release bundle. If that deployment is interrupted before it
writes an active-release receipt, the dashboard's **Reconcile** action can resume
that retained target. Recovery verifies the checkpoint and takes a fresh,
encrypted and signed whole-cluster backup before retrying any partially initialized
database. This initial-provisioning backup records both databases' actual schema
state, including missing or empty version tables, and its public receipt must
identify the same bundle. A missing or mismatched checkpoint or backup blocks
recovery before writers are changed. Recovery never infers an earlier release
or a schema downgrade for a first installation.

This upload check is separate
from the independent verifier's isolated restore test; inspect that restore
evidence, the matching release tag and signing certificate before approving
`production`.

If health checks fail, the deployment script returns containers to the preceding tagged release and restores the database revision only when it can prove the target is safe, as described below. Android latest metadata is not part of application rollback; a failed deployment cannot change it. An intentional server rollback must also use a compatible release and this deployment script. APK rollback is forward-only: Android does not accept a lower version code, so ship and distribute a newer repair APK; do not attempt to downgrade an installed `1.1.2` APK.

### Automated iOS compliance cutover

Before deploying a compliance-capable release, provision `IOS_COMPLIANCE_ACTIVE_KEY` and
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
   Run the read-only [database capacity gate](database-capacity.md) against the
   running server before stopping writers. Unsafe pool budgets or existing
   connection pressure abort preparation while the old applications stay up.
   Create and verify the fresh pre-deploy backup while those applications remain
   running. All supported scheduled and requested backups share the operation lock
   with deployment, preventing concurrent host maintenance during this gate.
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
6. Reconcile Admin/MDM/Core/DNS/proxy/Relay with the complete application
   health gate and no dependency traversal that could restart initializers.
   Read the final database revision; persist image-tag, revision and
   active-release receipts; install the existing backup runtime, refresh the
   Certbot renewal hooks and clear `.deploy/recovery-required`.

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
health gates. For deployments activated as bundles, it first verifies the saved
previous bundle against its file hashes and release identity, then atomically
switches the runtime files before starting any previous image. This switch
requires both inherited host locks and the matching in-progress cutover receipt.
An altered or mismatched previous bundle blocks restart and preserves the
recovery marker. The first bundle activation preserves the existing runtime
files in a local bootstrap snapshot; that snapshot records the bytes already on
the host, without claiming independent artifact provenance.

A failed/unknown revision, downgrade, initializer or rollback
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
| Canonical Vidi web/product/API origin | `https://vidi.example.com` |
| Canonical browser API base | `https://vidi.example.com/api` |
| Canonical browser WebSocket URL | `wss://vidi.example.com/api/ws` |
| Alternate personalized frontend origin | `https://panel.example.com` |
| WebAuthn `RP_ID` | `panel.example.com` |
| WebAuthn `RP_ORIGIN` | `https://panel.example.com` |
| Admin/Core `CORS_ORIGINS` | `https://vidi.example.com,https://panel.example.com` |
| Core `WS_ALLOWED_ORIGINS` | `https://vidi.example.com,https://panel.example.com` |
| `FIX_ISSUE_PUBLIC_BASE` | `https://vidi.example.com` |
| MDM profile and NanoMDM host | `https://mdm.example.com` |
| Operations console | Independent origin (`ops.<operator-domain>`); not served by this proxy |
| Certificate live directory | `/etc/letsencrypt/live/panel.example.com` |

`VIDI_DOMAIN` is the canonical Vidi identity used for the API, browser WebSocket,
generated public links, and the Android release API base. `PANEL_DOMAIN` is an
alternate, cosmetic teacher frontend hostname serving the same dashboard build.
There is intentionally no redirect between the two hosts. Compose derives the
Core `WS_ALLOWED_ORIGINS` and `CORS_ORIGINS` defaults from both domains; the
inherited allow-lists are exact origins. Core rejects browser WebSocket origins
when its allow-list is unset, and unknown HTTP origins receive no CORS response
headers. `scripts/dev.ps1` explicitly supplies the two localhost origins for
development.

Create explicit DNS records for `vidi.example.com`, `panel.example.com`, and
`mdm.example.com` pointing to the production origin. Cloudflare must exclude all
three hosts from any wildcard redirect; do not rely on the wildcard redirect for
any of them. Use TLS mode **Full (strict)**, enable WebSockets, and configure the
API, WebSocket, DoH (`/dns-query`), and health routes as uncached. The Nginx
configuration emits `Cache-Control: no-store` and disables proxy caching for
these production paths.

`vidi.example.com` and `panel.example.com` may use Cloudflare proxying. Nginx
restores `CF-Connecting-IP` only from Cloudflare's published proxy ranges before
applying rate limits or forwarding requests to Core, so device IP telemetry
records the visitor address rather than a Cloudflare ASN. Keep
`mdm.example.com` DNS-only because its MDM client-certificate flow must terminate
at the origin. When Cloudflare publishes changed ranges, update
`services/proxy/vidi.conf` from <https://www.cloudflare.com/ips/> before
deployment. Operations is an independent service with its own origin,
certificate, and availability architecture; it is not proxied here.

Passkeys are the one intentionally domain-bound surface: WebAuthn requires an
exact RP identity. Existing teacher passkeys remain valid on `panel.example.com`
only, because `RP_ID`/`RP_ORIGIN` stay on the personalized hostname. On
`vidi.example.com`, password login and the full dashboard work, but the passkey
UI deliberately does not launch an incompatible ceremony; it names the
configured passkey domain and links teachers to the equivalent login page on
`panel.example.com`. Sessions are not shared between the two origins.

Before public APK publication, register package `dev.ilgax.vidi` and the exact release certificate SHA-256 fingerprint with Android Developer Console full distribution. Back up the signing keystore and recovery material in the protected key store, verify that the signing certificate remains valid beyond 2033-10-22, and test the registered certificate against the APK emitted by the workflow.

## Dashboard CSP and Firebase worker

The production dashboard `Content-Security-Policy` is delivered only by the
proxy response header in `services/proxy/vidi.conf`. `dashboard/index.html` must
never contain a CSP `<meta>` element: the header and a meta policy are enforced
together, so a stale meta policy can block the canonical API from the alternate
panel hostname even when the Nginx header already permits it. The dashboard
build fails if a meta policy reappears in `index.html` or the emitted
`dist/index.html`.

The header policy permits the canonical HTTPS/WSS origin from `VIDI_DOMAIN` and
the existing Firebase connection targets. The Firebase Messaging compat worker
imports two pinned scripts from `www.gstatic.com`; only the exact
`/firebase-messaging-sw.js` response receives those two source expressions,
through the `$vidi_firebase_worker_script_sources` Nginx map keyed by normalized
`$uri` (empty for every other response). Document, asset, API, MDM, and
similarly named responses never receive the worker allowance, and `worker-src
'self'` makes same-origin worker creation explicit. The exact `location =
/firebase-messaging-sw.js` uses `try_files $uri =404`, so a missing worker never
falls back to the SPA document. The MDM server keeps its own unchanged policy.

Pinning the SDK URLs is not an integrity guarantee for third-party bytes.
Self-hosting or bundling the Firebase worker SDK remains a separate follow-up;
until then, a version bump must update both the worker imports and the proxy map
together because the CSP contract tests fail otherwise.

`npm run test:csp` in `dashboard/` renders the production Nginx template with
isolated test certificates and controlled API fixtures, then runs the login,
header, negative-policy, and worker-activation checks in real Chromium and
Firefox. It requires Docker and
`npx playwright install chromium firefox`. The suite builds a synthetic
two-origin bundle into a temporary directory; it never overwrites the real
configured `dashboard/dist` artifact. CI and the release `verify-dashboard` job
both run it. `npm run test:csp:sensitivity` re-runs the harness with each
original defect reintroduced in an isolated copy and requires the matching
browser test to fail, which proves the regression coverage is effective.

To accept the fix after deploying the next patch tag:

1. Hard reload the dashboard document (or reload so the document revalidates)
   so the browser replaces the previous HTML and its stale meta policy. Do not
   delete user data or relax browser security.
2. From the alternate panel hostname, sign in with a password, confirm the
   request reaches the canonical `/api/auth/login`, and confirm the session
   stays on the panel hostname.
3. Repeat the password login from the canonical hostname.
4. Inspect the document, worker, and API response headers: exactly one enforced
   CSP, no `gstatic` allowance outside `/firebase-messaging-sw.js`, and the
   existing HSTS, anti-framing, nosniff, referrer, permissions, and API
   `no-store` headers.
5. Confirm the Firebase Messaging worker registers and activates and that both
   pinned `gstatic` imports load under the worker response policy.

If a browser still enforces the old policy after that reload, clear only the
demonstrably stale dashboard document/worker entries for that origin; do not
purge unrelated application data.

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
2. Redeploy the current immutable release using its matching deployment bundle
   and the normal backup/preflight requirements above. This reloads Core while
   preserving the required MDM initialization and migration order:

```bash
cd /opt/vidi
bash deploy/production/deploy.sh "$(cat .deploy/active-release)"
docker compose ps core
```

3. Verify the profile now carries the topic: with a live enrollment token, request the profile and confirm the `Topic` string equals the one from `PUT /v1/pushcert`.

### Verify push and lock end-to-end

- Enroll a real iPad/iPhone (Settings → General → VPN & Device Management → install profile).
- Confirm the device appears in the dashboard and `TokenUpdate`/`Connect` heartbeats arrive.
- Poke through the same private NanoMDM management access used for certificate installation: `curl -u "nanomdm:${NANOMDM_API_KEY}" -X PUT http://127.0.0.1:9000/v1/push/<enrollment-id>`. Inspect the parsed per-enrollment result as well as the HTTP status: an HTTP 200/207 can still contain a push error. APNs acceptance is not a completed device command; verify a subsequent authenticated device response.
- Issue a teacher lock from the dashboard: the endpoint responds `202` with `command_delivery: pending_reconciliation` because NanoMDM enqueues the `DeviceLock` plist and delivery completes on the device's next check-in. Confirm the device actually locks.
- While the iOS lock remains active, confirm fresh DeviceLock UUIDs follow successful device ACKs after approximately five seconds. Unlock or duration expiry must stop reassertion. Deploy the matching Core/NanoMDM images and `mdm-init` cancellation/retention hooks, draining old NanoMDM writers; see [Persistent iOS Secure Lock](ios-secure-lock.md). This remains distinct from supervised Managed Lost Mode.

### Lock semantics and rollback

Vidi does not remotely dismiss the iOS passcode screen. Its unlock action clears
`devices.locked_until` server-side; the user must still unlock the device.
Unsetting `MDM_PUSH_TOPIC` and redeploying makes new profile requests fail closed,
but does not retire NanoMDM's stored push certificate, end existing enrollments
or disable their command delivery. Do not use that setting as an MDM shutdown
or rollback mechanism; use the deployment/rollback procedure above and the
[MDM architecture guide](ios-client.md).

## Operations release gate

Normal tagged releases now upgrade the independent native Operations control plane
before application deployment. The verified dashboard output and exact tagged source
form one bounded Operations artifact, separate from the production runtime bundle.
The release workflow verifies its digest, upgrades the manager at the independent
HTTPS origin, then upgrades the registered production executor using identical bytes.
`deploy-production` requires the executor upgrade job to succeed. Normal production
image, backup, runtime-bundle deployment, rollback/recovery and smoke behavior remains
in place. After public smoke, a final authenticated Operations convergence check and
public API check gate release finalization. Complete release workflows are serialized
across tags to prevent different Operations/application releases interleaving.

Manager failure blocks all later host changes. Executor failure leaves a successfully
upgraded manager running, restores the prior executor, and blocks application deploy.
The newer manager accepts prior executors throughout this staggered transition. A
failed application deploy uses the existing application recovery policy; it does not
downgrade the independent control plane. A final Operations check failure blocks
publication/finalization and requires investigation.

Bootstrap is still manual: complete manager account/passkey/recovery setup, production
host registration and native executor installation before the first managed upgrade.
`/opt/vidi` intentionally has no Operations source/installer. See
[Operations release-managed upgrades](operations-recovery.md#release-managed-operations-upgrades)
for environment secrets/variables, private artifact transport, retention, readiness,
rollback and the emergency manual procedure. No release polling timer, Docker executor,
production-secret access for the manager, or application GitHub integration is added.


## DNS v2 rollout

Deploy dual-auth support before activating new enrollments. Provision the dedicated hostname and TLS SAN first; keep the legacy MDM-host DNS route during re-enrollment migration. See [DNS v2 architecture and rollout](dns-v2.md).
