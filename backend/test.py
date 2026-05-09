"""
Vidi API smoke tests.
Run inside the container: docker compose exec backend python test.py
"""

import asyncio
import sys
import uuid
from datetime import datetime, timedelta, timezone

import httpx
from sqlalchemy import delete, select, update

from app.database import async_session_factory
from app.models.alert import Alert
from app.models.block_rule import BlockRule
from app.models.device import Device
from app.models.dns_log import DnsLog
from app.models.enrollment_token import EnrollmentToken

from app.config import settings

BASE = "http://localhost:8000"
DEV_PASSWORD = settings.DEV_PASSWORD
# Fixed IDs — seeded at startup by main.py, must NOT be deleted by teardown
_TEST_STUDENT_ID = uuid.UUID("00000000-0000-0000-0000-000000000001")
TEST_DEVICE_ID = "00000000-0000-0000-0000-000000000002"
TEST_ENROLLMENT_TOKEN = "test-enroll-1"
TEST_ENROLLMENT_TOKEN_ANDROID = "test-enroll-android"
TEST_ALERT_ID = "00000000-0000-0000-0000-000000000004"
TEST_PROFILE_TOKEN_EXPIRED = "test-profile-exp-1"

PASS = "\033[92mPASS\033[0m"
FAIL = "\033[91mFAIL\033[0m"

failures = 0
failed_tests = []


async def _reset_test_data() -> None:
    """Reset stateful test fixtures so the suite is idempotent across runs."""
    async with async_session_factory() as session:
        from app.models.user import User
        from app.core.security import hash_password

        # Ensure dev account exists (matching main.py logic)
        dev_result = await session.execute(select(User).where(User.role == "dev"))
        dev_user = dev_result.scalar_one_or_none()
        if dev_user is None:
            dev_user = User(
                name="dev",
                password_hash=hash_password(settings.DEV_PASSWORD),
                role="dev",
            )
            session.add(dev_user)
            await session.flush()
            dev_user.created_by = dev_user.id
        _dev_id: uuid.UUID = dev_user.id # type: ignore

        # Seed fixed-ID student fixture
        student_result = await session.execute(select(User).where(User.id == _TEST_STUDENT_ID))
        if student_result.scalar_one_or_none() is None:
            session.add(User(
                id=_TEST_STUDENT_ID,
                name="Test",
                surname="Student",
                password_hash=hash_password("testpassword"),
                role="student",
                created_by=_dev_id,
            ))
            await session.flush()

        # Seed fixed-ID device fixture
        device_result = await session.execute(select(Device).where(Device.id == uuid.UUID(TEST_DEVICE_ID))) # type: ignore
        if device_result.scalar_one_or_none() is None:
            session.add(Device(
                id=uuid.UUID(TEST_DEVICE_ID), # type: ignore
                student_id=_TEST_STUDENT_ID,
                udid="TEST-DEVICE-UDID-001",
                platform="ios",
                name="Test iPad",
            ))

        # Find devices created by enrollment tests (may not exist on first run)
        result = await session.execute(
            select(Device.id).where(Device.udid.in_(["NEW-DEVICE-UDID-001", "PROFILE-TEST-UDID-001", "ANDROID-UDID-001"]))
        )
        enrolled_device_ids = [row[0] for row in result.all()]

        if enrolled_device_ids:
            await session.execute(
                update(EnrollmentToken)
                .where(EnrollmentToken.device_id.in_(enrolled_device_ids))
                .values(device_id=None)
            )
            # Must delete alerts and DNS logs before devices (FK constraint)
            await session.execute(
                delete(Alert).where(Alert.device_id.in_(enrolled_device_ids))
            )
            await session.execute(
                delete(DnsLog).where(DnsLog.device_id.in_(enrolled_device_ids))
            )
            await session.execute(
                delete(Device).where(Device.id.in_(enrolled_device_ids))
            )

        # Upsert the test enrollment token
        await session.execute(
            delete(EnrollmentToken).where(EnrollmentToken.token.in_([TEST_ENROLLMENT_TOKEN, TEST_ENROLLMENT_TOKEN_ANDROID]))
        )
        session.add(EnrollmentToken(
            token=TEST_ENROLLMENT_TOKEN,
            student_id=_TEST_STUDENT_ID,
            created_by=_dev_id,
            created_at=datetime.now(timezone.utc),
            expires_at=datetime.now(timezone.utc) + timedelta(minutes=15),
        ))
        session.add(EnrollmentToken(
            token=TEST_ENROLLMENT_TOKEN_ANDROID,
            student_id=_TEST_STUDENT_ID,
            created_by=_dev_id,
            created_at=datetime.now(timezone.utc),
            expires_at=datetime.now(timezone.utc) + timedelta(minutes=15),
        ))

        # Delete other test students
        # Delete test students created by the dev account, excluding startup fixtures
        student_ids_result = await session.execute(
            select(User.id).where(
                User.role == "student",
                User.id != _TEST_STUDENT_ID,
                User.created_by.in_(
                    select(User.id).where(User.role == "dev").scalar_subquery()
                ),
            )
        )
        test_student_ids = [row[0] for row in student_ids_result.all()]
        if test_student_ids:
            device_ids_result = await session.execute(
                select(Device.id).where(Device.student_id.in_(test_student_ids))
            )
            device_ids = [row[0] for row in device_ids_result.all()]
            if device_ids:
                await session.execute(delete(Alert).where(Alert.device_id.in_(device_ids)))
                await session.execute(delete(DnsLog).where(DnsLog.device_id.in_(device_ids)))
                await session.execute(delete(Device).where(Device.id.in_(device_ids)))
            await session.execute(
                delete(EnrollmentToken).where(
                    EnrollmentToken.student_id.in_(test_student_ids)
                )
            )
            await session.execute(
                delete(BlockRule).where(BlockRule.student_id.in_(test_student_ids))
            )
            await session.execute(
                delete(User).where(User.id.in_(test_student_ids))
            )
        # Re-seed test alert
        await session.execute(
            delete(Alert).where(Alert.id == uuid.UUID(TEST_ALERT_ID))
        )
        session.add(Alert(
            id=uuid.UUID(TEST_ALERT_ID),
            device_id=uuid.UUID(TEST_DEVICE_ID),
            type="vpn_suspected",
            score=5,
            acknowledged=False,
        ))

        # Seed a pre-expired enrollment token for the profile 410 test.
        # Needs a valid student_id — borrow the seeded test device's student.
        result = await session.execute(
            select(Device.student_id).where(Device.id == uuid.UUID(TEST_DEVICE_ID))
        )
        test_student_id = result.scalar_one_or_none()
        if test_student_id is not None:
            await session.execute(
                delete(EnrollmentToken).where(EnrollmentToken.token == TEST_PROFILE_TOKEN_EXPIRED)
            )
            session.add(EnrollmentToken(
                token=TEST_PROFILE_TOKEN_EXPIRED,
                student_id=test_student_id,
                created_by=test_student_id,
                created_at=datetime.now(timezone.utc),
                expires_at=datetime.now(timezone.utc) - timedelta(hours=1),
            ))

        # Delete test teachers created by the dev account (name="TestTeacher" or "UpdatedTeacher")
        # These are created by the dev endpoint smoke tests and may be left over from a failed run.
        await session.execute(
            delete(User).where(
                User.role == "teacher",
                User.name.in_(["TestTeacher", "UpdatedTeacher", "DebugTeacher"]),
            )
        )

        # Ensure dev account name is reset to "dev" in case a previous
        # test run changed it and the in-test revert failed.
        # fcm_token is intentionally NOT cleared here so a real token registered
        # from the dashboard survives across test runs.
        await session.execute(
            update(User)
            .where(User.role == "dev")
            .values(name="dev")
        )

        await session.commit()


