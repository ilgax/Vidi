# DNS v2

## Boundaries

Fresh iOS/iPadOS enrollment still installs **one combined, System-scope profile**:
MDM, PKCS#12 identity, and managed encrypted DNS. NanoMDM enrollment is unchanged.
The MDM payload's `IdentityCertificateUUID` still references the PKCS#12 payload.
MDM certificate authentication remains on `mdm.umitylmz.com`.

After activation, DNS uses `DNS_PUBLIC_URL`, for example
`https://dns.umitylmz.com/dns-query/{device_id}/{secret}`. This is ordinary publicly
trusted HTTPS on port 443, with no TLS CertificateRequest and no DNS certificate
identity dependency. GET and POST use the same path; GET retains the standard
`dns` query parameter. Android's signed `X-Device-ID` authentication remains
available on `/dns-query`, including its existing endpoint during migration.

The production DNS child contains HTTPS, ServerURL, metadata, and one rule:

```yaml
OnDemandRules:
  - Action: Connect
    URLStringProbe: http://captive.apple.com/hotspot-detect.html
```

It omits `PayloadCertificateUUID`, `ServerAddresses`, `SupplementalMatchDomains`,
`AllowFailover`, `OnDemandEnabled`, cellular rules, and carrier/SSID exceptions.
The server IP is not embedded in new v2 profiles. The PKCS#12 remains for MDM.

## Captive portals: deliberate compatibility

