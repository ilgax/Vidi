# Production backup and recovery

## Backup contract

- RPO: one snapshot every twelve hours at `00:15` and `12:15` UTC.
- RTO: replacement-VM recovery target is four hours.
- Scope: one PostgreSQL 16 physical base backup contains the complete cluster, including the application and NanoMDM databases at one consistent recovery point.
- Retention: every snapshot goes to `prod/rolling/...`; the first successful snapshot each calendar month is also copied to `prod/monthly/...`. R2 lifecycle deletes rolling snapshots after 7 days and monthly ones after 92 days.
- Confidentiality: production has only `BACKUP_AGE_RECIPIENT`; the age identity exists only on the verifier and one offline recovery location.
- Authenticity: production signs each encrypted object with `/etc/vidi/backup-signing.key`. Verifier and recovery hosts hold only `/etc/vidi/backup-signing.pub` and verify the detached `.minisig` object before decryption.
- Server-side retention: configure R2 bucket locks and lifecycle outside production with `scripts/configure-r2-retention.sh`.
- Operations visibility: the dev-only **Backups** page reports runtime configuration, worker heartbeat, scheduler/watchdog state, latest success/failure, next scheduled run, queue state, and latest snapshot key. Backup health allows an 18-hour freshness window, giving the twelve-hour schedule six hours of operational grace.

## Provision signing and encryption keys

Run these commands on a trusted offline operator machine:

```sh
age-keygen -o backup-age.identity
age-keygen -y backup-age.identity
minisign -G -W -s backup-signing.key -p backup-signing.pub
```

`-W` creates an unencrypted Minisign private key so the scheduled signer can run unattended. Protect it as a production secret with mode `0600`; it must never be stored in R2 credentials, the repository, verifier configuration, or recovery configuration. Copy the public key to the verifier and offline recovery kit and record its fingerprint out of band.

## Enable production backups

1. Put only the age public recipient in production `.env` as `BACKUP_AGE_RECIPIENT`.
2. Install the signing private key as `/etc/vidi/backup-signing.key`, mode `0600`, and its public key as `/etc/vidi/backup-signing.pub`, mode `0644`.
3. Configure production `.env` with writer-only R2 credentials, `BACKUP_R2_PREFIX=prod`, and `BACKUP_PING_URL`. `VIDI_RELEASE` is not maintained manually: `deploy/run-backup.sh` derives it from `/opt/vidi/.deploy/active-release`, while `/opt/vidi/.deploy/image-tag.env` pins the exact backup container image. Neither path resolves `latest`.
4. Deploy the repository PostgreSQL HBA configuration; it permits password-authenticated replication connections needed by `pg_basebackup` on the private data network.
5. Run `scripts/configure-r2-retention.sh` from an operator machine with bucket-configuration credentials, not from production.
6. Deploy a tagged release. `deploy/production/deploy.sh` installs/updates the production backup runtime and enables `vidi-backup.timer`, `vidi-backup-watchdog.timer`, and `vidi-backup-request.timer`. A deployment fails rather than silently succeeding if the runtime cannot be installed.
7. Open the dev-only **Backups** page. Until all backup secrets are configured and a verified snapshot succeeds, the page deliberately reports that backup health needs attention and lists only the names of missing configuration values.
8. Trigger the first real snapshot either with **Back up now** in the dev page or with `sudo systemctl start vidi-backup.service`. Confirm that the page records a successful snapshot and that the R2 object exists.
9. Complete an isolated restore verification on the verifier host before treating the backup system as disaster-recovery ready.

Each successful snapshot contains `base.tar.gz`, `pg_wal.tar.gz`, PostgreSQL's `backup_manifest`, encrypted recovery configuration, and payload checksums. The encrypted `.tar.age` object becomes selectable only after its detached signature is uploaded. A successful backup also performs an R2 download round trip, signature verification, and ciphertext SHA-256 comparison before recording success.

An interrupted first deployment can have written data before Alembic or NanoMDM
has finished initializing. The deployment recovery path may request an
initial-provisioning snapshot only after validating its retained bundle and the
checkpoint that originally proved the database was empty. It passes that bundle's
digest as `BACKUP_INITIAL_DEPLOYMENT_BUNDLE`; this is not a setting for scheduled
or manual routine backups.

These snapshots retain the same physical-backup, encryption, signature and upload
checks. Their public receipt names the bundle and labels both schemas
`initial-provisioning`. The encrypted manifest records whether each database or
version table is absent, has no version rows, or contains bounded version values.
The source state must remain unchanged across the backup. Isolated verification
checks that the restored state matches the manifest exactly, without claiming
that an incomplete application schema is ready to serve traffic. Ordinary
snapshots continue to require both schema versions and the normal restore checks.

## Dev backup operations

The Admin service never receives Docker, systemd, or host-root access. The dev API writes a durable `backup.requested` audit event. A host systemd timer polls for queued requests once per minute, obtains the same backup lock used by scheduled backups, and runs the request through the normal backup container.

The backup dispatcher records `backup.started`, `backup.succeeded`, and `backup.failed` events. It also publishes a `backup_runtime` heartbeat into `system_settings` with configuration completeness and the enabled state of the scheduled backup, watchdog, and request-worker timers. The dev page uses this heartbeat to distinguish a genuinely healthy runtime from stale database history.