def check(name: str, condition: bool, detail: str = "") -> None:
    global failures
    if condition:
        print(f"  {PASS}  {name}")
    else:
        failures += 1
        failed_tests.append((name, detail))
        print(f"  {FAIL}  {name}" + (f" — {detail}" if detail else ""))


def check_response(name: str, r: httpx.Response, expected_status: int) -> bool:
    ok = r.status_code == expected_status
    check(name, ok, f"got {r.status_code}: {r.text}" if not ok else "")
    return ok


def section(title: str) -> None:
    print(f"\n{title}")
    print("-" * len(title))


asyncio.run(_reset_test_data())

client = httpx.Client(base_url=BASE, timeout=30.0)

# ── Health ────────────────────────────────────────────────────────────────────
section("Health")
r = client.get("/api/health")
check("GET /api/health returns 200", r.status_code == 200)
check("data.status is ok", r.json().get("data", {}).get("status") == "ok")

# ── Auth ──────────────────────────────────────────────────────────────────────
section("Auth")
r = client.post("/api/auth/login", data={"username": "dev", "password": DEV_PASSWORD})
login_ok = check_response("POST /api/auth/login returns 200", r, 200)
token = r.json().get("access_token", "") if login_ok else ""
check("Response contains access_token", bool(token))

if not token:
    print("\n  Cannot continue auth tests without a token.")
    sys.exit(1)

auth_headers = {"Authorization": f"Bearer {token}"}

r = client.get("/api/auth/me", headers=auth_headers)
check_response("GET /api/auth/me returns 200", r, 200)
me = r.json().get("data", {})
check("role is dev", me.get("role") == "dev")
check("name is dev", me.get("name") == "dev")

r = client.get("/api/auth/me")
check_response("GET /api/auth/me without token returns 401", r, 401)

r = client.post("/api/auth/login", data={"username": "dev", "password": "wrongpassword"})
check_response("POST /api/auth/login with wrong password returns 401", r, 401)

# ── DNS log ingestion ─────────────────────────────────────────────────────────
section("DNS log ingestion")
r = client.post("/api/dns/log", json={
    "device_id": TEST_DEVICE_ID,
    "domain": "instagram.com",
    "blocked": False,
})
if check_response("POST /api/dns/log returns 200", r, 200):
    log = r.json().get("data", {})
    check("domain matches", log.get("domain") == "instagram.com")
    check("blocked is false", log.get("blocked") is False)
    check("device_id matches", log.get("device_id") == TEST_DEVICE_ID)

r = client.post("/api/dns/log", json={
    "device_id": TEST_DEVICE_ID,
    "domain": "tiktok.com",
    "blocked": True,
})
if check_response("POST /api/dns/log with blocked=true returns 200", r, 200):
    check("blocked is true", r.json().get("data", {}).get("blocked") is True)

r = client.post("/api/dns/log", json={
    "device_id": "00000000-0000-0000-0000-999999999999",
    "domain": "example.com",
    "blocked": False,
})
check_response("POST /api/dns/log with unknown device returns 404", r, 404)

# DNS log with IP (IP Intelligence)
section("DNS log with IP (IP Intelligence)")
test_ip = "8.8.8.8"  # Google Public DNS (datacenter)
r = client.post("/api/dns/log", json={
    "device_id": TEST_DEVICE_ID,
    "domain": "ip-test.com",
    "blocked": False,
    "ip": test_ip
})
if check_response("POST /api/dns/log with IP returns 200", r, 200):
    # Verify device metadata updated
    r = client.get(f"/api/teacher/devices/{TEST_DEVICE_ID}", headers=auth_headers)
    if check_response("GET updated device returns 200", r, 200):
        d = r.json().get("data", {})
        check("last_ip updated to 8.8.8.8", d.get("last_ip") == test_ip)
        check("last_ip_type is datacenter or vpn", d.get("last_ip_type") in ("datacenter", "vpn"))
        check("last_asn is populated", bool(d.get("last_asn")))
        print(f"    Detected ASN: {d.get('last_asn')}")

# ── MDM enrollment ───────────────────────────────────────────────────────────
section("MDM enrollment")

# Unknown token
r = client.post("/api/mdm/enroll", json={
    "token": "00000000-0000-0000-0000-999999999999",
    "udid": "NEW-DEVICE-UDID-001",
    "platform": "ios",
})
check_response("POST /api/mdm/enroll with invalid token returns 404", r, 404)

# Valid token
r = client.post("/api/mdm/enroll", json={
    "token": TEST_ENROLLMENT_TOKEN,
    "udid": "NEW-DEVICE-UDID-001",
    "platform": "ios",
    "name": "Test iPad",
    "model": "iPad mini 6",
})
if check_response("POST /api/mdm/enroll returns 200", r, 200):
    device = r.json().get("data", {})
    check("platform is ios", device.get("platform") == "ios")
    check("name matches", device.get("name") == "Test iPad")
    check("status is active", device.get("status") == "active")
    enrolled_device_id = device.get("id")
else:
    enrolled_device_id = None

# Reusing the same token must fail
r = client.post("/api/mdm/enroll", json={
    "token": TEST_ENROLLMENT_TOKEN,
    "udid": "NEW-DEVICE-UDID-002",
    "platform": "ios",
})
check_response("POST /api/mdm/enroll reuse returns 409", r, 409)

