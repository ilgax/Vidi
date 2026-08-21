# Production backup and recovery

## Backup contract

- RPO: one snapshot every six hours at `00:15`, `06:15`, `12:15`, and `18:15` UTC.
- RTO: replacement-VM recovery target is four hours.
- Scope: one PostgreSQL 16 physical base backup contains the complete cluster, including the application and NanoMDM databases at one consistent recovery point.
- Retention: every snapshot goes to `prod/rolling/...`; the first successful snapshot each calendar month is also copied to `prod/monthly/...`.
- Confidentiality: production has only `BACKUP_AGE_RECIPIENT`; the age identity exists only on the verifier and one offline recovery location.
- Authenticity: production signs each encrypted object with `/etc/vidi/backup-signing.key`. Verifier and recovery hosts hold only `/etc/vidi/backup-signing.pub` and verify the detached `.minisig` object before decryption.
- Server-side retention: configure R2 bucket locks and lifecycle outside production with `scripts/configure-r2-retention.sh`.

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
2. Install the signing private key as `/etc/vidi/backup-signing.key`, mode `0600`, and its public key as `/etc/vidi/backup-signing.pub`.
3. Configure production `.env` with writer-only R2 credentials, `BACKUP_R2_PREFIX=prod`, `BACKUP_PING_URL`, and the immutable deployed `VIDI_RELEASE`. A successful `deploy/production/deploy.sh` also writes the exact Docker image tag to `/opt/vidi/.deploy/image-tag.env`; the scheduled backup and watchdog services require that file and never resolve `latest`.
4. Deploy the repository PostgreSQL HBA configuration; it permits password-authenticated replication connections needed by `pg_basebackup` on the private data network.
5. Run `scripts/configure-r2-retention.sh` from an operator machine with bucket-configuration credentials, not from production.
6. Install and enable `deploy/systemd/vidi-backup.service`, `vidi-backup.timer`, `vidi-backup-watchdog.service`, and `vidi-backup-watchdog.timer`.
7. Do not enable the timer until an initial real R2 snapshot has completed the isolated verifier flow.

Each successful snapshot contains `base.tar.gz`, `pg_wal.tar.gz`, PostgreSQL's `backup_manifest`, encrypted recovery configuration, and payload checksums. The encrypted `.tar.age` object becomes selectable only after its detached signature is uploaded.

## Weekly verifier

The verifier is a separate trusted host with read-only R2 credentials, the age identity, and only the Minisign public key.

1. Copy `docs/backup-verifier.env.example` to `/etc/vidi/backup-verifier.env` and fill the read-only R2 values plus `BACKUP_VERIFY_PING_URL`.
2. Install `/etc/vidi/backup-age.identity` mode `0600` and `/etc/vidi/backup-signing.pub` mode `0644` after checking its fingerprint.
3. Install `deploy/backup-verifier.compose.yml`, `deploy/load-deployed-image-tag.sh`, `deploy/verify-backup.sh`, and `deploy/systemd/vidi-backup-verify.*` with the repository at `/opt/vidi`, and copy the active deployment's `.deploy/image-tag.env` there.
4. Run once manually: `sudo VIDI_DEPLOYMENT_ENV_FILE=/opt/vidi/.deploy/image-tag.env BACKUP_VERIFY_COMPOSE_FILE=/opt/vidi/deploy/backup-verifier.compose.yml BACKUP_VERIFY_ENV_FILE=/etc/vidi/backup-verifier.env BACKUP_AGE_IDENTITY_HOST_FILE=/etc/vidi/backup-age.identity BACKUP_SIGNING_PUBLIC_KEY_HOST_FILE=/etc/vidi/backup-signing.pub bash /opt/vidi/deploy/verify-backup.sh`. The script loads the tag before Compose parses the file and fails if it is absent or mutable.
5. Enable the timer with `systemctl enable --now vidi-backup-verify.timer`.

The verifier downloads the newest signed object, authenticates it before age decryption, checks the signed manifest against the R2 key, validates payload checksums, runs `pg_verifybackup`, boots the restored whole cluster in an isolated TimescaleDB/PostgreSQL 16 container, checks both schema markers and critical tables, and validates foreign-key state. Its disposable volume is removed after every run.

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
9. Start PostgreSQL first, inspect its logs, then start Admin, Core, MDM, DNS, Dashboard, and the proxy. Run smoke checks for authentication, MDM enrollment, monitored DNS, and proxy ownership routes.
10. Rotate production R2 writer credentials and every credential exposed to the failed VM. The recovery host retains only read-only R2 access and the signing public key.
11. Record the restored snapshot ID, manifest release, signing public-key fingerprint, start/end times, smoke-check result, and credential rotations in the incident report.
