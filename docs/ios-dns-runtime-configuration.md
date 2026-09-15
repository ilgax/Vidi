# Runtime iOS enrollment DNS settings

Operations > iOS DNS payload controls the default for newly issued iOS enrollment
tokens. Developer access is required to read or save this Operations setting.
Teachers use the configured default. DNS overrides and previews require developer access. Saving a default uses the existing audit trail (`ios_dns.default_updated`)
and takes effect immediately, without restarting Core or deploying another release.

The enrollment profile always contains MDM, PKCS#12 identity, and managed DNS
payloads. These controls affect options inside the DNS payload and the containing
profile's System scope. They never disable an entire payload or alter Android VPN
behavior.

## Configuration contract

`GET /api/teacher/ios-dns-config` and `GET /api/dev/ios-dns-config` return the current
configuration, initial default, managed ServerURL, and a preview with an identity
UUID placeholder and redacted v2 credential suffix. `PUT /api/dev/ios-dns-config` validates and saves the default.
`POST /api/dev/ios-dns-config/preview` validates a draft without saving it. The shared
dashboard editor also previews drafts locally. Previews exclude identity contents.

New `POST /api/teacher/tokens` requests require `target_platform`, either `android`
or `ios`. Android requests cannot contain a non-null `ios_dns_config`. An iOS request
may omit `ios_dns_config` to snapshot the current default, or provide these options:

```json
{
  "payload_scope": "System",
  "dns_protocol": "HTTPS",
  "include_server_url": true,
  "auth_mode": "url_credential_v2",
  "url_string_probe": "http://captive.apple.com/hotspot-detect.html",
  "server_addresses": null,
  "include_identity": false,
  "on_demand_action": "Connect",
  "supplemental_match_domains": null,
  "allow_failover": null
}
```

`null` omits the corresponding array, action, or boolean key completely. In
particular, `allow_failover: false` emits `<false/>`; `null` emits no key. Empty
included lists are invalid. IP addresses are parsed, scoped IPv6 is rejected, and
domains are normalized to lowercase ASCII DNS names with optional `*.` prefixes.
Use punycode for internationalized names. Unsupported keys, enums, manually supplied
certificate UUIDs, raw plist, and certificate/key material are rejected.

The server resolves v2 ServerURL from `DNS_PUBLIC_URL` (legacy snapshots use `MDM_SERVER_URL`) and stores it with the options
at token creation. Neither a later default change nor a changed infrastructure URL
changes that token's DNS snapshot. PKCS#12 contents stay outside the snapshot.
Payload UUIDs are stable for the token's reserved device identity. DNS v2 reserves a credential separately and stores only its hash; previews redact the device-specific suffix. Legacy certificate experiments can still reference the mandatory PKCS#12 payload.

Apple's [managed DNS schema](https://github.com/apple/device-management/blob/release/mdm/profiles/com.apple.dnsSettings.managed.yaml)
requires ServerURL when DNSProtocol is HTTPS. Vidi supports omission for the
requested experiments, with a visible warning that installation or DNS may fail.
The DNS identity reference requires iOS/iPadOS 16+, and AllowFailover requires 26+.
The enrollment flow has no authoritative device OS version before download, so the
editor identifies these requirements without guessing the version from a browser
user agent. User scope is unsupported in this device-enrollment flow.

## DNS v2 activation

See [DNS v2](dns-v2.md) for the exact rollout, public hostname provisioning, secret-key requirements and re-enrollment migration. `IOS_DNS_V2_ENABLED` defaults false until infrastructure is ready. New v2 defaults omit server addresses and DNS identity linkage and include the captive probe. Existing snapshots remain unchanged.

## Historical runtime-configuration migration

Alembic revision `f6c7d8e9a0b1` follows `f5b6c7d8e9a0` and:

- Seeds `system_settings.ios_dns_payload` with the existing production options:
  System, HTTPS, managed URL, `23.94.105.198`, Vidi identity, and Connect.
- Adds token platform, DNS snapshot, and default/custom/legacy source metadata.
  A database trigger prevents later changes to these fields while permitting
  identity reservation, token expiration, and consumption.
- Marks pre-migration tokens with a null platform and `legacy` source. They retain
  dual-platform compatibility and a frozen copy of the migration-time DNS settings.
  New API requests cannot select the legacy state.
- Adds nullable `devices.ios_dns_config`. New iOS enrollment copies its snapshot
  here atomically through both Authenticate and DNS auto-enrollment, so deleting
  the token cannot erase the device's received configuration. Existing devices
  remain untouched; null means no receipt was recorded, not that DNS is disabled.

Use the normal deployment ordering: Admin migration before the new Core starts.
Do not leave the old token writer running during the migration: it does not supply
the newly required token fields. Compose gives Admin and Core the same resolved
`MDM_SERVER_URL`; standalone migration invocations must use that same value (or the
same `MDM_DOMAIN` fallback), because migration-time legacy snapshots are immutable.
No device re-enrollment or profile replacement is performed.

Rollback should retain the additive schema and its snapshots. An old Core ignores
platform restrictions and snapshots; prevent enrollment while rolling back, and
expire or revoke unused new tokens before reopening enrollment on an older version.
A schema downgrade removes configuration metadata, including device receipts.
The downgrade/re-upgrade is tested for schema reversibility, but cannot restore
discarded snapshots; restore a database backup if those records must be recovered.

## Verification

The tests cover schema validation, permissions, audit events, default/custom token
creation, SQL NULL on Android, immutable snapshots, optional plist key presence,
identity references, mandatory payloads, signing, download retries, cross-platform
rejection, both iOS receipt paths, and migration downgrade/re-upgrade. Core's new
PostgreSQL test runs in the existing CI integration job; Admin's migration test
uses the existing PostgreSQL test fixture.

The sample-data preview supports the editor, token creation, and token detail. UI
review includes desktop and 390px mobile widths. Local tests do not establish
successful physical iPad/iPhone installation for experimental combinations.