# Duplicate UDID must fail (re-enrolling same device with a different token would need a new token)
if enrolled_device_id:
    r = client.post("/api/mdm/checkin", headers={"X-Device-ID": enrolled_device_id}, json={})
    check_response("POST /api/mdm/checkin returns 200", r, 200)
    check("commands list present", "commands" in r.json().get("data", {}))

# ── Teacher: students ─────────────────────────────────────────────────────────
section("Teacher: students")

# List students (dev sees all)
r = client.get("/api/teacher/students", headers=auth_headers)
if check_response("GET /api/teacher/students returns 200", r, 200):
    check("data is a list", isinstance(r.json().get("data"), list))

# Create a student
r = client.post("/api/teacher/students", headers=auth_headers, json={
    "role": "student",
    "name": "Alice",
    "surname": "Test",
})
if check_response("POST /api/teacher/students returns 201", r, 201):
    student = r.json().get("data", {})
    check("role is student", student.get("role") == "student")
    check("is_active is true", student.get("is_active") is True)
    check("name matches", student.get("name") == "Alice")
    check("surname matches", student.get("surname") == "Test")
    student_id = student.get("id")
else:
    student_id = None

if student_id:
    # Get student
    r = client.get(f"/api/teacher/students/{student_id}", headers=auth_headers)
    check_response("GET /api/teacher/students/{id} returns 200", r, 200)

    # Update student
    r = client.put(f"/api/teacher/students/{student_id}", headers=auth_headers, json={
        "name": "Alicia",
        "surname": "Updated",
    })
    if check_response("PUT /api/teacher/students/{id} returns 200", r, 200):
        updated = r.json().get("data", {})
        check("name updated", updated.get("name") == "Alicia")
        check("surname updated", updated.get("surname") == "Updated")

    # Soft delete
    r = client.delete(f"/api/teacher/students/{student_id}", headers=auth_headers)
    check_response("DELETE /api/teacher/students/{id} returns 200", r, 200)

    # Deleted student should not appear in list
    r = client.get("/api/teacher/students", headers=auth_headers)
    ids = [s.get("id") for s in r.json().get("data", [])]
    check("Deleted student not in list", student_id not in ids)

# Unauthenticated request must fail
r = client.get("/api/teacher/students")
check_response("GET /api/teacher/students without token returns 401", r, 401)

# ── Teacher: tokens ───────────────────────────────────────────────────────────
section("Teacher: tokens")

# Create a fresh student to issue a token for
r = client.post("/api/teacher/students", headers=auth_headers, json={
    "role": "student",
    "name": "Token",
    "surname": "Student",
})
token_student_id = r.json().get("data", {}).get("id") if r.status_code == 201 else None

issued_token_id: str | None = None

if token_student_id:
    # Default expiry (15 min)
    r = client.post("/api/teacher/tokens", headers=auth_headers, json={
        "student_id": token_student_id,
    })
    if check_response("POST /api/teacher/tokens returns 201", r, 201):
        t = r.json().get("data", {})
        check("token is a string", isinstance(t.get("token"), str))
        check("used_at is null", t.get("used_at") is None)
        check("device_id is null", t.get("device_id") is None)
        issued_token_id = t.get("id")

    # Custom expiry
    r = client.post("/api/teacher/tokens", headers=auth_headers, json={
        "student_id": token_student_id,
        "expires_in_minutes": 60,
    })
    if check_response("POST /api/teacher/tokens with custom expiry returns 201", r, 201):
        custom = r.json().get("data", {})
        check("custom token is a string", isinstance(custom.get("token"), str))
        # expires_at should be roughly 60 min from now — check it's > 45 min away
        expires = datetime.fromisoformat(custom["expires_at"].replace("Z", "+00:00"))
        check("custom expiry is ~60 min out", expires > datetime.now(timezone.utc) + timedelta(minutes=45))
        custom_token_id = custom.get("id")
    else:
        custom_token_id = None

    # Invalid expiry values rejected
    r = client.post("/api/teacher/tokens", headers=auth_headers, json={
        "student_id": token_student_id,
        "expires_in_minutes": 0,
    })
    check_response("POST /api/teacher/tokens expires_in_minutes=0 returns 422", r, 422)

    r = client.post("/api/teacher/tokens", headers=auth_headers, json={
        "student_id": token_student_id,
        "expires_in_minutes": 99999,
    })
    check_response("POST /api/teacher/tokens expires_in_minutes too large returns 422", r, 422)

    r = client.get("/api/teacher/tokens", headers=auth_headers)
    if check_response("GET /api/teacher/tokens returns 200", r, 200):
        check("data is a list", isinstance(r.json().get("data"), list))
        check("list is non-empty", len(r.json().get("data", [])) > 0)

    # Delete a token
    if custom_token_id:
        r = client.delete(f"/api/teacher/tokens/{custom_token_id}", headers=auth_headers)
        if check_response("DELETE /api/teacher/tokens/{id} returns 200", r, 200):
            # Should no longer appear in list
            r = client.get("/api/teacher/tokens", headers=auth_headers)
            ids = [t.get("id") for t in r.json().get("data", [])]
            check("deleted token not in list", custom_token_id not in ids)

    # Token for a soft-deleted student must still be deletable
    r = client.post("/api/teacher/students", headers=auth_headers, json={
        "role": "student", "name": "Orphan", "surname": "Student",
    })
    orphan_id = r.json().get("data", {}).get("id") if r.status_code == 201 else None
    if orphan_id:
        r = client.post("/api/teacher/tokens", headers=auth_headers, json={"student_id": orphan_id})
        orphan_token_id = r.json().get("data", {}).get("id") if r.status_code == 201 else None
        client.delete(f"/api/teacher/students/{orphan_id}", headers=auth_headers)  # soft-delete student
        if orphan_token_id:
            r = client.delete(f"/api/teacher/tokens/{orphan_token_id}", headers=auth_headers)
            check_response("DELETE token for soft-deleted student returns 200", r, 200)

    # Delete unknown token returns 404
    r = client.delete("/api/teacher/tokens/00000000-0000-0000-0000-999999999999", headers=auth_headers)
    check_response("DELETE /api/teacher/tokens unknown returns 404", r, 404)

else:
    print("  SKIP  token tests — student creation failed")

# Token for unknown student must fail
r = client.post("/api/teacher/tokens", headers=auth_headers, json={
    "student_id": "00000000-0000-0000-0000-999999999999",
})
check_response("POST /api/teacher/tokens unknown student returns 404", r, 404)

# ── Teacher: devices ──────────────────────────────────────────────────────────
section("Teacher: devices")

r = client.get("/api/teacher/devices", headers=auth_headers)
if check_response("GET /api/teacher/devices returns 200", r, 200):
    check("data is a list", isinstance(r.json().get("data"), list))
    check("pre-seeded device in list", any(
        d.get("id") == TEST_DEVICE_ID for d in r.json().get("data", [])
    ))

