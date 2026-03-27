# MiHRu — CLAUDE.md

## What is MiHRu

MiHRu (見張る — Japanese for "to keep watch") is an open-source student device monitoring platform built for coaching and tutoring environments. A teacher has approximately 80 students mostly on personal iPads. MiHRu monitors their device activity via DNS logging, detects VPN bypass attempts, manages device enrollment, and provides a real-time teacher dashboard.

Named after 見張る (miharu) following the YoRHa naming convention from NieR:Automata — a real Japanese word with a letter dropped and unusual capitalization. The A is dropped from MiHaRu → MiHRu. The capital H bridges the two parts of the original word.

## Developer Context

- **Developer**: Ilgaz, 16, Turkish, Mersin, Turkey
- **Target**: TCD/UCD/DCU CS with cybersecurity focus — this is both a real deployed tool and a CV piece
- **Professional email**: ilgax@xcyn.dev
- **Style preferences**: Clean Python idioms, async everywhere, type hints on everything, no shortcuts. Prefers understanding each change before it's applied. Will push back if something is wrong or contradictory.
- **IDE**: PyCharm Professional (student license) on Windows

## Repository Structure

```
mihru/
├── backend/
│   ├── app/
│   │   ├── __init__.py
│   │   ├── main.py               ← FastAPI app, CORS, router registration
│   │   ├── config.py             ← Pydantic Settings, reads from .env
│   │   ├── database.py           ← SQLAlchemy async engine, session, Base
│   │   ├── models/
│   │   │   ├── __init__.py
│   │   │   ├── user.py           ← User model (dev/teacher/student roles)
│   │   │   ├── device.py         ← Device model (iOS/Android, heartbeat state)
│   │   │   ├── enrollment_token.py ← One-time enrollment tokens
│   │   │   ├── dns_log.py        ← DNS query log (bigserial PK)
│   │   │   ├── alert.py          ← Suspicion alerts
│   │   │   ├── block_rule.py     ← Domain block rules
│   │   │   └── schedule.py       ← Student monitoring schedules
│   │   ├── routers/
│   │   │   ├── __init__.py
│   │   │   ├── auth.py           ← /api/auth/login, /api/auth/me
│   │   │   ├── teacher.py        ← /api/teacher/* (students, devices, tokens, alerts, blocks, schedules, dns-logs)
│   │   │   ├── mdm.py            ← /api/mdm/checkin (STUBBED), /api/mdm/enroll
│   │   │   └── dns.py            ← /api/dns/log (CoreDNS plugin posts here)
│   │   ├── schemas/
│   │   │   ├── __init__.py
│   │   │   ├── user.py           ← UserCreate, UserRead, UserUpdate
│   │   │   ├── device.py         ← DeviceRead, DeviceUpdate
│   │   │   ├── token.py          ← TokenCreate, TokenRead, EnrollmentTokenRead
│   │   │   ├── dns_log.py        ← DNSLogCreate, DNSLogRead
│   │   │   ├── alert.py          ← AlertRead, AlertUpdate
│   │   │   ├── block_rule.py     ← BlockRuleCreate, BlockRuleRead
│   │   │   └── schedule.py       ← ScheduleCreate, ScheduleRead, ScheduleUpdate
│   │   ├── core/
│   │   │   ├── __init__.py
│   │   │   ├── security.py       ← JWT creation/verification, bcrypt hashing
│   │   │   └── permissions.py    ← Permission checks, hierarchy enforcement, get_current_user
│   │   └── services/
│   │       ├── __init__.py
│   │       ├── alert_service.py  ← Suspicion scoring, alert generation
│   │       └── ip_intelligence.py ← ipapi.is lookups, ASN/IP type classification
│   ├── alembic/
│   │   ├── versions/             ← Migration files
│   │   └── env.py
│   ├── alembic.ini
│   ├── Dockerfile
│   └── requirements.txt
├── dashboard/                    ← Vue 3 + Vite + PWA (not started)
├── dns-plugin/                   ← CoreDNS plugin in Go (not started)
├── profiles/                     ← .mobileconfig XML templates (not started)
├── docs/
│   └── mihru_technical_docs.md
├── docker-compose.yml
├── .env                          ← never commit this
├── .gitignore
└── CLAUDE.md                     ← this file
```

## Tech Stack