Only one manual request can be queued at a time, and a request is rejected while another backup is running. Lock contention with a scheduled backup is treated as a retry condition rather than a successful manual backup. The request remains queued and is picked up by a later one-minute poll.

The **Back up now** action creates a new recovery point only. Restore is intentionally not exposed as a dashboard action.

## Weekly verifier

The verifier is a separate trusted host with read-only R2 credentials, the age identity, and only the Minisign public key. Install `jq` alongside Docker during initial provisioning.

1. Copy `docs/backup-verifier.env.example` to `/etc/vidi/backup-verifier.env` and fill the read-only R2 values plus `BACKUP_VERIFY_PING_URL`.
2. Install `/etc/vidi/backup-age.identity` mode `0600` and `/etc/vidi/backup-signing.pub` mode `0644` after checking its fingerprint.
3. Install `deploy/backup-verifier.compose.yml`, `deploy/load-deployed-image-tag.sh`, `deploy/verify-backup.sh`, and `deploy/systemd/vidi-backup-verify.*` with the repository at `/opt/vidi`, and copy the active deployment's `.deploy/image-tag.env` there.
4. Run once manually: `sudo VIDI_DEPLOYMENT_ENV_FILE=/opt/vidi/.deploy/image-tag.env BACKUP_VERIFY_COMPOSE_FILE=/opt/vidi/deploy/backup-verifier.compose.yml BACKUP_VERIFY_ENV_FILE=/etc/vidi/backup-verifier.env BACKUP_AGE_IDENTITY_HOST_FILE=/etc/vidi/backup-age.identity BACKUP_SIGNING_PUBLIC_KEY_HOST_FILE=/etc/vidi/backup-signing.pub bash /opt/vidi/deploy/verify-backup.sh`. The script loads the tag before Compose parses the file and fails if it is absent or mutable.
5. Enable the timer with `systemctl enable --now vidi-backup-verify.timer`.

The verifier downloads the newest signed object, authenticates it before age decryption, checks the signed manifest against the R2 key, validates payload checksums, runs `pg_verifybackup`, boots the restored whole cluster in an isolated TimescaleDB/PostgreSQL 16 container, checks both schema markers and critical tables, and validates foreign-key state. Its disposable volume is removed after every run.

Each run atomically records a non-secret receipt under `/var/lib/vidi-backup-verifier`.
The latest attempt and last successful restore are retained separately, including
the exact snapshot key, schema markers, release, timestamps and failure stage.
The Operations executor reports these receipts without reading the decryption
identity or restored environment. The Backups view in the recovery console distinguishes
upload verification from this isolated restore evidence; failed, interrupted,
missing and overdue weekly verifications trigger independent monitoring.

## Replacement-VM recovery runbook

Target completion: four hours from incident declaration.

1. Provision a clean VM with Docker and Compose, then check out the immutable Vidi release recorded in the snapshot manifest.
2. Install the offline age identity and trusted signing public key on the recovery host. Never copy the signing private key to this host.
3. Copy `docs/backup-recovery.env.example` to `/etc/vidi/backup-recovery.env` and fill read-only R2 credentials.
4. Create the metadata output directory for the recovery container: `install -d -m 0700 -o 70 -g 70 /var/lib/vidi-recovery`.
5. Materialize the selected snapshot into a new named volume:

   ```sh
   BACKUP_RECOVERY_ENV_FILE=/etc/vidi/backup-recovery.env \
   BACKUP_RECOVERY_AGE_IDENTITY_HOST_FILE=/etc/vidi/backup-age.identity \
   BACKUP_RECOVERY_SIGNING_PUBLIC_KEY_HOST_FILE=/etc/vidi/backup-signing.pub \
   BACKUP_RECOVERY_OUTPUT_HOST_DIR=/var/lib/vidi-recovery \
   RECOVERED_POSTGRES_VOLUME=vidi-recovered-postgres \
   docker compose --env-file /opt/vidi/.deploy/image-tag.env \
     -f /opt/vidi/deploy/backup-recovery.compose.yml run --rm backup-recovery
   ```

6. Review `/var/lib/vidi-recovery/manifest.json` and `snapshot-key`. The command has already authenticated the ciphertext, matched the manifest to its object key, checked payload checksums, and run `pg_verifybackup` against the materialized cluster.
7. Restore `/var/lib/vidi-recovery/recovery/.env`, Firebase credentials, and the Vidi CA certificate/private key to their protected production paths. Reissue public TLS certificates; do not reuse reissuable TLS material from backups.
8. Set `POSTGRES_DATA_VOLUME=vidi-recovered-postgres` in production `.env`. This makes the normal Compose PostgreSQL service use the recovered whole-cluster volume without copying or merging database files.
9. Start PostgreSQL first and inspect its logs. Use the deployment bundle matching the recovered release and follow [production deployment](production-deployment.md), including retained compliance keys and Admin/MDM initialization before Core. Current compliance releases must use `deploy/production/deploy.sh`; do not bypass its writer ordering with a blanket Compose startup. A restored release predating that contract needs its matching recovery procedure, not mixed old images and new scripts. Run smoke checks for authentication, MDM enrollment, monitored DNS, and proxy ownership routes.
10. Rotate production R2 writer credentials and every credential exposed to the failed VM. The recovery host retains only read-only R2 access and the signing public key.
11. Record the restored snapshot ID, manifest release, signing public-key fingerprint, start/end times, smoke-check result, and credential rotations in the incident report.