r = client.get(f"/api/teacher/devices/{TEST_DEVICE_ID}", headers=auth_headers)
if check_response("GET /api/teacher/devices/{id} returns 200", r, 200):
    d = r.json().get("data", {})
    check("udid matches", d.get("udid") == "TEST-DEVICE-UDID-001")
    check("platform is ios", d.get("platform") == "ios")

r = client.put(f"/api/teacher/devices/{TEST_DEVICE_ID}", headers=auth_headers, json={
    "name": "Updated iPad",
    "grace_period_mins": 20,
})
if check_response("PUT /api/teacher/devices/{id} returns 200", r, 200):
    d = r.json().get("data", {})
    check("name updated", d.get("name") == "Updated iPad")
    check("grace_period_mins updated", d.get("grace_period_mins") == 20)

r = client.get(f"/api/teacher/devices/00000000-0000-0000-0000-999999999999", headers=auth_headers)
check_response("GET /api/teacher/devices unknown returns 404", r, 404)

# ── Teacher: dns-logs ─────────────────────────────────────────────────────────
section("Teacher: dns-logs")

r = client.get("/api/teacher/dns-logs", headers=auth_headers)
if check_response("GET /api/teacher/dns-logs returns 200", r, 200):
    page = r.json().get("data", {})
    logs = page.get("items", [])
    check("data has items list", isinstance(logs, list))
    check("list is non-empty", len(logs) > 0)
    check("logs ordered newest first", len(logs) < 2 or logs[0]["id"] >= logs[-1]["id"])

# Filter by device
r = client.get(f"/api/teacher/dns-logs?device_id={TEST_DEVICE_ID}", headers=auth_headers)
if check_response("GET /api/teacher/dns-logs?device_id= returns 200", r, 200):
    logs = r.json().get("data", {}).get("items", [])
    check("all logs belong to device", all(l["device_id"] == TEST_DEVICE_ID for l in logs))

# Filter by exact domain
r = client.get("/api/teacher/dns-logs?domain=instagram.com", headers=auth_headers)
if check_response("GET /api/teacher/dns-logs?domain= returns 200", r, 200):
    logs = r.json().get("data", {}).get("items", [])
    check("all logs match domain", all(l["domain"] == "instagram.com" for l in logs))

# Filter by partial domain (ilike)
r = client.get("/api/teacher/dns-logs?domain=instagr", headers=auth_headers)
if check_response("GET /api/teacher/dns-logs?domain=partial returns 200", r, 200):
    logs = r.json().get("data", {}).get("items", [])
    check("partial domain filter matches", all("instagr" in l["domain"] for l in logs))
    check("partial filter returns results", len(logs) > 0)

# Filter by partial domain — case insensitive
r = client.get("/api/teacher/dns-logs?domain=TIKTOK", headers=auth_headers)
if check_response("GET /api/teacher/dns-logs?domain=uppercase returns 200", r, 200):
    logs = r.json().get("data", {}).get("items", [])
    check("case-insensitive filter matches", all("tiktok" in l["domain"].lower() for l in logs))
    check("case-insensitive filter returns results", len(logs) > 0)

# Cursor pagination: fetch first page then walk to next
r = client.get("/api/teacher/dns-logs?limit=1", headers=auth_headers)
if check_response("GET /api/teacher/dns-logs?limit=1 returns 200", r, 200):
    page = r.json().get("data", {})
    check("returns at most 1 item", len(page.get("items", [])) <= 1)
    cursor = page.get("next_cursor")
    check("next_cursor is set when full page returned", cursor is not None)

    if cursor is not None:
        r2 = client.get(f"/api/teacher/dns-logs?limit=1&before={cursor}", headers=auth_headers)
        if check_response("GET /api/teacher/dns-logs?before= returns 200", r2, 200):
            items2 = r2.json().get("data", {}).get("items", [])
            check("cursor returns older results", not items2 or items2[0]["id"] < cursor)

# Unauthenticated
r = client.get("/api/teacher/dns-logs")
check_response("GET /api/teacher/dns-logs without token returns 401", r, 401)

# ── Teacher: alerts ───────────────────────────────────────────────────────────
section("Teacher: alerts")

r = client.get("/api/teacher/alerts", headers=auth_headers)
if check_response("GET /api/teacher/alerts returns 200", r, 200):
    alerts = r.json().get("data", [])
    check("data is a list", isinstance(alerts, list))
    check("test alert in list", any(a.get("id") == TEST_ALERT_ID for a in alerts))

# Acknowledge alert
r = client.put(f"/api/teacher/alerts/{TEST_ALERT_ID}", headers=auth_headers, json={
    "acknowledged": True,
})
if check_response("PUT /api/teacher/alerts/{id} acknowledge returns 200", r, 200):
    check("acknowledged is true", r.json().get("data", {}).get("acknowledged") is True)

# Resolve alert
r = client.put(f"/api/teacher/alerts/{TEST_ALERT_ID}", headers=auth_headers, json={
    "resolved_at": datetime.now(timezone.utc).isoformat(),
})
if check_response("PUT /api/teacher/alerts/{id} resolve returns 200", r, 200):
    check("resolved_at is set", r.json().get("data", {}).get("resolved_at") is not None)

# Resolved alert should no longer appear in list
r = client.get("/api/teacher/alerts", headers=auth_headers)
ids = [a.get("id") for a in r.json().get("data", [])]
check("Resolved alert not in list", TEST_ALERT_ID not in ids)

# Unknown alert
r = client.put(f"/api/teacher/alerts/00000000-0000-0000-0000-999999999999",
               headers=auth_headers, json={"acknowledged": True})
check_response("PUT /api/teacher/alerts unknown returns 404", r, 404)

# ── Teacher: blocks ───────────────────────────────────────────────────────────
section("Teacher: blocks")

r = client.get("/api/teacher/blocks", headers=auth_headers)
if check_response("GET /api/teacher/blocks returns 200", r, 200):
    check("data is a list", isinstance(r.json().get("data"), list))

# Global block rule
r = client.post("/api/teacher/blocks", headers=auth_headers, json={
    "domain": "tiktok.com",
})
if check_response("POST /api/teacher/blocks returns 201", r, 201):
    block = r.json().get("data", {})
    check("domain matches", block.get("domain") == "tiktok.com")
    check("student_id is null", block.get("student_id") is None)
    block_id = block.get("id")
else:
    block_id = None

