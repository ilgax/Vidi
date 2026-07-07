# Production backup and recovery

## Backup contract

- RPO: one snapshot every six hours at `00:15`, `06:15`, `12:15`, and `18:15` UTC.
- RTO: replacement-VM recovery target is four hours.
- Retention: every snapshot goes to `prod/rolling/...`; the first successful snapshot each calendar month is also copied to `prod/monthly/...`.
- Encryption: production has only `BACKUP_AGE_RECIPIENT`. The age identity file exists only on the verifier and one offline recovery location.
- Server-side retention: configure R2 bucket locks and lifecycle outside production with `scripts/configure-r2-retention.sh`.

## Enable production backups

1. Generate an age identity outside production:
   `age-keygen -o backup-age.identity`.
2. Put the public recipient in production `.env` as `BACKUP_AGE_RECIPIENT`.
3. Configure production `.env` with writer-only R2 credentials, `BACKUP_R2_PREFIX=prod`, `BACKUP_PING_URL`, and `VIDI_RELEASE`.
4. Run `scripts/configure-r2-retention.sh` from an operator machine with bucket-configuration credentials, not from production.
5. Install and enable `deploy/systemd/vidi-backup.service`, `vidi-backup.timer`, `vidi-backup-watchdog.service`, and `vidi-backup-watchdog.timer`.
6. Do not enable the timer until an initial real R2 snapshot has been restored successfully by the verifier.

## Weekly verifier

The verifier is a separate trusted host with read-only R2 credentials and `/etc/vidi/backup-age.identity`.

1. Copy `docs/backup-verifier.env.example` to `/etc/vidi/backup-verifier.env` and fill read-only R2 values plus `BACKUP_VERIFY_PING_URL`.
2. Install the age identity as `/etc/vidi/backup-age.identity`, mode `0600`.
3. Install `deploy/backup-verifier.compose.yml` and `deploy/systemd/vidi-backup-verify.*` with the repo at `/opt/vidi`.
4. Run once manually:
   `docker compose -f /opt/vidi/deploy/backup-verifier.compose.yml up --build --abort-on-container-exit --exit-code-from backup-verifier`.
5. Clean the disposable restore:
   `docker compose -f /opt/vidi/deploy/backup-verifier.compose.yml down --volumes --remove-orphans`.
6. Enable the timer:
   `systemctl enable --now vidi-backup-verify.timer`.

`backupctl verify` downloads the newest rolling snapshot, validates the ciphertext checksum, decrypts it, verifies payload checksums, restores both databases into the disposable TimescaleDB/PostgreSQL 16 container, checks migration/schema markers, reads critical tables, checks foreign-key validation state, pings start/success/failure, and then the systemd `ExecStopPost` removes the disposable database volume.

## Replacement-VM recovery runbook

Target completion: four hours from incident declaration.

1. Provision a clean VM and install Docker, Compose, systemd units, and the recorded Vidi release from the snapshot manifest.
2. Copy the offline age identity to the recovery operator machine or verifier, not to the compromised old production VM.
3. Use read-only R2 credentials to download the selected snapshot, or run:
   `docker compose --profile backup run --rm backup backupctl restore --snapshot latest --force-nonempty`.
4. Restore PostgreSQL globals for operator review, then restore both databases from the custom-format dumps.
5. Recover `.env`, Firebase credentials, and Vidi CA certificate/private key from the encrypted recovery bundle.
6. Reissue public TLS certificates; do not reuse reissuable TLS material from backups.
7. Start services and run smoke checks for Admin, Core, MDM enrollment, DNS, Dashboard auth, and proxy routes.
8. Rotate production R2 writer credentials and any credentials exposed to the failed VM.
9. Record the restored snapshot id, manifest release, start/end times, smoke-check result, and credential rotations in the incident report.
