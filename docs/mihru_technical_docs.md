# MiHRu v1 — Technical Documentation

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

MiHRu is an open-source student device monitoring platform built for coaching and tutoring environments. A coaching teacher has approximately 80 students mostly on personal iPads. MiHRu provides DNS-level activity logging, device heartbeat monitoring, enrollment management, and a real-time teacher dashboard.

### Name

MiHRu is derived from 見張る (miharu), a Japanese verb meaning "to keep watch" or "to stand guard." The A is dropped following the YoRHa naming convention (NieR:Automata) — a real word with a letter removed and unusual capitalization to create a distinctive coined name. The capital H and R act as a bridge between the two parts of the original word.

### Core Principle

Deterrence through detection rather than technical enforcement. On personal unsupervised iOS devices, Apple's platform constraints prevent hard enforcement. MiHRu makes bypass attempts visible and socially costly instead.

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

### Infrastructure

- Single VPS: Vultr $12/month (2 vCPU, 4GB RAM, 80GB SSD)
- Ubuntu 22.04 LTS
- All internal services (FastAPI, PostgreSQL, NanoMDM) bind to 127.0.0.1 only
- Only Nginx exposed publicly on port 443
- Port 53 open for legacy DNS fallback only
- SSH key-only auth, UFW firewall
- Cloudflare proxy in front — students cannot find or block the VPS IP directly

### iOS Client (No App Required)

A single `.mobileconfig` profile containing two payloads, delivered to students via a teacher-generated enrollment link:

1. **MDM enrollment payload** — heartbeat (pull-based polling), remote lock (queued), device info queries
2. **DNSSettings payload (DoH)** — routes all system DNS through MiHRu's CoreDNS server

Both payloads are combined in one profile. Removing the profile removes both simultaneously, triggering immediate MDM unenrollment detection. The DoH payload operates at MDM priority level — higher than any user-installed DNS profile.

### iOS DNS Priority Order

1. Captive portal resolution (always wins, can't override)
2. **MDM/enterprise pushed DNS** ← MiHRu's DoH profile sits here
3. User-installed DoH profiles ← student cannot override MiHRu from here
4. Per-domain resolvers
5. Router/DHCP DNS

### APNS / Pull-Based Heartbeat

No APNS certificate is available yet. The system uses pull-based (device-initiated) communication:

- Device polls `/api/mdm/checkin` on a schedule (no push needed)
- Server queues commands; device receives them on next poll
- All DNS logging, enrollment, and detection work without APNS
- Remote lock works with polling delay equal to polling interval

The MDM checkin auth method is still TBD — teacher is deciding between server authority and device authority. The checkin endpoint is stubbed until this decision is made.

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
| grace_period_mins | int | NOT NULL, default 10 | Per-student configurable |
| status | text | NOT NULL, default 'active' | 'active', 'silent', 'vpn_suspected', 'removed' |
| enrolled_at | timestamptz | NOT NULL, default now() | |

### enrollment_tokens

| Column | Type | Constraints | Notes |
|--------|------|-------------|-------|
| id | uuid | PK | |
| token | text | UNIQUE NOT NULL | secrets.token_urlsafe(6) — short URL-safe string |
| student_id | uuid | NOT NULL, FK→users | Which student this token is for |
| created_by | uuid | NOT NULL, FK→users | Teacher who generated it |
| expires_at | timestamptz | NOT NULL | Created at + 15 minutes |
| used_at | timestamptz | nullable | NULL = not yet used |
| device_id | uuid | FK→devices, nullable | Set when consumed at enrollment |

Token is single-use and 15-minute expiry. A student cannot re-enroll after profile removal without a teacher-generated token.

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
- Challenge store is module-level dicts — suitable for single-instance deployment; use Redis for multi-instance

### API Security Rules

- Unknown routes return 404, not 401 — do not confirm that a route exists
- Rate limiting: 100 req/min per IP on teacher routes, 10 req/min on enrollment routes
- Enrollment tokens: cryptographically random short string (secrets.token_urlsafe(6)), 15-minute expiry, single-use
- All endpoints validate that the requesting user owns the resource being accessed

### Infrastructure Security

- SSH key-only authentication, no password auth
- UFW: allow 22 (SSH), 443 (HTTPS), 53 (DNS fallback) only
- All internal services bind to 127.0.0.1
- Nginx is the only internet-facing process
- Cloudflare proxy hides VPS IP from students
- TLS certificate pinned in .mobileconfig profile

### Profile Security

- MDM + DoH combined in single profile — removing either removes both
- Profile optionally signed with Apple Developer certificate
- DoH at MDM priority level overrides user-installed DNS profiles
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

Profile removal detection is separate from scoring:
- No checkin within `grace_period_mins` → device.status = 'removed', create alert type='removed'
- This fires regardless of score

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

Since iOS does not expose screen time data to third-party MDMs on unsupervised devices, MiHRu estimates active time from DNS query density:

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
mihru/
├── backend/      ← FastAPI Python app
├── dashboard/    ← Vue 3 PWA
├── dns-plugin/   ← CoreDNS plugin in Go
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
| Split tunnel VPN (app-level) | DNS still routes through MiHRu (IP routing, not DNS) | N/A — not a bypass | Yes — common |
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

- NanoMDM backend (pull-based, no APNS required for v1) — **pending**
- FastAPI backend with full REST API — **complete**
- PostgreSQL with full data retention — **complete**
- CoreDNS DoH plugin with in-memory deduplication — **complete**
- Combined MDM + DoH .mobileconfig profile generator — **complete**
- Enrollment token system (15-minute expiry, single-use, QR code display) — **complete**
- Pull-based heartbeat monitoring with per-student configurable grace periods — **complete**
- IP intelligence via ipapi.is (VPN/datacenter detection) — **complete**
- Multi-signal suspicion scoring system — **complete**
- Vue 3 PWA teacher dashboard with real-time WebSocket updates — **complete (PWA manifest pending)**
- WebAuthn/passkey authentication for teacher dashboard — **complete**
- DNS stats (total queries, blocked count, top domains per device) — **complete**
- FCM push notifications to teacher — **complete**
- Cloudflare proxy for VPS IP hiding — pending production deployment
- Canary domain for automatic Firefox DoH disable — **complete**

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

---

## 10. CV / Portfolio Notes

MiHRu is designed to be both a working tool and a strong CV piece for applications to TCD, UCD, and DCU Computer Science with cybersecurity specialisation.

### What This Project Demonstrates

**Platform constraint analysis**: Researched Apple's MDM documentation deeply enough to understand exactly what is and isn't possible on personal unsupervised iOS devices, then designed the system deliberately within those constraints rather than discovering them mid-build.

**Threat modelling**: Conducted systematic pentest analysis from the perspective of a motivated student attacker. Categorised attacks by technical severity, detectability, and realistic likelihood. Identified the residential VPN gap as the only unmitigated vector and documented it honestly.

**Security architecture**: JWT authentication with role hierarchy, WebAuthn/FIDO2 passkey authentication, certificate-based MDM auth, separated route groups, rate limiting on sensitive endpoints, cryptographic enrollment tokens, soft delete with audit trail. Uses sign_count for authenticator clone detection.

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

- "What would you do differently in v2?" → APNS certificate for real-time push instead of polling, Android client with VpnService for direct detection instead of DNS inference, and revisit iOS 26 URL Filter API if Apple removes the supervision requirement.

---

*MiHRu v1 Technical Documentation — March 2026 (updated)*
*見張る — to keep watch*