# List should include the new rule
r = client.get("/api/teacher/blocks", headers=auth_headers)
if r.status_code == 200 and block_id:
    ids = [b.get("id") for b in r.json().get("data", [])]
    check("new block in list", block_id in ids)

# Delete
if block_id:
    r = client.delete(f"/api/teacher/blocks/{block_id}", headers=auth_headers)
    check_response("DELETE /api/teacher/blocks/{id} returns 200", r, 200)

    r = client.get("/api/teacher/blocks", headers=auth_headers)
    ids = [b.get("id") for b in r.json().get("data", [])]
    check("deleted block not in list", block_id not in ids)

# Unknown block
r = client.delete("/api/teacher/blocks/00000000-0000-0000-0000-999999999999", headers=auth_headers)
check_response("DELETE /api/teacher/blocks unknown returns 404", r, 404)

# Per-student block rule (uses token_student_id created in tokens section)
if token_student_id:
    r = client.post("/api/teacher/blocks", headers=auth_headers, json={
        "domain": "snapchat.com",
        "student_id": token_student_id,
    })
    if check_response("POST /api/teacher/blocks per-student returns 201", r, 201):
        per_block = r.json().get("data", {})
        check("per-student domain matches", per_block.get("domain") == "snapchat.com")
        check("per-student student_id set", per_block.get("student_id") == token_student_id)
        per_block_id = per_block.get("id")
    else:
        per_block_id = None

    # List should contain the per-student rule
    r = client.get("/api/teacher/blocks", headers=auth_headers)
    if r.status_code == 200 and per_block_id:
        ids = [b.get("id") for b in r.json().get("data", [])]
        check("per-student block in list", per_block_id in ids)

    # Clean up
    if per_block_id:
        r = client.delete(f"/api/teacher/blocks/{per_block_id}", headers=auth_headers)
        check_response("DELETE /api/teacher/blocks per-student returns 200", r, 200)
else:
    print("  SKIP  per-student block tests — no test student available")

# ── Teacher: schedules ────────────────────────────────────────────────────────
section("Teacher: schedules")

r = client.get("/api/teacher/schedules", headers=auth_headers)
if check_response("GET /api/teacher/schedules returns 200", r, 200):
    check("data is a list", isinstance(r.json().get("data"), list))

# Create a schedule (needs a valid student — use token_student_id if available)
schedule_student_id = token_student_id  # created in tokens section
if schedule_student_id:
    r = client.post("/api/teacher/schedules", headers=auth_headers, json={
        "student_id": schedule_student_id,
        "days_of_week": [1, 2, 3, 4, 5],
        "start_time": "09:00:00",
        "end_time": "17:00:00",
        "timezone": "Europe/Istanbul",
    })
    if check_response("POST /api/teacher/schedules returns 201", r, 201):
        sched = r.json().get("data", {})
        check("days_of_week matches", sched.get("days_of_week") == [1, 2, 3, 4, 5])
        check("timezone matches", sched.get("timezone") == "Europe/Istanbul")
        schedule_id = sched.get("id")
    else:
        schedule_id = None

    if schedule_id:
        # Update schedule
        r = client.put(f"/api/teacher/schedules/{schedule_id}", headers=auth_headers, json={
            "start_time": "08:00:00",
            "end_time": "16:00:00",
        })
        if check_response("PUT /api/teacher/schedules/{id} returns 200", r, 200):
            sched = r.json().get("data", {})
            check("start_time updated", sched.get("start_time") == "08:00:00")
            check("end_time updated", sched.get("end_time") == "16:00:00")

        # Delete schedule
        r = client.delete(f"/api/teacher/schedules/{schedule_id}", headers=auth_headers)
        check_response("DELETE /api/teacher/schedules/{id} returns 200", r, 200)

        r = client.get("/api/teacher/schedules", headers=auth_headers)
        ids = [s.get("id") for s in r.json().get("data", [])]
        check("deleted schedule not in list", schedule_id not in ids)
else:
    print("  SKIP  schedule tests — no test student available")

# Invalid days_of_week value
if schedule_student_id:
    r = client.post("/api/teacher/schedules", headers=auth_headers, json={
        "student_id": schedule_student_id,
        "days_of_week": [7],
        "start_time": "09:00:00",
        "end_time": "17:00:00",
        "timezone": "Europe/Istanbul",
    })
    check_response("POST /api/teacher/schedules invalid days returns 422", r, 422)

# Unknown schedule
r = client.put("/api/teacher/schedules/00000000-0000-0000-0000-999999999999",
               headers=auth_headers, json={"start_time": "09:00:00"})
check_response("PUT /api/teacher/schedules unknown returns 404", r, 404)

r = client.delete("/api/teacher/schedules/00000000-0000-0000-0000-999999999999", headers=auth_headers)
check_response("DELETE /api/teacher/schedules unknown returns 404", r, 404)

# ── MDM profile download ──────────────────────────────────────────────────────
section("MDM profile download")

# Unknown token
r = client.get("/api/mdm/profile/totally-invalid-token")
check_response("GET /api/mdm/profile unknown token returns 404", r, 404)

# Create a dedicated student + token for profile tests
r = client.post("/api/teacher/students", headers=auth_headers, json={
    "role": "student",
    "name": "Profile",
    "surname": "Student",
})
profile_student_id = r.json().get("data", {}).get("id") if r.status_code == 201 else None

profile_token: str | None = None
if profile_student_id:
    r = client.post("/api/teacher/tokens", headers=auth_headers, json={"student_id": profile_student_id})
    profile_token = r.json().get("data", {}).get("token") if r.status_code == 201 else None

def _extract_device_id(body: bytes) -> str:
    """Pull the X-Device-ID value out of the mobileconfig XML."""
    marker = b"<key>X-Device-ID</key>"
    idx = body.find(marker)
    if idx == -1:
        return ""
    rest = body[idx + len(marker):]
    start = rest.find(b"<string>") + len(b"<string>")
    end = rest.find(b"</string>")
    return rest[start:end].decode()

