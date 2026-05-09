# Changelog

All notable changes to this project will be documented in this file.

## [0.3.0] - 2026-05-08
### Added
- **DNS Library Migration**: Moved `dns-plugin` from `github.com/miekg/dns` v1.1.62 to `codeberg.org/miekg/dns` v0.6.74 (v2 API with `dnsutil.SetReply`, rdata split, `netip.Addr`).
- **Login Rate Limiting**: `POST /api/auth/login` now limited to 5 requests per minute via slowapi.
- **DNS API Key Enforcement**: Backend refuses to start with empty `DNS_API_KEY` — unauthenticated DNS endpoints no longer allowed.
- **Docker Healthchecks**: Added health checks on nginx (curl), nanomdm (netcat), and dns-plugin (curl) in `docker-compose.yml`.
- **Configuration Reference**: `.env.example` with all 25+ environment variables documented with `[REQUIRED]`/`[SECRET]`/`[OPTIONAL]` markers.
- **Unit Tests**: 39 new tests in `backend/tests/` covering alert service, cert service, profile generator, IP intelligence, and passkey router.
- **Release Checklist**: `TODO.md` with prioritized remaining work across infrastructure, security, observability, and polish.

### Changed
- **Production Dockerfile**: Removed `--reload` from uvicorn CMD in `backend/Dockerfile`.
- **Pipeline Test**s: Added `pytest`, `pytest-asyncio`, and `pytest-cov` to `backend/requirements.txt`.

### Removed
- **DNS Auth Bypass**: The empty-key skip in `_require_dns_key()` has been removed — all DNS endpoints now require authentication.

## [0.2.0] - 2026-05-07
### Added
- **APNS Support**: Full Apple Push Notification service integration for real-time MDM commands.
- **Student IP Logging**: Captured real student IPs from DNS queries to bridge the "IP gap" for iOS devices.
- **Real-time Scoring**: Immediate suspicion scoring (VPN/Datacenter detection) on every DNS log.
- **Improved Monitoring**: Immediate profile removal detection via MDM `CheckOut` message.
- **Technical Docs**: Expanded documentation covering APNS configuration and IP logging mechanism.

### Fixed
- **ASN Data Type**: Fixed PostgreSQL `DataError` by ensuring ASN values are always cast to strings.
- **Profile Generator**: Made the APNS `Topic` field optional to maintain backward compatibility with pull-only setups.

## [0.1.0] - 2026-04-17
### Added
- Nginx reverse proxy configuration with mTLS support for NanoMDM.
- Background monitor service (via `apscheduler`) to detect silent devices during active schedules.
- `CA_CERT_PATH`/`CA_KEY_PATH` configuration support for CA certificate loading.
- Automated Docker log rotation to prevent disk bloat.
- PWA manifest and meta tags for "Install to Home Screen" support on iOS/Android.

### Fixed
- **MDM Profile Download**: Fixed `ValueError: error parsing asn1 value` by ensuring robust base64/PEM loading in `cert_service.py`.
- **MDM CA Loading**: Resolved enrollment 503 error by enabling file-based CA loading in `cert_service.py` and mounting certificates volume.
- **nano_devices Table**: Added graceful fallback and better error logging for `nano_devices` table queries.
- **Passkey Multi-device**: Enabled multiple passkeys per account with duplicate protection via `exclude_credentials`.
- **Passkey Multi-domain**: Implemented dynamic `rp_id` and `origin` detection.
- **Secrets Warnings**: Suppressed local Docker secret mount warnings on Windows hosts.
