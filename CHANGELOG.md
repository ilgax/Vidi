# Changelog

All notable changes to this project will be documented in this file.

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