if profile_token:
    # Valid token — first download assigns pre_device_id and returns .mobileconfig
    r = client.get(f"/api/mdm/profile/{profile_token}")
    if check_response("GET /api/mdm/profile/{token} returns 200", r, 200):
        check("content-type is mobileconfig", r.headers.get("content-type", "").startswith("application/x-apple-aspen-config"))
        check("content-disposition is attachment", "attachment" in r.headers.get("content-disposition", ""))
        check("body is non-empty", len(r.content) > 0)
        check("body is XML plist", r.content.startswith(b"<?xml"))
        check("contains DNSSettings payload", b"com.apple.dnsSettings.managed" in r.content)
        check("contains X-Device-ID header", b"X-Device-ID" in r.content)
        first_device_id = _extract_device_id(r.content)
    else:
        first_device_id = ""

    # Second download must return the same pre_device_id (idempotent)
    r2 = client.get(f"/api/mdm/profile/{profile_token}")
    if check_response("GET /api/mdm/profile second download returns 200", r2, 200):
        second_device_id = _extract_device_id(r2.content)
        check("same X-Device-ID on repeated download",
              bool(first_device_id) and first_device_id == second_device_id,
              f"{first_device_id!r} != {second_device_id!r}")

    # Expired token — use the pre-seeded fixture (no asyncio.run needed)
    r = client.get(f"/api/mdm/profile/{TEST_PROFILE_TOKEN_EXPIRED}")
    check_response("GET /api/mdm/profile expired token returns 410", r, 410)

    # Used token — consume profile_token via enroll, then try profile again
    client.post("/api/mdm/enroll", json={
        "token": profile_token,
        "udid": "PROFILE-TEST-UDID-001",
        "platform": "ios",
    })
    r = client.get(f"/api/mdm/profile/{profile_token}")
    check_response("GET /api/mdm/profile used token returns 409", r, 409)
else:
    print("  SKIP  profile download tests — token creation failed")

# ── Android v2: Enroll + Checkin ──────────────────────────────────────────────
section("Android v2: Enroll + Checkin")

# Use dedicated Android token (reset by _reset_test_data)
r = client.post("/api/mdm/enroll", json={
    "token": TEST_ENROLLMENT_TOKEN_ANDROID,
    "udid": "ANDROID-UDID-001",
    "platform": "android",
    "name": "Pixel 8",
    "model": "GC3VE",
})
if check_response("POST /api/mdm/enroll returns 200", r, 200):
    device = r.json().get("data", {})
    android_id = device.get("id")
    check("platform is android", device.get("platform") == "android")
else:
    android_id = None

if android_id:
    # Heartbeat
    r = client.post(
        "/api/mdm/checkin",
        headers={"X-Device-ID": android_id},
        json={
            "os_version": "Android 14",
            "model": "Pixel 8 Pro", # update model
        }
    )
    if check_response("POST /api/mdm/checkin returns 200", r, 200):
        data = r.json().get("data", {})
        check("status is active", data.get("status") == "active")
        check("commands is a list", isinstance(data.get("commands"), list))

    # Verify device update in DB
    r = client.get(f"/api/teacher/devices/{android_id}", headers=auth_headers)
    if r.status_code == 200:
        d = r.json().get("data", {})
        check("os_version updated", d.get("os_version") == "Android 14")
        check("model updated", d.get("model") == "Pixel 8 Pro")
        check("last_checkin updated", d.get("last_checkin") is not None)

# Missing header
r = client.post("/api/mdm/checkin", json={})
check_response("POST /api/mdm/checkin without header returns 400", r, 400)

# Invalid ID
r = client.post("/api/mdm/checkin", headers={"X-Device-ID": "not-a-uuid"}, json={})
check_response("POST /api/mdm/checkin with invalid ID returns 400", r, 400)

# Unknown device
r = client.post("/api/mdm/checkin", headers={"X-Device-ID": str(uuid.uuid4())}, json={})
check_response("POST /api/mdm/checkin with unknown device returns 404", r, 404)

# ── Auth: account update ──────────────────────────────────────────────────────
section("Auth: account update")

# Wrong current password
r = client.put("/api/auth/account", headers=auth_headers, json={
    "current_password": "wrongpassword",
    "new_password": "newpassword123",
})
check_response("PUT /api/auth/account wrong password returns 422", r, 422)

# Valid name update (change then change back)
r = client.put("/api/auth/account", headers=auth_headers, json={
    "current_password": DEV_PASSWORD,
    "new_name": "dev-updated",
})
if check_response("PUT /api/auth/account name update returns 200", r, 200):
    check("name updated", r.json().get("data", {}).get("name") == "dev-updated")
    # Revert
    client.put("/api/auth/account", headers=auth_headers, json={
        "current_password": DEV_PASSWORD,
        "new_name": "dev",
    })

# Unauthenticated
r = client.put("/api/auth/account", json={
    "current_password": DEV_PASSWORD,
    "new_name": "x",
})
check_response("PUT /api/auth/account without token returns 401", r, 401)

# ── Auth: FCM token ───────────────────────────────────────────────────────────
section("Auth: FCM token")

r = client.put("/api/auth/fcm-token", headers=auth_headers, json={"token": "test-fcm-token-abc123"})
if check_response("PUT /api/auth/fcm-token returns 200", r, 200):
    check("data is null", r.json().get("data") is None)

r = client.put("/api/auth/fcm-token", json={"token": "test-fcm-token-abc123"})
check_response("PUT /api/auth/fcm-token without token returns 401", r, 401)

r = client.put("/api/auth/fcm-token", headers=auth_headers, json={})
check_response("PUT /api/auth/fcm-token missing token field returns 422", r, 422)

# Clear the test token so the scoring section below doesn't attempt a real FCM send to a fake token
client.put("/api/auth/fcm-token", headers=auth_headers, json={"token": ""})

# ── Alert scoring ─────────────────────────────────────────────────────────────
# Calls score_checkin directly with fake IPInfo so we can verify score logic
# and the FCM path without going through /api/mdm/checkin.
# To test a real FCM push: make sure FCM_CREDENTIALS_JSON is set in .env and
# the teacher has a registered FCM token (log in to the dashboard first).
section("Alert scoring")

from app.services.alert_service import score_checkin
from app.services.ip_intelligence import IPInfo as _IPInfo

