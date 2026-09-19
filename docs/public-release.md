# Configure a public checkout

Copy [the environment template](.env.example) to `.env` and replace example values before starting production. Vidi is licensed under AGPL-3.0-or-later; see [LICENSE](../LICENSE) and the [project license notice](../README.md#license).

## Deployment identity

- Set `VIDI_DOMAIN` to the canonical Vidi web/product/API hostname and `PANEL_DOMAIN` to the alternate personalized frontend hostname. Set `MDM_DOMAIN` to the MDM hostname. All are bare DNS hostnames; the proxy template uses them for server names and the canonical CSP. They must match the shared public certificate SANs.
- Set `RP_ID` and `RP_ORIGIN` to the hostname and HTTPS origin where teacher passkeys were registered (normally `PANEL_DOMAIN`). Existing passkeys are only valid on that origin; the dashboard explains this instead of launching an incompatible ceremony elsewhere. Set `CORS_ORIGINS` and `WS_ALLOWED_ORIGINS` to both exact frontend HTTPS origins, and `MDM_SERVER_URL` to the MDM HTTPS origin. Set `DNS_DOMAIN` as described in the deployment guide. Compose derives the Core WebSocket, CORS, fix-issue, and MDM defaults from the domain variables; explicit overrides still win.
- Set `FIX_ISSUE_PUBLIC_BASE` if developer DNS diagnostics use a different canonical public origin; its default derives from `VIDI_DOMAIN`.
- Set `LETSENCRYPT_LIVE_DIR` to the certificate lineage on the host and use the certificate synchronization service. The example lineage is not a real installation. Read [certificate rotation](proxy-certificates.md) before changing it.
- Configure the required authentication, database, device signing, NanoMDM and compliance secrets using [production deployment](production-deployment.md) and [iOS compliance](ios-app-compliance.md). Required-secret checks, HTTPS, proxy provenance checks and service isolation remain enabled.

## Android and release workflow

Release APK/AAB builds require `VIDI_API_BASE_URL` to be an explicit HTTPS deployment origin. Example domains, credentials, paths and query strings are rejected. Local emulator builds keep the documented development gateway.

Set repository Actions variables `PRODUCTION_VIDI_URL` (canonical Vidi/API origin), `PRODUCTION_PANEL_URL` (alternate personalized frontend origin), and `PRODUCTION_MDM_URL` before releasing. `PRODUCTION_VIDI_URL` supplies `VIDI_API_BASE_URL` and artifact validation checks that canonical origin in the APK; `PRODUCTION_PANEL_URL` is smoke-tested as the dashboard frontend and must not redirect to the canonical host. Configure your own release environments, signing secrets, runner labels and image registry access. The Compose/deployment image default remains the official Vidi image prefix; forks publishing their own images must update registry references in Compose, deployment and backup scripts together. Never substitute production signing or Firebase credentials with placeholders for publication.

## Firebase

The dashboard foreground application and generated messaging worker use the same `VITE_FIREBASE_*` build configuration, including `VITE_FIREBASE_VAPID_KEY`. No project configuration is embedded in the checked-in worker. Incomplete configuration disables web messaging; it does not fall back to another Firebase project. Set the same-named repository Actions variables for releases, or `.env` values for Compose builds. The development server reads `dashboard/.env.local` and renders the same worker configuration. The generated output remains a classic service worker.

Android receives `google-services.json` through the existing build injection. CI may use its explicit nonproduction placeholder for debug checks; signed release validation requires the real configured application. Firebase configuration is public application metadata, while service-account and signing credentials remain secrets.

## Runtime retirement and migrations

Alerts v2 activation is mandatory. Legacy score computation, score thresholds, alert writes and push generation are removed. Existing historical alert reads and the rolling-replica database write fence remain.

The native iOS companion endpoints, authentication, credential rotation, application policy and APNs provider are removed. NanoMDM/APNs delivery, manual enrollment profiles, inventory, installed-app polling, DNS, repair, app rules and the encrypted compliance worker remain supported.

Core appends `native_companion_retirement_20260909` to its transactional migration ledger. It deletes historical native credentials/telemetry and scrubs native application command bodies, failing unfinished commands. Other MDM command bodies and compliance seeds are preserved. The empty historical native table remains solely so rollback binaries do not encounter a missing table; no current runtime or ORM uses it. Rolling back does not restore revoked native credentials. Historical Alembic revisions and previous Core ledger names are unchanged.

The migration only changes Vidi's application database. It does not rewrite NanoMDM's separate queue/database or device profiles. A previously delivered native configuration no longer authenticates to the retired endpoints. Keep old backups under the existing sensitive-data access and retention controls.

## Development dependencies

Install `services/admin/requirements-dev.txt` for tests; production images continue installing `requirements.txt`. Jinja2 remains required because the pinned Sentry/Starlette integration imports its templating module during application startup. Windows additionally needs the IANA timezone database supplied by the platform-marked `tzdata` dependency.
