# Proxy TLS certificate delivery

The proxy runs as UID/GID 101 with every Linux capability dropped. It does not
mount `/etc/letsencrypt`. The short-lived `cert-init` service is the only
container that can read that host tree, and it copies only the active
`fullchain.pem` and matching `privkey.pem` into the private `vidi-proxy-tls`
volume.

`cert-init` validates both PEM files and confirms that their public keys match
before replacing the volume copies. The proxy mounts the volume read-only.
The synchronized files are mode `0440`, owned by `101:65534`: UID 101 is the
proxy owner and GID 65534 is the unprivileged Core group. Core mounts this same
volume read-only at `/app/profile-signer` for CMS-signing enrollment profiles;
no unrelated service receives the volume or the private key.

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
Nginx only if that check succeeds. Core reads the signer files per profile
request, so the renewed identity is used automatically without restarting Core.

The successful deployment records its immutable image tag in
`.deploy/image-tag.env`. Certificate synchronization requires that file and
passes it to Compose, so a renewal never falls back to an unpublished or
mutable `latest` image.

To synchronize certificates manually:

```bash
cd /opt/vidi
bash deploy/sync-proxy-certificates.sh
```

## Public certificate contract

The active certificate must cover both `panel.example.com` and
`mdm.example.com`. Certbot's live directory is
`/etc/letsencrypt/live/panel.example.com`; `cert-init` reads only that
directory and copies the matching pair to `proxy_tls`.

Cloudflare must use explicit records to the origin for both hosts, exclude
both hosts from any wildcard redirect, use **Full (strict)** TLS, and allow
WebSockets. API, WebSocket, DoH, and health responses must bypass edge caching;
the proxy's request-URI map emits `Cache-Control: no-store` for those paths while
dashboard static assets retain normal browser caching. Proxy caching is disabled
for the protected upstream locations.


## DNS v2 certificate coverage

Add the DNS public hostname to the publicly trusted certificate SANs while retaining the panel and MDM SANs. DNS uses server-authenticated HTTPS; MDM keeps client-certificate behavior. See [DNS v2 architecture and rollout](dns-v2.md).