async def _scoring_tests() -> list[tuple[str, bool, str]]:
    results: list[tuple[str, bool, str]] = []
    from sqlalchemy.ext.asyncio import async_sessionmaker, create_async_engine
    from app.config import settings as _settings
    from app.models.alert import Alert as _Alert
    from app.models.device import Device as _Device
    from sqlalchemy import select, delete

    fresh_engine = create_async_engine(str(_settings.DATABASE_URL))
    FreshSession = async_sessionmaker(fresh_engine, expire_on_commit=False)

    async with FreshSession() as session:
        device_result = await session.execute(
            select(_Device).where(_Device.id == uuid.UUID(TEST_DEVICE_ID))
        )
        device = device_result.scalar_one_or_none()
        if device is None:
            results.append(("score_checkin test device found", False, "device not in DB"))
            return results
        results.append(("score_checkin test device found", True, ""))

        # ── Foreign residential IP — should score 6 (SCORE_FOREIGN_COUNTRY=4 + SCORE_FOREIGN_RESIDENTIAL=2)
        ip_info = _IPInfo(
            ip="1.2.3.4",
            country="US",           # not TR → triggers SCORE_FOREIGN_COUNTRY + SCORE_FOREIGN_RESIDENTIAL
            asn="AS12345",
            ip_type="residential",
            is_vpn=False,
            is_tor=False,
            is_datacenter=False,
        )
        score = await score_checkin(session, device, ip_info)
        await session.commit()
        results.append(("score_checkin foreign residential scores >= 6", score >= 6, f"score={score}"))
        results.append(("score_checkin foreign residential meets FCM threshold", score >= 6, f"score={score}"))

        # Clean up all alerts for this device so later sub-tests start fresh
        await session.execute(
            delete(_Alert).where(_Alert.device_id == uuid.UUID(TEST_DEVICE_ID))
        )
        # Reset device status back to active
        device.status = "active"
        await session.commit()

        # ── Known VPN IP — should score >= 6 (SCORE_DATACENTER_ASN=3 + SCORE_VPN_PROVIDER=3)
        ip_info_vpn = _IPInfo(
            ip="5.6.7.8",
            country="TR",
            asn="AS9999",
            ip_type="vpn",
            is_vpn=True,
            is_tor=False,
            is_datacenter=False,
        )
        score_vpn = await score_checkin(session, device, ip_info_vpn)
        await session.commit()
        results.append(("score_checkin known VPN scores >= 6", score_vpn >= 6, f"score={score_vpn}"))

        # Clean up all alerts for this device so the clean IP test starts fresh
        await session.execute(
            delete(_Alert).where(_Alert.device_id == uuid.UUID(TEST_DEVICE_ID))
        )
        device.status = "active"
        await session.commit()

        # ── Clean residential domestic IP — should score 0
        ip_info_clean = _IPInfo(
            ip="9.10.11.12",
            country="TR",
            asn="AS1111",
            ip_type="residential",
            is_vpn=False,
            is_tor=False,
            is_datacenter=False,
        )
        score_clean = await score_checkin(session, device, ip_info_clean)
        await session.commit()
        results.append(("score_checkin clean domestic IP scores 0", score_clean == 0, f"score={score_clean}"))

    await fresh_engine.dispose()
    return results

for name, passed, detail in asyncio.run(_scoring_tests()):
    check(name, passed, detail)

# ── DNS blocks endpoint ───────────────────────────────────────────────────────
section("DNS blocks endpoint")

r = client.get("/api/dns/blocks")
if check_response("GET /api/dns/blocks returns 200", r, 200):
    blocks = r.json().get("data", None)
    check("response is a list", isinstance(blocks, list))
    # Each entry must have domain and device_id keys
    if blocks:
        check("entries have domain key", all("domain" in b for b in blocks))
        check("entries have device_id key", all("device_id" in b for b in blocks))

# ── WebSocket ────────────────────────────────────────────────────────────────
section("WebSocket")

import asyncio as _asyncio
import json as _json
import websockets as _ws

WS_BASE = "ws://localhost:8000"

async def _ws_tests() -> list[tuple[str, bool, str]]:
    results: list[tuple[str, bool, str]] = []

    import httpx as _httpx

    # Invalid token — server must reject (403 or 1008)
    try:
        async with _ws.connect(f"{WS_BASE}/api/ws?token=badtoken") as conn:
            await conn.recv()
        results.append(("WS invalid token rejected", False, "connection was accepted"))
    except Exception as e:
        msg = str(e)
        results.append(("WS invalid token rejected", "403" in msg or "1008" in msg, msg))

    # Valid token — connect, verify open, then test broadcast
    try:
        async with _ws.connect(f"{WS_BASE}/api/ws?token={token}") as conn:
            results.append(("WS valid token accepted", True, ""))

            # Create recv task BEFORE posting so it is definitely listening
            # when the server broadcasts.
            recv_task = _asyncio.create_task(conn.recv())

            async with _httpx.AsyncClient(base_url=BASE) as ac:
                await ac.post(
                    "/api/dns/log",
                    json={"device_id": TEST_DEVICE_ID, "domain": "ws-test.com", "blocked": False},
                )

            try:
                raw = await _asyncio.wait_for(recv_task, timeout=5.0)
                msg = _json.loads(raw)
                results.append(("WS receives dns_log message", msg.get("type") == "dns_log", f"type={msg.get('type')}"))
                data = msg.get("data", {})
                results.append(("WS dns_log data has domain", data.get("domain") == "ws-test.com", f"domain={data.get('domain')}"))
                results.append(("WS dns_log data has device_id", data.get("device_id") == TEST_DEVICE_ID, f"device_id={data.get('device_id')}"))
            except (_asyncio.TimeoutError, TimeoutError):
                recv_task.cancel()
                results.append(("WS receives dns_log message", False, "timed out after 5s"))
                results.append(("WS dns_log data has domain", False, "no message received"))
                results.append(("WS dns_log data has device_id", False, "no message received"))

    except Exception as e:
        results.append(("WS valid token accepted", False, str(e)))

    return results

for name, passed, detail in _asyncio.run(_ws_tests()):
    check(name, passed, detail)

# ── Dev endpoints ─────────────────────────────────────────────────────────────
section("Dev endpoints")

# List all non-dev users
r = client.get("/api/dev/users", headers=auth_headers)
if check_response("GET /api/dev/users returns 200", r, 200):
    users_list = r.json().get("data", [])
    check("data is a list", isinstance(users_list, list))
    check("no dev in list", all(u.get("role") != "dev" for u in users_list))

# List teachers
r = client.get("/api/dev/teachers", headers=auth_headers)
if check_response("GET /api/dev/teachers returns 200", r, 200):
    teachers_list = r.json().get("data", [])
    check("data is a list", isinstance(teachers_list, list))
    if teachers_list:
        check("teachers have student_count", all("student_count" in t for t in teachers_list))

# Create teacher
r = client.post("/api/dev/teachers", headers=auth_headers, json={
    "name": "TestTeacher",
    "surname": "Smoke",
    "password": "testpassword123",
})
if check_response("POST /api/dev/teachers returns 201", r, 201):
    new_teacher = r.json().get("data", {})
    check("name matches", new_teacher.get("name") == "TestTeacher")
    check("surname matches", new_teacher.get("surname") == "Smoke")
    check("is_active is true", new_teacher.get("is_active") is True)
    check("student_count is 0", new_teacher.get("student_count") == 0)
    new_teacher_id = new_teacher.get("id")
else:
    new_teacher_id = None

