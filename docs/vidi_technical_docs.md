# Vidi v1 — Technical Documentation

> 見張る (miharu) — to keep watch, to stand guard

## Table of Contents

1. [Project Overview](#1-project-overview)
2. [System Architecture](#2-system-architecture)
3. [Database Schema](#3-database-schema)
4. [Security Architecture](#4-security-architecture)
5. [Detection & Alerting](#5-detection--alerting)
6. [DNS Logging](#6-dns-logging)
7. [Technology Stack](#7-technology-stack)
8. [Bypass Analysis](#8-bypass-analysis)
9. [Version Roadmap](#9-version-roadmap)
10. [CV / Portfolio Notes](#10-cv--portfolio-notes)

---

## 1. Project Overview

Vidi is an open-source student device monitoring platform built for coaching and tutoring environments. A coaching teacher has approximately 80 students mostly on personal iPads. Vidi provides DNS-level activity logging, device heartbeat monitoring, enrollment management, and a real-time teacher dashboard.

### Name

Vidi is derived from 見張る (miharu), a Japanese verb meaning "to keep watch" or "to stand guard." The A is dropped following the YoRHa naming convention (NieR:Automata) — a real word with a letter removed and unusual capitalization to create a distinctive coined name. The capital H and R act as a bridge between the two parts of the original word.

### Core Principle

Deterrence through detection rather than technical enforcement. On personal unsupervised iOS devices, Apple's platform constraints prevent hard enforcement. Vidi makes bypass attempts visible and socially costly instead.

### Goals

- Log visited domains (DNS level) per student device
- Detect profile removal and VPN bypass attempts
- Prevent silent re-enrollment after profile removal
- Provide teacher with a real-time dashboard and push alerts
- Support multiple devices per student under one account
- Operate 24/7 with per-student configurable grace periods

### Out of Scope (v1)

- iOS screen time / per-app usage — FamilyControls entitlement requires supervision
- Blocking specific apps — requires supervised devices
- Android client — v2
- Windows/PC monitoring — v3
- Second device bypass — policy problem, not software

### Known Platform Limitations

| Limitation | Reason | Mitigation |
|-----------|--------|-----------|
| Profile removal unpreventable | Apple by design on personal unsupervised devices | Immediate detection + token system |
| Screen time data unavailable | FamilyControls entitlement requires supervision | DNS frequency estimation |
| Full tunnel residential VPN | DNS silence only, heartbeat looks clean | Yellow warning, pattern analysis |
| Firefox manual DoH | Browser-internal resolver bypasses system DNS | Canary domain disables it automatically |
| Tor browser | Internal onion routing bypasses DNS entirely | Practically useless for social media |
| Second device | Out of scope by definition | Teacher policy enforcement |
| iOS 26 URL Filter API | Requires supervision per Apple deployment docs | Not usable on personal unsupervised iPads |

---

## 2. System Architecture

### Components

| Component | Technology | Purpose |
|-----------|-----------|---------|
| MDM engine | NanoMDM (Go, open source) | Apple MDM protocol, device commands |
| Backend API | FastAPI (Python 3.12) | Auth, tokens, alerts, schedules, blocks |
| DNS server | CoreDNS + custom Go plugin | DoH server, domain logging, deduplication |
| Database | PostgreSQL 16 | All persistent data, keep forever |
| Teacher dashboard | Vue 3 + Vite + PWA | Web UI, real-time WebSocket updates, installable on Android tablet |
| Push notifications | Firebase Cloud Messaging | Teacher alerts on mobile |
| Reverse proxy | Nginx + Let's Encrypt | TLS termination, routing to internal services |
| CDN / IP hiding | Cloudflare proxy (free tier) | Hides VPS IP, prevents router-level blocking |
| IP intelligence | ipapi.is (free tier) | Detects VPN/datacenter IPs on heartbeat |
| Error tracking | Sentry (Python/Go/Vue SDKs) | Real-time error monitoring, performance tracing, session replay |

### Infrastructure

- Single VPS: Vultr $12/month (1 vCPU, 4GB RAM, 64GB NVMe)
- Ubuntu 24.04 LTS
- All internal services (FastAPI, PostgreSQL, NanoMDM) bind to 127.0.0.1 only
- Only Nginx exposed publicly on port 443
- Port 53 open for legacy DNS fallback only
- SSH key-only auth, UFW firewall
- Cloudflare proxy in front — students cannot find or block the VPS IP directly

### iOS Client (No App Required)

A single `.mobileconfig` profile containing three payloads, delivered to students via a teacher-generated enrollment link:

1. **DNSSettings payload (DoH)** — routes all system DNS through Vidi's CoreDNS server. Carries the `X-Device-ID` header so DNS logs are linkable to the device from the moment the profile is installed, before MDM enrollment completes.
2. **PKCS#12 identity payload** — per-device RSA-2048 certificate signed by the Vidi CA. CN = `str(pre_device_id)`. This is the device's identity credential for MDM — iOS presents it on every NanoMDM checkin via mutual TLS (`SignMessage: True`), proving the message originated from the specific enrolled device.
3. **MDM enrollment payload** — enrolls the device with NanoMDM. Pull-based polling (no APNS). `CheckOutWhenRemoved: True` causes iOS to send a `CheckOut` MDM message when the profile is deleted, which Vidi detects immediately as a removal event.

All three payloads are combined in one profile. Removing the profile removes all three simultaneously. The DoH payload operates at MDM priority level — higher than any user-installed DNS profile.

### iOS DNS Priority Order

1. Captive portal resolution (always wins, can't override)
2. **MDM/enterprise pushed DNS** ← Vidi's DoH profile sits here
3. User-installed DoH profiles ← student cannot override Vidi from here
4. Per-domain resolvers
5. Router/DHCP DNS

### Android Client (Kotlin App)

A native Kotlin/Compose application installed via APK, designed for students on Android devices:

1. **QR Enrollment**: Students scan a teacher-generated QR code. The app extracts the token, fetches a unique `ANDROID_ID`, and registers with the backend via `POST /api/mdm/enroll`.
2. **DataStore Persistence**: The device ID and enrollment status are persisted locally using Jetpack DataStore.
3. **Background Heartbeat**: Uses `WorkManager` to schedule a periodic background task (every 15 minutes) that hits `POST /api/mdm/checkin`. This allows the server to verify the app is still installed and active.
4. **Push-Based Wakeup (FCM)**: The backend can trigger an immediate check-in by sending a silent data push via Firebase Cloud Messaging. The app's `VidiMessagingService` catches this payload and executes a check-in even if the device is in deep sleep (Doze mode).
5. **Private DNS Support (v1.1)**: Students manually configure the Vidi DoH hostname in Android's "Private DNS" settings.
6. **VpnService (Planned v2)**: Future versions will use the Android `VpnService` API to force all DNS traffic through Vidi automatically, removing the need for manual DNS configuration.

### APNS / Real-Time Communication

Vidi uses the Apple Push Notification service (APNs) for real-time MDM commands (lock, wipe, query) and reliable monitoring.

#### Configuration
1. **Provision APNS Certificate**: Use `mdmctl` or a similar tool to generate a CSR, sign it with a vendor certificate, and obtain the final push certificate from Apple's Push Certificates Portal.
2. **Set MDM_PUSH_TOPIC**: Add the push topic (e.g. `com.apple.mgmt.External.<guid>`) to your `.env` file as `MDM_PUSH_TOPIC`. This is automatically included in all new `.mobileconfig` profiles.
3. **Upload to NanoMDM**: Concatenate your push certificate and unencrypted private key into a single PEM file and upload it to NanoMDM:
   ```bash
   curl -u "nanomdm:<NANOMDM_API_KEY>" -T apns_combined.pem https://mdm.sayackac.net/v1/pushcert
   ```

#### Fallback (Polling)
If `MDM_PUSH_TOPIC` is not set or the certificate is missing, NanoMDM remains functional in "pull-based" polling mode, but commands like `DeviceLock` will only execute when the device naturally checks in.

### NanoMDM Webhook Events

NanoMDM is configured with `-webhook-url http://backend:8000/api/mdm/event?key=<secret>`. The backend handles four topics:

| Topic | When it fires | Vidi action |
|-------|---------------|--------------|
| `mdm.Authenticate` | Device first contacts NanoMDM after profile install | Reads cert CN from `nano_devices.identity_cert` (shared PostgreSQL), resolves `pre_device_id`, creates `Device` row, marks token used |
| `mdm.TokenUpdate` | Device completes enrollment; also fires on re-enrollment | Updates `last_checkin` and push token; retries device creation if `Authenticate` had a race condition |
| `mdm.Connect` | Device polls or responds to push | Updates `last_checkin`, runs suspicion scoring (DNS-silence + prior-alert signals) |
| `mdm.CheckOut` | Student removes the profile | Immediately marks device `removed`, creates `removed` alert, broadcasts WebSocket event, sends FCM push if score ≥ threshold |

The UDID → student link is resolved at `Authenticate` time: NanoMDM stores the device's identity cert PEM in its `nano_devices` table (shared PostgreSQL, `nano_` prefixed). Vidi reads that PEM, extracts the CN (`= str(pre_device_id)`), and finds the corresponding enrollment token.

### Student IP Logging via DNS Queries

Vidi now captures the student's real IP address directly from their DNS queries. This addresses the "IP gap" where MDM heartbeats might not consistently provide the client IP, especially for iOS devices.

#### Mechanism:
1.  **DNS Proxy Capture:** The `dns-plugin` (Go) now extracts the client's IP address from the incoming DoH request headers.
2.  **Forwarding to Backend:** This IP address is included in the payload sent to the backend's `/api/dns/log` endpoint.
3.  **Backend Processing:**
    *   The backend's `DNSLogCreate` schema and `ingest_dns_log` endpoint are updated to accept this IP.
    *   Upon receiving a DNS log entry with an IP, the backend updates the corresponding `Device` record with `last_ip`, `last_asn`, and `last_ip_type`.
    *   The backend then calls the IP intelligence service (`ipapi.is`) to resolve details about the IP address.
    *   The suspicion scoring logic is triggered, using the IP intelligence data to detect VPNs, Tor exit nodes, or datacenter IPs.

#### Benefits:
*   **Enhanced Detection:** Provides immediate IP intelligence for *every* DNS query, not just MDM heartbeats. This means VPN or datacenter bypasses are detected faster and more reliably, even for devices that do not send frequent MDM check-ins.
*   **Complete Picture:** Offers a more comprehensive view of device network activity by correlating DNS usage with network origin.

---

## 3. Database Schema

All tables use UUID primary keys except `dns_logs` which uses `bigserial` for write performance at scale.

### users

| Column | Type | Constraints | Notes |
|--------|------|-------------|-------|
| id | uuid | PK, default gen_random_uuid() | |
| name | text | nullable | Display name; login identifier for dev/teacher |
| surname | text | nullable | |
| password_hash | text | NOT NULL | bcrypt hash |
| role | text | NOT NULL | 'dev' or 'teacher' or 'student' |
| created_by | uuid | FK→users, nullable | NULL only for dev account |
| created_at | timestamptz | NOT NULL, default now() | |
| is_active | bool | NOT NULL, default true | Soft delete flag |
| fcm_token | text | nullable | Browser FCM registration token; NULL until teacher grants notification permission |

No email column — users are identified by name. Login uses `name` + `password`. Teachers are created by dev. Students are created by teachers. The created_by chain is the source of truth for all permission checks.

### devices

| Column | Type | Constraints | Notes |
|--------|------|-------------|-------|
| id | uuid | PK | |
| student_id | uuid | NOT NULL, FK→users | Owner |
| udid | text | UNIQUE NOT NULL | Apple device identifier from MDM |
| platform | text | NOT NULL | 'ios' or 'android' |
| name | text | nullable | e.g. "Ilgaz's iPad" |
| model | text | nullable | e.g. "iPad mini 6" |
| os_version | text | nullable | e.g. "18.3.1" |
| last_checkin | timestamptz | nullable | Last successful MDM heartbeat |
| last_ip | text | nullable | Source IP of last heartbeat |
| last_asn | text | nullable | ASN of last heartbeat IP |
| last_ip_type | text | nullable | 'residential', 'datacenter', 'vpn', 'tor', 'unknown' |
| grace_period_mins | int | NOT NULL, default 20 | Per-student configurable |
| status | text | NOT NULL, default 'active' | 'active', 'silent', 'vpn_suspected', 'removed' |
| enrolled_at | timestamptz | NOT NULL, default now() | |

### enrollment_tokens

| Column | Type | Constraints | Notes |
|--------|------|-------------|-------|
| id | uuid | PK | |
| token | text | UNIQUE NOT NULL | secrets.token_urlsafe(6) — short URL-safe string |
| student_id | uuid | NOT NULL, FK→users | Which student this token is for |
| created_by | uuid | NOT NULL, FK→users | Teacher who generated it |
| created_at | timestamptz | NOT NULL | When the token was generated |
| expires_at | timestamptz | NOT NULL | created_at + 15 minutes |
| used_at | timestamptz | nullable | NULL = not yet used |
| device_id | uuid | FK→devices, nullable | Set when token is consumed at enrollment |
| pre_device_id | uuid | nullable | Assigned on first profile download; becomes the Device PK so DNS logs recorded before MDM enrollment link correctly |
| identity_p12 | bytea | nullable | Per-device PKCS#12 identity bundle (DER). Generated once on first profile download, reused on subsequent downloads. CN = str(pre_device_id). Encrypted with a password derived from pre_device_id. |

Token is single-use and 15-minute expiry. A student cannot re-enroll after profile removal without a teacher-generated token.

**Enrollment flow with NanoMDM:**
1. Teacher generates token → student opens the profile URL
2. Backend generates `pre_device_id` + PKCS#12 cert (CN = `str(pre_device_id)`), stores both in the token row
3. Student installs the profile → iOS sends `Authenticate` to NanoMDM
4. NanoMDM stores the device cert PEM in `nano_devices.identity_cert`; fires `mdm.Authenticate` webhook
5. Backend reads cert from `nano_devices`, extracts CN, finds token by `pre_device_id`, creates `Device` row, marks token used
6. iOS sends `TokenUpdate` → backend updates `last_checkin`; device is fully active

### dns_logs

| Column | Type | Constraints | Notes |
|--------|------|-------------|-------|
| id | bigserial | PK | NOT uuid — sequential is faster at 60k inserts/day |
| device_id | uuid | NOT NULL, FK→devices | |
| domain | text | NOT NULL | Root domain only, e.g. instagram.com |
| queried_at | timestamptz | NOT NULL, default now() | |
| blocked | bool | NOT NULL, default false | Was this domain blocked by a block_rule |

**Index**: `CREATE INDEX ON dns_logs (device_id, queried_at DESC);`

**Deduplication**: handled entirely in CoreDNS plugin memory. Same domain+device within 5 minutes is dropped before the log endpoint is called. The API endpoint must NOT deduplicate — it trusts the plugin.

**Root domain normalisation**: `cdn-0.instagram.com` → `instagram.com`. Done in CoreDNS plugin, not in the API.

**Retention**: never auto-delete. Delete only via CASCADE when the student user account is deleted.

**Estimated volume**: ~60,000–80,000 rows/day for 80 students after deduplication. ~1.5MB/day. ~540MB/year.

### alerts

| Column | Type | Constraints | Notes |
|--------|------|-------------|-------|
| id | uuid | PK | |
| device_id | uuid | NOT NULL, FK→devices | |
| type | text | NOT NULL | 'removed', 'silent', 'vpn_suspected' |
| score | int | NOT NULL | Suspicion score at time of alert generation |
| triggered_at | timestamptz | NOT NULL, default now() | |
| resolved_at | timestamptz | nullable | NULL = unresolved, set when teacher dismisses |
| acknowledged | bool | NOT NULL, default false | Teacher has seen it |

### block_rules

| Column | Type | Constraints | Notes |
|--------|------|-------------|-------|
| id | uuid | PK | |
| domain | text | NOT NULL | e.g. instagram.com |
| student_id | uuid | FK→users, nullable | NULL = applies to all students under this teacher |
| created_by | uuid | NOT NULL, FK→users | Teacher who created it |
| active | bool | NOT NULL, default true | Toggle without deleting |
| created_at | timestamptz | NOT NULL, default now() | |

### schedules

| Column | Type | Constraints | Notes |
|--------|------|-------------|-------|
| id | uuid | PK | |
| student_id | uuid | NOT NULL, FK→users | |
| days_of_week | int[] | NOT NULL | Array, 0=Sun through 6=Sat |
| start_time | time | NOT NULL | Local time in student's timezone |
| end_time | time | NOT NULL | Local time in student's timezone |
| timezone | text | NOT NULL | IANA timezone, e.g. 'Europe/Istanbul' |

Schedules are used by the alert service to determine whether DNS silence is suspicious. Silence outside of schedule hours is expected and should not score.

### passkey_credentials

| Column | Type | Constraints | Notes |
|--------|------|-------------|-------|
| id | uuid | PK | |
| user_id | uuid | NOT NULL, FK→users | Owner (teacher or dev only) |
| credential_id | bytea | UNIQUE NOT NULL | Raw credential ID returned by authenticator |
| public_key | bytea | NOT NULL | CBOR-encoded public key, passed to py_webauthn for verification |
| sign_count | bigint | NOT NULL, default 0 | Monotonically increasing — used to detect cloned authenticators |
| aaguid | text | NOT NULL, default '' | Authenticator make/model identifier (informational) |
| created_at | timestamptz | NOT NULL, default now() | |

Passkeys allow teachers and devs to sign in without a password using biometrics or device PIN (e.g. Samsung Pass, Windows Hello, Touch ID). Students are blocked from registering passkeys at the endpoint level.

---

## 4. Security Architecture

### Permission Hierarchy

```
dev (79969769+ilgax@users.noreply.github.com)
  └── teacher  (users.created_by = dev.id)
        └── student  (users.created_by = teacher.id)
```

| Role | Permissions | Restrictions |
|------|-------------|-------------|
| dev | Full access to everything. X-Impersonate JWT claim bypasses all checks. | — |
| teacher | Create/manage students. Generate tokens. View logs. Set blocks and schedules. Send alerts. | Only own students (created_by = self). Cannot access other teachers' data. |
| student | Read own DNS logs. View own device status. | Read-only. Cannot modify anything. Cannot see other students. |

**Hierarchy enforcement rule**: every teacher-scoped database query must JOIN through the created_by chain. It is not sufficient to check the teacher's role in middleware — the query itself must verify ownership.

### JWT Authentication

- All protected endpoints require `Authorization: Bearer <token>` header
- Token payload: `{ "sub": user_id, "exp": expiry }`
- Dev override: token payload may include `"impersonate": target_user_id` — skip all permission checks and act as that user
- Token expiry: 480 minutes (8 hours) by default, configurable via env
- 401 is reserved exclusively for invalid/missing JWT. The dashboard axios interceptor redirects to /login on 401. Wrong passwords and wrong current passwords use 422 to avoid triggering this redirect.

### WebAuthn / Passkey Authentication

Teachers and devs can register a passkey (biometrics/PIN via FIDO2 platform authenticator) after initial password login. Subsequent logins can use passkey instead of password.

**Flow — Registration:**
1. `POST /api/auth/passkey/register/begin` (JWT required) — server generates a challenge, stores it in memory with 5-min TTL keyed by user_id, returns WebAuthn registration options
2. Browser calls `navigator.credentials.create()` via `@simplewebauthn/browser` — platform authenticator (Samsung Pass, Windows Hello, etc.) creates a key pair and attestation
3. `POST /api/auth/passkey/register/complete` (JWT required) — server verifies attestation using `py_webauthn`, stores `credential_id` (bytea) and `public_key` (CBOR bytea) in `passkey_credentials`

**Flow — Authentication:**
1. `POST /api/auth/passkey/auth/begin` (public) — server generates challenge, stores it keyed by a random `session_key`, returns options + session_key. Uses empty `allow_credentials=[]` (discoverable credentials) so the browser presents all passkeys for this RP without needing an email.
2. Browser calls `navigator.credentials.get()` — platform authenticator signs the challenge
3. `POST /api/auth/passkey/auth/complete` (public) — server decodes credential ID from the assertion, looks up `PasskeyCredential` by `credential_id` bytes, verifies assertion using stored public key, updates `sign_count` (clone detection), returns JWT

**Implementation notes:**
- `py_webauthn` 2.7.x: all binary struct fields are `bytes`, not Base64URLStrings — decode with `base64url_to_bytes()` before constructing structs
- `@simplewebauthn/browser` 9.0.1: `startRegistration(options)` and `startAuthentication(options)` take options directly, not wrapped in `{ optionsJSON }` (that wrapper was added in v10+)
- Challenge store is DB-backed (`passkey_challenges` table with TTL-based expiry) — survives restarts

### MDM Device Authority

The MDM checkin uses **device authority**: each device authenticates using a unique identity certificate rather than a shared secret or API key.

**Certificate lifecycle:**
1. The Vidi CA (RSA-4096, self-generated, stored as base64 PEM in env) is loaded at startup via `cert_service.py`.
2. On first profile download, `generate_device_p12()` creates a per-device RSA-2048 cert signed by the CA. CN = `str(pre_device_id)`. Stored as BYTEA in `enrollment_tokens.identity_p12`.
3. The cert is embedded in the `.mobileconfig` as a `com.apple.security.pkcs12` payload.
4. `SignMessage: True` in the MDM payload causes iOS to sign every MDM message body with the device's private key. NanoMDM verifies the signature.
5. Re-downloads of the same enrollment token return the same PKCS#12 (idempotent).

**Why this matters:** a replay attack or a device pretending to be another device cannot forge a valid signature without the private key, which never leaves the enrolled iPad.

**CA operations note:** back up `vidi_ca.key` externally. Losing it requires re-generating the CA, which invalidates all enrolled device certs — every student would need to re-enroll.

### API Security Rules

- Unknown routes return 404, not 401 — do not confirm that a route exists
- Rate limiting: 100 req/min per IP on teacher routes, 10 req/min on enrollment routes
- Enrollment tokens: cryptographically random short string (secrets.token_urlsafe(6)), 15-minute expiry, single-use
- All endpoints validate that the requesting user owns the resource being accessed
- NanoMDM webhook endpoint (`POST /api/mdm/event`) authenticated via shared secret query parameter — no JWT, internal Docker network only

### Infrastructure Security

- SSH key-only authentication, no password auth
- UFW: allow 22 (SSH), 443 (HTTPS), 53 (DNS fallback) only
- All internal services bind to 127.0.0.1
- Nginx is the only internet-facing process
- Cloudflare proxy hides VPS IP from students
- TLS certificate pinned in .mobileconfig profile

### Profile Security

- MDM + DoH + device identity cert combined in single profile — removing the profile removes all three simultaneously
- Profile optionally signed with Apple Developer certificate
- DoH at MDM priority level overrides user-installed DNS profiles
- `CheckOutWhenRemoved: True` — profile removal fires an immediate MDM `CheckOut` message to NanoMDM, which triggers a `removed` alert in Vidi before the grace period expires
- Canary domain `use-application-dns.net` returns NXDOMAIN → Firefox disables its internal DoH automatically

---

## 5. Detection & Alerting

### Suspicion Scoring

The alert service runs after every device checkin and calculates a suspicion score. Multiple signals are combined to reduce false positives.

All score weights and thresholds are configurable via environment variables — no code change required.

| Signal | Default Score | Env Var | Detection Method |
|--------|--------------|---------|-----------------|
| ASN changed to datacenter/VPN provider | +3 | `SCORE_DATACENTER_ASN` | ipapi.is classification on checkin IP |
| Known VPN provider ASN | +3 | `SCORE_VPN_PROVIDER` | ipapi.is vpn=true (stacks with above → +6, FCM push) |
| IP outside expected country | +4 | `SCORE_FOREIGN_COUNTRY` | ipapi.is country != EXPECTED_COUNTRY (default 'TR') |
| Residential IP on foreign ASN | +2 | `SCORE_FOREIGN_RESIDENTIAL` | residential type but country != EXPECTED_COUNTRY (stacks with country → +6 total) |
| DNS silence during active schedule hours | +2 | `SCORE_DNS_SILENCE` | No dns_logs rows for device in last grace_period_mins during scheduled hours |
| Device has prior unresolved alert | +1 | `SCORE_PRIOR_ALERT` | alerts table has unresolved row for this device |

Thresholds (also env-configurable):
- score >= `ALERT_THRESHOLD` (default 4): create alert, update device status
- score >= `FCM_THRESHOLD` (default 6): create alert, update device status, send FCM push to teacher

Profile removal detection is separate from scoring and has two paths:
1. **Immediate (primary):** iOS sends `CheckOut` MDM message when profile is deleted → NanoMDM webhook → device marked `removed` + alert created within seconds, regardless of score or grace period.
2. **Timeout fallback:** `check_removal()` is implemented for devices that go silent without sending `CheckOut` (e.g. battery dead, no network). Not yet called automatically — a periodic background task should invoke it for all active devices. This is the only path that depends on `grace_period_mins` for removal detection.

### Device Status Transitions

```
enrolled → active (first checkin with DNS queries)
active → silent (checkin OK but no DNS during active hours)
active → vpn_suspected (checkin from datacenter/VPN IP)
active → removed (no checkin within grace period)
silent → active (DNS queries resume)
silent → removed (no checkin within grace period)
vpn_suspected → active (next clean checkin)
removed → active (new enrollment via token)
```

### Grace Periods

- Default: 10 minutes per device
- Configurable per student in teacher dashboard
- Context-aware: tighter during scheduled monitoring hours, looser outside
- Rationale: a reliable student with consistent behaviour gets a tighter grace period; a student who frequently has connectivity issues gets a longer one

### Alert Types

| Type | Trigger | Teacher Action |
|------|---------|---------------|
| removed | No checkin beyond grace period | Confront student, require re-enrollment |
| silent | Checkin OK, no DNS during active hours | Warning |
| vpn_suspected | Checkin from datacenter/VPN IP | Warning or confrontation |

---

## 6. DNS Logging

### CoreDNS Plugin Pipeline

For every DNS query received over DoH:

1. Extract device identifier from query metadata (set during enrollment)
2. Check in-memory deduplication cache: same domain + same device within 5 minutes? → drop silently
3. Extract root domain: `cdn-0.instagram.com` → `instagram.com`, `api.twitter.com` → `twitter.com`
4. Check block_rules table (cached in memory, refreshed periodically): is this domain blocked for this device? → return NXDOMAIN
5. Log to PostgreSQL via HTTP POST to `/api/dns/log`: device_id, domain, queried_at, blocked
6. Forward query to upstream resolver (1.1.1.1) and return result to device

### Volume Estimates (80 Students)

| Metric | Value | Assumptions |
|--------|-------|-------------|
| Raw queries/device/day | ~7,200 | 1 query/device every 12 seconds while active |
| Raw queries total/day | ~576,000 | 80 students × 7,200 |
| After deduplication | ~60,000–80,000 | ~85–90% reduction |
| Storage per row | ~78 bytes | bigserial + uuid + text + timestamptz + bool |
| Storage per day | ~5.5MB raw, ~1.5MB deduplicated | |
| Storage per month | ~45MB | |
| Storage per year | ~540MB | Well within 80GB VPS disk |

### Battery & Data Impact Per Device

| Resource | Daily Cost | Notes |
|----------|-----------|-------|
| Battery | +1–3% | Negligible — DNS queries are tiny HTTPS requests |
| Mobile data | ~650–750KB/day | Less than one Instagram reel |
| Mobile data/month | <30MB | |

### DNS Stats API

`GET /api/teacher/dns-stats` returns aggregate statistics for a teacher's devices without cursor pagination overhead. Parameters: `device_id`, `since`, `until`, `top_n` (1–50, default 10). Response shape:

```json
{
  "data": {
    "total": 14832,
    "blocked": 207,
    "top_domains": [
      {"domain": "instagram.com", "count": 1420, "blocked_count": 0},
      {"domain": "tiktok.com",    "count":  984, "blocked_count": 984}
    ]
  }
}
```

Two separate SQL queries are issued — one `COUNT / COUNT FILTER` for totals, one `GROUP BY domain ORDER BY count DESC LIMIT n` for top domains. Both share the same ownership JOIN chain (device → student → teacher.created_by).

### Real-Time Dashboard Updates (WebSocket)

`GET /api/ws?token=<jwt>` upgrades to a WebSocket connection. Teachers and devs only — students are rejected with 4008. The server maintains a `ConnectionManager` singleton (`app/core/ws_manager.py`) mapping `teacher_id → list[WebSocket]`.

Two event types are broadcast:
- `{"type": "dns_log", "data": DNSLogRead}` — emitted from `dns.py` after every successfully committed DNS log row
- `{"type": "alert", "data": AlertRead}` — emitted from `alert_service.py` after every new alert is flushed

The backend resolves the owning teacher via a `SELECT users.created_by FROM devices JOIN users` chain before broadcasting, so each event is only sent to the teacher who owns that device. The dashboard composable (`useWebSocket.ts`) auto-reconnects after 3 seconds on unexpected disconnect and cleans up on component unmount.

### Screen Time Estimation

Since iOS does not expose screen time data to third-party MDMs on unsupervised devices, Vidi estimates active time from DNS query density:

| App Type | Estimate Accuracy | Method |
|----------|-----------------|--------|
| Social media (Instagram, TikTok) | ±5–10 min | Continuous CDN queries while app is active |
| Streaming (YouTube, Netflix) | ±10 min | Burst at load, periodic keepalive during playback |
| Online games | Session start only | DNS burst at launch, then silence |
| Offline games | Not detectable | No DNS queries generated |
| Browsers | Unreliable | Only new page loads generate unique queries |

---

## 7. Technology Stack

### Backend (Python 3.12 + FastAPI)

| Library | Version | Purpose |
|---------|---------|---------|
| fastapi | 0.135.2 | Web framework, automatic OpenAPI docs |
| uvicorn[standard] | 0.42.0 | ASGI server |
| sqlalchemy[asyncio] | 2.0.48 | Async ORM |
| alembic | 1.18.4 | Database migrations |
| asyncpg | 0.31.0 | Async PostgreSQL driver |
| python-jose[cryptography] | 3.5.0 | JWT creation and verification |
| bcrypt | 4.2.1 | Password hashing |
| webauthn | 2.7.1 | WebAuthn/FIDO2 server-side (passkey registration + verification) |
| httpx | 0.28.1 | Async HTTP client for ipapi.is calls |
| python-multipart | 0.0.22 | Form data parsing |
| pydantic-settings | 2.13.1 | Environment variable management |
| slowapi | 0.1.9 | Rate limiting |
| email-validator | 2.3.0 | Email validation in Pydantic schemas |
| firebase-admin | 7.3.0 | FCM push notifications via Google service account |
| cryptography | ≥42.0 | RSA key generation, X.509 cert creation, PKCS#12 serialisation for device identity certs |

### NanoMDM (Go)

NanoMDM is the Apple MDM protocol server. It runs as a sidecar Docker service built from source (pinned to v0.9.0). Configuration:

| Flag | Value | Purpose |
|------|-------|---------|
| `-storage pgsql` | shared PostgreSQL | Stores device enrollment state in `nano_` prefixed tables |
| `-webhook-url` | `http://backend:8000/api/mdm/event?key=…` | Posts MDM lifecycle events to Vidi backend |
| `-disable-push` | — | No APNS — devices poll on their own schedule |
| `-retro` | — | Allows retroactive cert-device association on re-enrollment |
| `-api` | `NANOMDM_API_KEY` | Secures NanoMDM's management API |

NanoMDM's PostgreSQL tables (`nano_devices`, `nano_cert_auth_associations`, etc.) are created automatically on startup using `CREATE TABLE IF NOT EXISTS`. They coexist with Vidi's Alembic-managed tables without conflict.

### DNS Plugin (Go)

CoreDNS plugin (~150 lines of Go). Must be written in Go because CoreDNS is Go and plugins must be compiled into the binary. Handles:
- DoH request parsing
- In-memory deduplication cache (5-minute window)
- Root domain normalisation
- Block rule checking (cached)
- Logging to backend via HTTP POST
- Upstream forwarding to 1.1.1.1

### Dashboard (Vue 3)

Vue 3 + Vite + Tailwind CSS v4 + PWA. Installable on teacher's Android tablet as a home screen app.

| Library | Version | Purpose |
|---------|---------|---------|
| vue | 3.5.30 | UI framework |
| vue-router | 5.0.4 | Client-side routing |
| pinia | 3.0.4 | State management (auth store) |
| axios | 1.14.0 | HTTP client, JWT injection, 401 redirect |
| @simplewebauthn/browser | 9.0.1 | WebAuthn client (passkey registration + authentication) |
| qrcode | 1.5.4 | QR code canvas rendering for enrollment token display |
| firebase | 12.11.0 | FCM browser SDK — token registration, foreground message handling |
| tailwindcss | 4.2.2 | Utility CSS |

### JetBrains IDEs

| IDE | Used For |
|-----|----------|
| PyCharm Professional | FastAPI backend (student license) |
| GoLand | CoreDNS plugin in Go (student license) |
| WebStorm | Vue 3 PWA dashboard (student license) |

### Repository Structure

```
vidi/
├── backend/      ← FastAPI Python app
├── dashboard/    ← Vue 3 PWA
├── dns-plugin/   ← CoreDNS plugin in Go
├── nanomdm/      ← NanoMDM Dockerfile (built from source, v0.9.0)
├── profiles/     ← .mobileconfig XML templates
├── docs/         ← documentation
├── docker-compose.yml
└── .env
```

---

## 8. Bypass Analysis

Conducted from the perspective of a motivated student with technical knowledge and willingness to spend ~$4/month on tools.

| Attack | What happens technically | Detected? | How realistic? |
|--------|------------------------|-----------|---------------|
| Remove .mobileconfig profile | MDM unenrollment fires immediately | Yes — instantly | Very — trivial to do |
| Re-enroll silently after removal | Requires teacher-generated token | Yes — impossible without teacher | Yes — but now gated |
| Full tunnel VPN (e.g. ProtonVPN) | DNS goes silent + checkin IP becomes datacenter | Yes — dual signal, score +6 | Yes — common |
| Split tunnel VPN (app-level) | DNS still routes through Vidi (IP routing, not DNS) | N/A — not a bypass | Yes — common |
| Full tunnel residential VPN | DNS silent only, checkin IP looks residential | Partial — score +2 only, yellow warning | Unlikely — expensive and complex |
| Firefox manual DoH setting | Only browser DNS affected, all apps still logged | Partial | Low — bad UX for student |
| Canary domain present | Firefox checks `use-application-dns.net` → NXDOMAIN → disables internal DoH | Yes — automatic | N/A — auto-mitigated |
| Tor Browser | Onion routing bypasses DNS entirely | Partial — DNS silence | Near zero — too slow, sites block Tor |
| Router-level block of Cloudflare IPs | Kills DoH AND MDM checkin simultaneously | Yes — full silence alert | Low — breaks entire family's internet |
| Second device (unmonitored) | Completely outside scope | No | High — policy problem, not technical |
| Social engineering teacher for token | 15-minute expiry limits window | Partial | Possible but difficult |
| Factory reset iPad | Profile gone, device wiped | Yes — MDM CheckOutWhenRemoved fires pre-reset | Nuclear option — student loses everything |
| API enumeration / scanning | 404 on unknown routes, rate limiting | Yes — rate limited | Possible but fruitless |

### Remaining Gap

The only unmitigated technical gap is a full-tunnel residential VPN (e.g. ProtonVPN Plus with a residential exit node). The heartbeat IP looks clean, and detection relies solely on DNS silence. This is expensive (~$10/month) and complex to set up for a typical student.

### Why Not Enforce Instead of Detect

Apple's iOS platform on **personal unsupervised devices** does not allow:
- Preventing profile removal
- System-wide content filtering (NEFilterDataProvider requires supervision)
- Always-on VPN enforcement (requires supervision)
- Screen time data access (FamilyControls entitlement requires supervision)

This is the same constraint faced by commercial parental control products (Qustodio, Bark, etc.) on BYOD iOS devices. Detection + social cost is the industry-standard approach for this deployment model.

---

## 9. Version Roadmap

### v1 — iOS/iPadOS (Current)

Core platform targeting personal unsupervised iPads.

- NanoMDM backend (pull-based, no APNS required for v1) — **complete**
- FastAPI backend with full REST API — **complete**
- PostgreSQL with full data retention — **complete**
- CoreDNS DoH plugin with in-memory deduplication — **complete**
- .mobileconfig profile generator (DoH + PKCS#12 identity + MDM payloads) — **complete**
- Enrollment token system (15-minute expiry, single-use, QR code display) — **complete**
- Device authority via per-device RSA-2048 identity certs (Vidi CA) — **complete**
- Pull-based heartbeat monitoring via NanoMDM webhook (mdm.Connect) — **complete**
- Immediate profile removal detection via CheckOut webhook — **complete**
- Per-student configurable grace periods — **complete**
- IP intelligence via ipapi.is (VPN/datacenter detection) — **complete**
- Multi-signal suspicion scoring system — **complete**
- Vue 3 PWA teacher dashboard with real-time WebSocket updates — **complete (PWA manifest pending)**
- WebAuthn/passkey authentication for teacher dashboard — **complete**
- DNS stats (total queries, blocked count, top domains per device) — **complete**
- FCM push notifications to teacher — **complete**
- Cloudflare proxy for VPS IP hiding — pending production deployment
- Canary domain for automatic Firefox DoH disable — **complete**
- Sentry error tracking across all 3 components (Python/FastAPI, Vue, Go) — **complete**

### Sentry Error Tracking

Vidi uses Sentry for real-time error monitoring, performance tracing, and session replay across all three components:

| Component | SDK | Features |
|-----------|-----|----------|
| Backend (Python) | `sentry-sdk[fastapi]` 2.49+ | Unhandled exceptions, structured log forwarding, 100% transaction tracing, ASGI middleware |
| Dashboard (Vue) | `@sentry/vue` | Browser errors, component tracking, session replay (10% session, 100% on error), Vue Router tracing |
| DNS Proxy (Go) | `sentry-go` v0.46+ | Panic capture, net/http middleware tracing, slog-based breadcrumbs |

**Configuration:** Single DSN via `SENTRY_DSN` env var with `SENTRY_ENVIRONMENT` tagging (development/production). No separate DSNs needed — Sentry handles routing by environment tag.

**Testing:** Dev-only endpoint `POST /api/dev/sentry-test` triggers a test event. Dashboard testing via browser console: `throw new Error("Sentry test")`.

### v2 — Android

Extends monitoring to Android devices with deeper integration than iOS.

- Flutter app with Kotlin platform channel for VpnService API
- Capacitor + UsageStatsManager for real screen time data (no estimation)
- VPN service termination = immediate direct alert (not indirect DNS silence)
- DevicePolicyManager device admin to prevent silent uninstall
- Cross-reference app usage vs DNS queries to detect split-tunnel bypass

### v3 — PC / Windows

Browser-level monitoring for Windows PCs used in coaching sessions.

- Browser extension (Chrome + Firefox) for domain logging
- Canary domain approach for Firefox DoH
- No system-wide monitoring (out of scope — personal PCs)

### Future

- iOS 26 URL Filter API integration if Apple removes the supervision requirement
- Full URL logging (path + query string) not just domain
- **Auth migration to Clerk**: Replace custom JWT + WebAuthn with Clerk's managed auth service. Provides passkey/login UI out of the box, removes ~300 lines of auth code (`passkey.py`, login endpoint, JWT logic, `PasskeyCredential` + `PasskeyChallenge` models). Role system (`dev`/`teacher`/`student`) and `created_by` chain stay custom — Clerk handles identity, Vidi handles authorization. Free tier: 10k MAU (Vidi has ~2). Mitigates maintenance burden of WebAuthn specification drift and authenticator compatibility issues.

---

## 10. CV / Portfolio Notes

Vidi is designed to be both a working tool and a strong CV piece for applications to TCD, UCD, and DCU Computer Science with cybersecurity specialisation.

### What This Project Demonstrates

**Platform constraint analysis**: Researched Apple's MDM documentation deeply enough to understand exactly what is and isn't possible on personal unsupervised iOS devices, then designed the system deliberately within those constraints rather than discovering them mid-build.

**Threat modelling**: Conducted systematic pentest analysis from the perspective of a motivated student attacker. Categorised attacks by technical severity, detectability, and realistic likelihood. Identified the residential VPN gap as the only unmitigated vector and documented it honestly.

**Security architecture**: JWT authentication with role hierarchy, WebAuthn/FIDO2 passkey authentication, MDM device authority via per-device X.509 identity certs signed by a custom CA, separated route groups, rate limiting on sensitive endpoints, cryptographic enrollment tokens, soft delete with audit trail. Uses sign_count for authenticator clone detection.

**Network security**: DNS-over-HTTPS with certificate pinning, Cloudflare proxy for IP hiding, multi-signal VPN detection using ASN/IP intelligence, canary domain technique for browser bypass prevention.

**Database design**: Deliberate choice of bigserial over UUID for dns_logs based on insert performance at scale. Proper indexing strategy for time-series queries. Retention policy decisions balancing storage cost against audit requirements.

**Systems thinking**: Chose detection + deterrence over enforcement after determining enforcement was technically impossible on the target platform. Same reasoning used by commercial MDM vendors in BYOD scenarios.

**Real-world deployment**: Actual VPS, real teacher, ~80 real students. Not a toy project — monitored in production.

**Open source**: AGPL-3.0 licensed. Real GitHub repo with commit history showing development progression.

### Interview Talking Points

- "Why DNS over HTTPS instead of a VPN?" → DoH operates at higher iOS priority than user-installed profiles, doesn't require supervision or an app, and piggybacks on the MDM profile for automatic removal detection.

- "Why combine MDM and DNS in one profile?" → Removing either payload removes both. There's no surgical bypass — a student can't keep DNS while removing MDM, or vice versa.

- "Why detection instead of enforcement?" → Apple's platform explicitly prevents hard enforcement on personal unsupervised devices. I researched the platform constraints first and designed around them. The same approach is used by Qustodio, Bark, and every other serious BYOD MDM solution.

- "How does the suspicion scoring work?" → No single signal is reliable enough to act on alone. Residential IP change might be a friend's house. DNS silence might be a dead battery. Combining multiple signals with weighted scores reduces false positives while catching real bypass attempts.

- "Why passkeys instead of just passwords?" → Passwords can be shared or phished. Passkeys are bound to the physical device and require biometric or PIN authentication — a student can't log in to the teacher's dashboard even if they know the password, because they don't have the teacher's Samsung tablet with the registered authenticator.

- "What does device authority mean in your MDM setup?" → Each device has a unique RSA-2048 identity certificate signed by the Vidi CA and embedded in the profile. iOS signs every MDM message body with the device's private key (`SignMessage: True`). NanoMDM verifies the signature — so a student can't replay someone else's checkin or forge a heartbeat. The cert CN encodes the `pre_device_id` UUID, which is how the backend links the Apple UDID back to a specific student at enrollment time without a database round-trip to our own tables.

- "What would you do differently in v2?" → APNS certificate for real-time push instead of polling, Android client with VpnService for direct detection instead of DNS inference, and revisit iOS 26 URL Filter API if Apple removes the supervision requirement.

---

*Vidi v1 Technical Documentation — April 2026 (updated)*
*見張る — to keep watch*