| Layer | Technology | Version |
|-------|-----------|---------|
| Backend API | FastAPI | 0.115.0 |
| Python | CPython | 3.12 |
| Database | PostgreSQL | 16 |
| ORM | SQLAlchemy async | 2.0.36 |
| Migrations | Alembic | 1.13.3 |
| DB driver | asyncpg | 0.29.0 |
| Auth | python-jose + bcrypt | 3.3.0 / 4.2.1 |
| HTTP client | httpx | 0.27.2 |
| Settings | pydantic-settings | 2.5.2 |
| MDM engine | NanoMDM (Go) | added later |
| DNS server | CoreDNS + custom Go plugin | added later |
| Dashboard | Vue 3 + Vite + PWA | not started |
| Push | Firebase Cloud Messaging | not started |
| Reverse proxy | Nginx + Let's Encrypt | production only |
| CDN | Cloudflare proxy (free) | production only |
| IP intel | ipapi.is | free tier |
| Infrastructure | Vultr $12/month, Ubuntu 22.04 | production only |

## Environment Variables

```env
# Database
POSTGRES_DB=mihru
POSTGRES_USER=mihru
POSTGRES_PASSWORD=changethisinproduction

# Backend
DATABASE_URL=postgresql+asyncpg://mihru:changethisinproduction@postgres:5432/mihru
SECRET_KEY=changethisinproduction
ALGORITHM=HS256
ACCESS_TOKEN_EXPIRE_MINUTES=480
IPAPI_KEY=
DEV_EMAIL=ilgax@xcyn.dev

# Ports
BACKEND_PORT=8000
```

## Running Locally

```bash
docker compose up --build
```

- Backend: http://localhost:8000
- API docs: http://localhost:8000/api/docs
- Health: http://localhost:8000/api/health

## Database Schema

### users
```sql
id            uuid PRIMARY KEY DEFAULT gen_random_uuid()
email         text UNIQUE NOT NULL
password_hash text NOT NULL                    -- bcrypt
role          text NOT NULL                    -- 'dev' | 'teacher' | 'student'
created_by    uuid REFERENCES users(id)        -- NULL for dev account only
created_at    timestamptz NOT NULL DEFAULT now()
is_active     bool NOT NULL DEFAULT true       -- soft delete
```

### devices
```sql
id                uuid PRIMARY KEY DEFAULT gen_random_uuid()
student_id        uuid NOT NULL REFERENCES users(id)
udid              text UNIQUE NOT NULL          -- Apple device identifier
platform          text NOT NULL                 -- 'ios' | 'android'
name              text                          -- e.g. "Ilgaz's iPad"
model             text                          -- e.g. "iPad mini 6"
os_version        text
last_checkin      timestamptz
last_ip           text
last_asn          text
last_ip_type      text                          -- 'residential'|'datacenter'|'vpn'|'tor'|'unknown'
grace_period_mins int NOT NULL DEFAULT 10
status            text NOT NULL DEFAULT 'active' -- 'active'|'silent'|'removed'
enrolled_at       timestamptz NOT NULL DEFAULT now()
```

### enrollment_tokens
```sql
id          uuid PRIMARY KEY DEFAULT gen_random_uuid()
token       text UNIQUE NOT NULL               -- cryptographically random UUID
student_id  uuid NOT NULL REFERENCES users(id)
created_by  uuid NOT NULL REFERENCES users(id)
expires_at  timestamptz NOT NULL               -- now() + 15 minutes
used_at     timestamptz                        -- NULL = not yet used
device_id   uuid REFERENCES devices(id)        -- NULL until consumed
```

### dns_logs
```sql
id          bigserial PRIMARY KEY              -- NOT uuid — faster at write scale
device_id   uuid NOT NULL REFERENCES devices(id)
domain      text NOT NULL                      -- root domain only e.g. instagram.com
queried_at  timestamptz NOT NULL DEFAULT now()
blocked     bool NOT NULL DEFAULT false
```

Index: CREATE INDEX ON dns_logs (device_id, queried_at DESC);

Deduplication: handled in CoreDNS plugin memory — same domain+device within 5 minutes is dropped before reaching PostgreSQL. Do NOT deduplicate in the API endpoint.

Retention: never auto-delete. Delete only when the student's user account is deleted (CASCADE).

Estimated volume: ~60,000–80,000 inserts/day for 80 students after deduplication.

### alerts
```sql
id            uuid PRIMARY KEY DEFAULT gen_random_uuid()
device_id     uuid NOT NULL REFERENCES devices(id)
type          text NOT NULL                    -- 'removed'|'silent'|'vpn_suspected'|'token_abused'
score         int NOT NULL
triggered_at  timestamptz NOT NULL DEFAULT now()
resolved_at   timestamptz                      -- NULL = unresolved
acknowledged  bool NOT NULL DEFAULT false
```