Apple's [DNS OnDemandRules documentation](https://developer.apple.com/documentation/devicemanagement/networkdnssettingsondemandruleselementobject)
specifies successful HTTP 200 without redirection for `URLStringProbe` matching.
Apple documents [captive.apple.com as its captive-network validation host](https://support.apple.com/en-us/101555).
The HTTP hotspot-detect URL is also discussed in Apple's
[developer forum on iOS captive detection](https://developer.apple.com/forums/thread/805035).
These references were checked on 2026-09-15. No `OnDemandEnabled` is required in
Apple's managed DNS schema.

The intended behavior is network DNS before portal login, then Vidi DNS once the
probe succeeds. An intercepted redirect, failed fetch or non-200 response keeps
the rule from matching. **A portal that returns its login page directly as HTTP
200 may match this rule**: URLStringProbe does not validate the page body. Actual
portal behavior must be tested on an iPad. A student controlling a network can
make the probe fail and prevent activation; this is accepted for school tablets.
No anti-bypass exception machinery is added.

## Credential storage and lifecycle

The identifier is a canonical device UUID, not a secret. The authenticator is a
43-character unpadded base64url value containing 256 pseudorandom bits. Core uses
`crypto/rand` to reserve a fresh 32-byte nonce and HMAC-SHA-256 with a separate
32-byte `DNS_CREDENTIAL_KEY`, a purpose label, and the reserved device ID. This
provides reproducible cryptographic randomness for concurrent/retried downloads
without storing the bearer credential or encrypted bearer credential in the DB.

The reservation row stores the nonce, SHA-256 verifier, and creation timestamp.
The device row receives only the verifier and timestamp, atomically with the MDM
enrollment receipt. A DB dump alone cannot derive the credential: the HMAC key
is held outside the database and is never given to DNS or Admin. Preserve that
key in the normal secret backup system. Changing it invalidates reproducibility
for **unconsumed** enrollment reservations; rotate it only after draining or
revoking unused tokens. Already enrolled devices authenticate using their hashes
and do not require that key.

Reservation uses a row-locked transaction. First-writer PKCS#12/device reservation
and first-writer DNS nonce reservation remain stable across concurrent downloads.
The immutable snapshot stores the endpoint and options, never the device secret.
Expired/consumed tokens cannot issue a new profile. Cache misses read the
active device row and compare SHA-256 verifiers using `crypto/subtle`.
A bounded, process-local positive cache (8,192 entries) keys by device ID and
SHA-256 of the supplied secret, never the raw bearer. Its non-sliding TTL is
**20 seconds from lookup start**. Removal and rotation may leave an already
cached old credential usable for at most 20 seconds; revocation is not immediate.
A new rotated secret uses a distinct key and can authenticate immediately against
PostgreSQL. There is no cross-service eviction dependency. Unknown/removed devices,
wrong credentials and backend errors are never cached. Concurrent same-key misses
are coalesced; expired entries are pruned on successful insertion. No IP binding
is used.

After basic path validation, a separate source-address bucket runs **before the
cache and PostgreSQL**. `DNS_V2_PREDB_RATE_LIMIT_RATE=500` requests/second and
`DNS_V2_PREDB_RATE_LIMIT_BURST=2000` permit many tablets behind one school NAT.
These limits apply per DNS process; tune to observed school traffic. The existing
small Android invalid-auth bucket and authenticated per-device limits remain.

`RotateDNSCredential(ctx, deviceID)` provides backend rotation support. It creates
32 fresh random bytes, replaces the active v2 device's verifier, resets last-use
evidence, and returns the new secret once. There is intentionally no teacher API
or automatic profile delivery for rotation. A future caller must deliver it
securely; it must not put a plaintext profile into persisted MDM command bodies.
Rotation invalidates the old installed DNS URL and requires deliberate delivery
of a replacement. It is not the migration mechanism.

## Observability and secrets

Proxy structured events expose unverified URL UUIDs as `claimed_device_id`.
Only legacy **verified** certificate identities populate proxy `device_id`.
Generated request ID, method, status, upstream status, duration, remote IP and
`dns_auth_mode` remain available. Paths and query strings are redacted. Secret-safe
access logging and request-bearing error suppression are scoped to the dedicated
DNS HTTP/HTTPS servers and denied credential-path locations on other hosts.
Panel, Admin and ordinary MDM traffic retain normal access/error diagnostics.
Do not enable request-line error/debug logging on the DNS listener.

DNS emits one `dns.authenticated` success event per normal query with canonical
`device_id`. Failures emit `dns.credential_rejected` with a safe reason and only
`claimed_device_id`; claims are not proof of device activity. Operations device
filters use structured authenticated `device_id` only. Use request IDs to trace
an unverified proxy arrival through authentication when debugging.
All DoH routes and unknown paths bypass ServeMux redirects and Sentry request
capture. Normal query history remains in `dns_logs`.

A bounded in-memory sampler keyed by device and credential digest reserves one
in-flight last-used write per credential generation,
then suppresses further writes for five minutes after success. Normal requests
usually perform zero DB writes. Failed writes do not fail resolution and may
retry after ten seconds. Zero-row updates (rotated verifier or removed device)
also use a ten-second backoff and never count as persisted evidence. A new
credential generation can record its first use immediately, independently of
the old generation. Expired sampler entries are pruned, and a full sampler
skips new entries until space is available. Sampling is per process and resets
on restart; multiple replicas can each sample once per interval. Last-used is
sampled evidence, not an exact last-query time. No per-query durable Blackbox
events are created.

Developer Blackbox distinguishes `url_credential_v2`, `mtls_legacy`, and Android
signed tokens. V2 uses issuance and authenticated-use timestamps. A successful
authentication does not prove processing or observation delivery. Unknown stages
stay unknown and link to Operations logs. Legacy certificate linkage evidence
remains visible, with legacy labels. Neither secrets, hashes nor reservation
nonces are selected by Blackbox or exposed by teacher response schemas. Developer
previews contain `/{device_id}/[REDACTED]`; diagnostic overrides are developer-only.

## Production rollout: execute in this order

1. Deploy the additive Admin migration `f7a8b9c0d1e2`, Core, DNS and proxy with
   `IOS_DNS_V2_ENABLED=false`. The legacy mTLS DNS route stays on the MDM hostname
   for already installed profiles. Do not remove it until those devices retire.
   Keep schema additions on rollback; removing them breaks this Core version.
2. Provision public DNS: **A `dns.umitylmz.com` -> your deployment’s public IPv4 address**, TTL 300,
   DNS-only (Cloudflare grey cloud). Add AAAA only when the server has a verified,
   routed IPv6 address and HTTPS is reachable over IPv6. No unverified AAAA.
   Set `DNS_PUBLIC_HOST=dns.umitylmz.com` and
   `DNS_PUBLIC_URL=https://dns.umitylmz.com`. The repository does not provision
   public DNS records. Keep this host DNS-only so edge request logging, caches,
   WAF challenges or TLS policies cannot expose/interfere with the bearer path.
   Exception: the optional outage fallback in `deploy/cloudflare/dns-failover/`
   proxies only `/dns-query*` through a Worker; see its README for the trade-off.
3. Extend the publicly trusted TLS certificate SANs to cover the DNS hostname,
   retaining panel and MDM coverage. Use the existing certificate synchronization
   and renewal hook for `/etc/nginx/tls/fullchain.pem` and `privkey.pem`. The
   existing proxy maps external 443 to its 8443 listener and proxies DNS to 8053.
   Verify SNI externally: DNS must not request a client certificate; MDM must
   retain its behavior. GET/POST `/dns-query/{id}/{secret}` must reach Vidi DNS.
4. Verify redaction with a disposable **invalid** credential (never a real one)
   in both well-formed and malformed paths. Inspect proxy, DNS and Operations
   outputs; verify safe device attribution and no credential/query data. Test an
   upstream failure too. Do not use curl verbose/trace with real credentials.
5. Generate a new 32-byte secret-management value for `DNS_CREDENTIAL_KEY`
   (`openssl rand -hex 32` in the secret provisioning workflow), supply it to Core,
   then set `IOS_DNS_V2_ENABLED=true` for Admin. An unversioned existing global
   default becomes the v2 default; explicitly saved developer configurations keep
   their chosen mode. Confirm the effective developer preview. Missing/invalid
   `DNS_PUBLIC_URL` fails new v2 token issuance with 503; there is no MDM fallback.
   A missing/malformed credential key prevents v2 profile download.
6. Enroll one test iPad with a newly issued iOS token. Inspect the installed
   combined profile and verify Safari/native DNS reach the DNS hostname.
7. Verify the Blackbox chain, exact device attribution, auth logs, and persisted
   DNS observations. Verify MDM inventory and commands still work.
8. Test ordinary Wi-Fi, including after sleep/wake and reconnect.
9. Test a captive portal where practical: before login, after login, and after
   roaming. Record device OS and portal response behavior, including HTTP 200
   interception. Server tests cannot establish Apple network activation behavior.
10. Enroll a small batch and monitor failures, removal, and attribution.
11. Only then migrate legacy iPads by deliberate **re-enrollment**. This PR never
    replaces the original bootstrap profile, automatically modifies enrolled
    devices, or makes MDM-pushed standalone DNS the production migration strategy.

Setting the rollout flag false stops automatic v2-default selection for the
unversioned legacy global setting; explicitly saved v2 settings and frozen v2
tokens retain their mode. Keep both services/hosts operational while either kind
of enrolled device exists. A runtime default change cannot rewrite issued tokens.

## Future DoT

The DNS hostname is independent of MDM and can later expose TLS on 853 while DoH
continues on 443. URL credentials are HTTP-specific: DoT needs a separately reviewed
authentication/attribution mechanism. This change does not open port 853 or ship DoT.