if new_teacher_id:
    # Update teacher name/surname
    r = client.put(f"/api/dev/teachers/{new_teacher_id}", headers=auth_headers, json={
        "name": "UpdatedTeacher",
        "surname": "Updated",
    })
    if check_response("PUT /api/dev/teachers/{id} returns 200", r, 200):
        updated = r.json().get("data", {})
        check("name updated", updated.get("name") == "UpdatedTeacher")
        check("surname updated", updated.get("surname") == "Updated")
        check("still active", updated.get("is_active") is True)

    # Disable teacher
    r = client.put(f"/api/dev/teachers/{new_teacher_id}", headers=auth_headers, json={
        "is_active": False,
    })
    if check_response("PUT /api/dev/teachers/{id} disable returns 200", r, 200):
        check("is_active is false", r.json().get("data", {}).get("is_active") is False)

    # Re-enable teacher
    r = client.put(f"/api/dev/teachers/{new_teacher_id}", headers=auth_headers, json={
        "is_active": True,
    })
    check_response("PUT /api/dev/teachers/{id} re-enable returns 200", r, 200)

    # Activity log — empty for brand-new teacher
    r = client.get(f"/api/dev/teachers/{new_teacher_id}/activity", headers=auth_headers)
    if check_response("GET /api/dev/teachers/{id}/activity returns 200", r, 200):
        activity = r.json().get("data", [])
        check("activity is a list", isinstance(activity, list))
        # No students, tokens or blocks yet — should be empty
        check("activity is empty for new teacher", len(activity) == 0)

    # Unknown teacher
    r = client.get("/api/dev/teachers/00000000-0000-0000-0000-999999999999/activity",
                   headers=auth_headers)
    check_response("GET /api/dev/teachers unknown activity returns 404", r, 404)

    r = client.put("/api/dev/teachers/00000000-0000-0000-0000-999999999999",
                   headers=auth_headers, json={"name": "x"})
    check_response("PUT /api/dev/teachers unknown returns 404", r, 404)

    # Delete (soft-disable) teacher
    r = client.delete(f"/api/dev/teachers/{new_teacher_id}", headers=auth_headers)
    check_response("DELETE /api/dev/teachers/{id} returns 200", r, 200)

    # Teacher should now be disabled (still in list but is_active=false)
    r = client.get("/api/dev/teachers", headers=auth_headers)
    if r.status_code == 200:
        match = next((t for t in r.json().get("data", []) if t.get("id") == new_teacher_id), None)
        check("deleted teacher is disabled", match is not None and match.get("is_active") is False)
else:
    print("  SKIP  teacher update/delete tests — teacher creation failed")

# Dev-only routes must reject non-dev users
r = client.get("/api/dev/users")
check_response("GET /api/dev/users without token returns 401", r, 401)

# ── Dev: fire-test-alert ──────────────────────────────────────────────────────
section("Dev: fire-test-alert")

r = client.post("/api/dev/fire-test-alert", headers=auth_headers)
if check_response("POST /api/dev/fire-test-alert returns 200", r, 200):
    d = r.json().get("data", {})
    check("score > 0", d.get("score", 0) > 0)
    check("score >= FCM_THRESHOLD (6)", d.get("score", 0) >= 6)
    check("alert_fired is true", d.get("alert_fired") is True)
    check("device_id is present", bool(d.get("device_id")))
    check("fcm_configured is bool", isinstance(d.get("fcm_configured"), bool))
    check("teacher_has_fcm_token is bool", isinstance(d.get("teacher_has_fcm_token"), bool))

r = client.post("/api/dev/fire-test-alert")
check_response("POST /api/dev/fire-test-alert without token returns 401", r, 401)

# ── Post-run teardown ─────────────────────────────────────────────────────────
# Hard-delete test teachers so they don't appear in the dashboard between runs.
# (DELETE /api/dev/teachers only soft-disables — we need an actual DB delete.)
# Use a fresh engine so asyncpg doesn't try to close connections from a previous loop.
async def _teardown() -> None:
    from sqlalchemy.ext.asyncio import async_sessionmaker, create_async_engine
    from app.config import settings
    from app.models.alert import Alert as _Alert
    from app.models.block_rule import BlockRule as _BlockRule
    from app.models.device import Device as _Device
    from app.models.dns_log import DnsLog as _DnsLog
    from app.models.enrollment_token import EnrollmentToken as _Token
    from app.models.user import User as _User

    fresh_engine = create_async_engine(str(settings.DATABASE_URL))
    FreshSession = async_sessionmaker(fresh_engine, expire_on_commit=False)

    async with FreshSession() as session:
        # Remove alerts fired by the fire-test-alert endpoint during this run.
        # These target real devices so they'd pollute the dashboard otherwise.
        await session.execute(
            delete(_Alert).where(_Alert.type == "vpn_suspected", _Alert.score >= 6)
        )

        # Delete test teachers (soft-disables leave rows behind)
        await session.execute(
            delete(_User).where(
                _User.role == "teacher",
                _User.name.in_(["TestTeacher", "UpdatedTeacher", "DebugTeacher"]),
            )
        )

        # Delete test students created by the dev account (all except the seeded fixture)
        dev_ids = (select(_User.id).where(_User.role == "dev").scalar_subquery())
        student_ids = (
            await session.execute(
                select(_User.id).where(
                    _User.role == "student",
                    _User.id != _TEST_STUDENT_ID,
                    _User.created_by.in_(dev_ids),
                )
            )
        ).scalars().all()

        if student_ids:
            device_ids = (
                await session.execute(
                    select(_Device.id).where(_Device.student_id.in_(student_ids))
                )
            ).scalars().all()
            # Tokens must be deleted before devices (enrollment_tokens.device_id FK)
            await session.execute(delete(_Token).where(_Token.student_id.in_(student_ids)))
            if device_ids:
                await session.execute(delete(_Alert).where(_Alert.device_id.in_(device_ids)))
                await session.execute(delete(_DnsLog).where(_DnsLog.device_id.in_(device_ids)))
                await session.execute(delete(_Device).where(_Device.id.in_(device_ids)))
            await session.execute(delete(_BlockRule).where(_BlockRule.student_id.in_(student_ids)))
            await session.execute(delete(_User).where(_User.id.in_(student_ids)))

        await session.commit()

    await fresh_engine.dispose()

asyncio.run(_teardown())

# ── Summary ───────────────────────────────────────────────────────────────────
print(f"\n{'─' * 40}")
if failures == 0:
    print(f"  {PASS}  All tests passed")
else:
    print(f"  {FAIL}  {failures} test(s) failed:")
    for name, detail in failed_tests:
        print(f"    - {name}" + (f": {detail}" if detail else ""))
    sys.exit(1)