### block_rules
```sql
id          uuid PRIMARY KEY DEFAULT gen_random_uuid()
domain      text NOT NULL                      -- e.g. instagram.com
student_id  uuid REFERENCES users(id)          -- NULL = applies to all students under this teacher
created_by  uuid NOT NULL REFERENCES users(id)
active      bool NOT NULL DEFAULT true
created_at  timestamptz NOT NULL DEFAULT now()
```

### schedules
```sql
id            uuid PRIMARY KEY DEFAULT gen_random_uuid()
student_id    uuid NOT NULL REFERENCES users(id)
days_of_week  int[] NOT NULL                   -- 0=Sun through 6=Sat
start_time    time NOT NULL
end_time      time NOT NULL
timezone      text NOT NULL                    -- e.g. 'Europe/Istanbul'
```

## Permission Hierarchy

```
dev (ilgax@xcyn.dev)
  └── teacher  (created_by = dev user id)
        └── student  (created_by = teacher user id)
```

### Rules

- **dev**: can do everything. X-Impersonate header (JWT claim) skips all permission checks and impersonates any user. This is for debugging only.
- **teacher**: can only see and manage students where `students.created_by = teacher.id`. Every query MUST join through this chain. A teacher cannot access another teacher's students even if they know the student's UUID.
- **student**: read-only access to their own DNS logs and device status. Cannot modify anything.

Hierarchy is enforced at the query level — not just middleware. Every teacher-scoped query must include a JOIN or WHERE clause verifying ownership through created_by.

## API Routes

```
GET  /api/health                          ← public, no auth

POST /api/auth/login                      ← email + password → JWT
GET  /api/auth/me                         ← current user from JWT

GET  /api/teacher/students                ← list teacher's students
POST /api/teacher/students                ← create student account
GET  /api/teacher/students/{id}           ← get student
PUT  /api/teacher/students/{id}           ← update student
DELETE /api/teacher/students/{id}         ← soft delete (is_active=false)

GET  /api/teacher/devices                 ← list all devices under teacher's students
GET  /api/teacher/devices/{id}            ← get device detail
PUT  /api/teacher/devices/{id}            ← update grace_period_mins etc

POST /api/teacher/tokens                  ← generate enrollment token for a student
GET  /api/teacher/tokens                  ← list tokens (show used/expired status)

GET  /api/teacher/alerts                  ← list unresolved alerts
PUT  /api/teacher/alerts/{id}             ← acknowledge or resolve alert

GET  /api/teacher/blocks                  ← list block rules
POST /api/teacher/blocks                  ← create block rule
DELETE /api/teacher/blocks/{id}           ← delete block rule

GET  /api/teacher/schedules               ← list schedules
POST /api/teacher/schedules               ← create schedule
PUT  /api/teacher/schedules/{id}          ← update schedule
DELETE /api/teacher/schedules/{id}        ← delete schedule

GET  /api/teacher/dns-logs                ← paginated DNS logs, filterable by device/domain/date

POST /api/mdm/enroll                      ← consume enrollment token, register device
POST /api/mdm/checkin                     ← device heartbeat (AUTH METHOD TBD — stub this)

POST /api/dns/log                         ← CoreDNS plugin posts DNS query records here
```

**Important**:
- Return 404 (not 401) for routes that don't exist
- Rate limit teacher routes: 100 req/min per IP
- Rate limit enrollment: 10 req/min per IP (stricter)
- All responses use consistent JSON shape: `{"data": ..., "error": null}` or `{"data": null, "error": "message"}`

## Detection & Alerting Logic

### Suspicion Scoring (alert_service.py)

Run scoring after every device checkin. Alerts fire when score >= 4.

| Signal | Score | How to detect |
|--------|-------|---------------|
| ASN changed to datacenter/VPN | +3 | ipapi.is returns type != 'residential' |
| DNS silence during active hours | +2 | No dns_logs rows for device in last grace_period_mins during schedule hours |
| IP geolocation changed country | +4 | ipapi.is country != last known country |
| Known VPN provider ASN | +3 | ipapi.is vpn flag = true |
| ASN changed residential → different residential | +1 | ASN changed but both residential |
| Device previously flagged | +1 | alerts table has prior unresolved entry |

- score >= 4: create alert, update device status
- score >= 6: same but send FCM push to teacher
- Profile removal: no checkin within grace_period_mins → device status='removed', alert type='removed'

