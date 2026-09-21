FROM postgres:16-bookworm

ARG RCLONE_VERSION=1.74.3
ARG RCLONE_SHA256=408cde598307dedc26b7108553cb2147a8d2d12853100447e802f47454582ecc

RUN apt-get update && apt-get install -y --no-install-recommends \
    age \
    curl \
    jq \
    minisign \
    util-linux \
    unzip \
    ca-certificates \
    && curl -fsSL -o /tmp/rclone.deb \
       "https://github.com/rclone/rclone/releases/download/v${RCLONE_VERSION}/rclone-v${RCLONE_VERSION}-linux-amd64.deb" \
    && echo "${RCLONE_SHA256}  /tmp/rclone.deb" | sha256sum -c - \
    && dpkg -i /tmp/rclone.deb \
    && rm -f /tmp/rclone.deb \
    && rm -f /usr/local/bin/gosu \
    && apt-get clean && rm -rf /var/lib/apt/lists/*

WORKDIR /app
COPY backupctl /usr/local/bin/backupctl
COPY backup-dispatch /usr/local/bin/backup-dispatch
COPY backup-entrypoint.sh /usr/local/bin/backup-entrypoint
COPY install-production-backup-runtime /usr/local/share/vidi/install-production-backup-runtime
COPY vidi-install-backup-runtime /usr/local/share/vidi/vidi-install-backup-runtime
COPY install-certbot-hooks /usr/local/share/vidi/install-certbot-hooks
COPY backup.sh .
RUN sed -i 's/\r$//' \
      /usr/local/bin/backupctl \
      /usr/local/bin/backup-dispatch \
      /usr/local/bin/backup-entrypoint \
      /usr/local/share/vidi/install-production-backup-runtime \
      /usr/local/share/vidi/vidi-install-backup-runtime \
      /usr/local/share/vidi/install-certbot-hooks \
      backup.sh \
    && chmod 755 \
      /usr/local/bin/backupctl \
      /usr/local/bin/backup-dispatch \
      /usr/local/bin/backup-entrypoint \
      /usr/local/share/vidi/install-production-backup-runtime \
      /usr/local/share/vidi/vidi-install-backup-runtime \
      /usr/local/share/vidi/install-certbot-hooks \
      backup.sh \
    && mkdir -p /var/lib/vidi-backup /restore-output /postgres-data \
    && chown -R 1000:1000 /var/lib/vidi-backup /restore-output \
    && chown 70:70 /postgres-data \
    && chmod 700 /postgres-data \
    && chmod 1777 /restore-output

ENTRYPOINT ["backup-entrypoint"]
CMD ["backupctl", "create"]
