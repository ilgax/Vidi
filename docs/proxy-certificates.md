# Proxy TLS certificate delivery

The proxy runs as UID/GID 101 with every Linux capability dropped. It does not
mount `/etc/letsencrypt`. The short-lived `cert-init` service is the only
container that can read that host tree, and it copies only the active
`fullchain.pem` and matching `privkey.pem` into the private `vidi-proxy-tls`
volume.

`cert-init` validates both PEM files and confirms that their public keys match
before replacing the volume copies. The proxy mounts the volume read-only.

## Initial deployment

`deploy/production/deploy.sh` force-recreates `cert-init` before starting or
rolling back the application. A missing, malformed, or mismatched certificate
stops deployment before Nginx starts.

## Certbot renewal hook

Install the supplied hook once on the production host:

```bash
sudo install -o root -g root -m 0755 \
  /opt/vidi/deploy/certbot-renewal-hook.sh \
  /etc/letsencrypt/renewal-hooks/deploy/vidi-proxy
```

After Certbot successfully renews a certificate, the hook force-recreates
`cert-init`, checks the live Nginx configuration with `nginx -t`, and reloads
Nginx only if that check succeeds.

The successful deployment records its immutable image tag in
`.deploy/image-tag.env`. Certificate synchronization requires that file and
passes it to Compose, so a renewal never falls back to an unpublished or
mutable `latest` image.

To synchronize certificates manually:

```bash
cd /opt/vidi
bash deploy/sync-proxy-certificates.sh
```