### Device States
- **active**: last_checkin within grace_period_mins AND dns_logs flowing
- **silent**: last_checkin recent BUT no dns_logs in last grace_period_mins during active hours
- **vpn_suspected**: last_ip_type is datacenter/vpn/tor
- **removed**: no checkin beyond grace_period_mins

## iOS Client

No iOS app. A single `.mobileconfig` profile containing:
1. MDM enrollment payload — heartbeat, remote lock, device info
2. DNSSettings DoH payload — routes all DNS through MiHRu's CoreDNS

Both in one profile. Removing it removes both simultaneously → immediate detection.

Canary domain: CoreDNS returns NXDOMAIN for `use-application-dns.net` → automatically disables Firefox's internal DoH resolver.

## APNS / MDM Checkin

No APNS certificate available yet. Building pull-based:
- Device polls `/api/mdm/checkin` on its own schedule
- Server responds with any queued commands
- No server-initiated push

**The `/api/mdm/checkin` auth method is TBD** — teacher is deciding between server authority and device authority. Do NOT implement auth logic on this endpoint. Stub it:

```python
@router.post("/api/mdm/checkin")
async def device_checkin(request: Request):
    # TODO: auth method TBD — server authority vs device authority
    return {"commands": []}
```

Everything else can be built fully without this decision.

## Coding Standards

- **Async everywhere**: all db operations, all endpoint handlers, all service calls use `async def` and `await`
- **SQLAlchemy 2.0 style**: use `select()`, `scalars()`, `execute()` — not legacy 1.x `session.query()`
- **Pydantic v2**: use `model_config = ConfigDict(from_attributes=True)` not `class Config: orm_mode = True`
- **Type hints**: on every function parameter and return type, no exceptions
- **No `select *`**: always specify columns explicitly in queries
- **Logging**: use Python `logging` module, never `print()`
- **Errors**: raise `HTTPException` with appropriate status codes, never let raw exceptions reach the client
- **No shortcuts**: don't skip validation, don't hardcode values that should come from config
- **TODOs are allowed**: mark with `# TODO:` and a clear description of what needs to be done and why
- **One model per file**: keep models, schemas, routers separate and single-responsibility
- **Consistent response shape**: all endpoints return `{"data": ..., "error": null}` or raise HTTPException

## Current Build Status

- [ ] Project structure created
- [ ] Docker compose configured
- [x] FastAPI skeleton (config.py, database.py, main.py, core/limiter.py)
- [x] Database models (user, device, enrollment_token, dns_log, alert, block_rule, schedule)
- [x] Alembic configured and initial migration (`a1b2c3d4e5f6_initial.py`)
- [x] Core security (JWT creation/verification, bcrypt, get_current_user)
- [x] Permission system (role checks, hierarchy enforcement)
- [x] Schemas (user, device, token, dns_log, alert, block_rule, schedule) + DataResponse wrapper
- [x] Auth router (/api/auth/login, /api/auth/me)
- [ ] Teacher router (students, devices, tokens, alerts, blocks, schedules, dns-logs)
- [x] MDM router (enroll, checkin stub)
- [x] DNS router (log ingestion endpoint)
- [ ] IP intelligence service (ipapi.is integration)
- [ ] Alert service (suspicion scoring, alert generation)
- [ ] Dev account seeding (create dev user on first startup)
- [ ] Vue 3 PWA dashboard
- [ ] CoreDNS Go plugin
- [ ] .mobileconfig profile generator
- [ ] NanoMDM integration
- [ ] FCM push notifications
- [ ] Production Docker setup (Nginx, Let's Encrypt)

## What To Build Next

Work in this order:

1. ~~**Database models** — `backend/app/models/` one file per table~~ ✓ done
2. ~~**Alembic setup** — `alembic init`, configure `env.py`, create initial migration~~ ✓ done
3. ~~**Core security** — `backend/app/core/security.py` (JWT + bcrypt), `backend/app/core/permissions.py` (get_current_user, role checks)~~ ✓ done
4. ~~**Schemas** — `backend/app/schemas/` one file per resource~~ ✓ done
5. **Auth router** — login endpoint, me endpoint
6. **Teacher router** — all CRUD endpoints
7. **MDM router** — enroll endpoint, checkin stub
8. **DNS router** — log ingestion
9. **Services** — ip_intelligence, alert_service
10. **Dev seeding** — create dev account on startup if not exists

Do not start the dashboard, CoreDNS plugin, or NanoMDM integration until the backend is fully complete and tested.
