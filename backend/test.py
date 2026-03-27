"""
MiHRu API smoke tests.
Run inside the container: docker compose exec backend python test.py
"""

import asyncio
import sys
from datetime import datetime, timedelta, timezone

import httpx
from sqlalchemy import delete, select, update

from app.database import async_session_factory
from app.models.device import Device
from app.models.enrollment_token import EnrollmentToken

BASE = "http://localhost:8000"
DEV_EMAIL = "79969769+ilgax@users.noreply.github.com"
DEV_PASSWORD = "changethisinproduction"
TEST_DEVICE_ID = "00000000-0000-0000-0000-000000000002"
TEST_ENROLLMENT_TOKEN = "00000000-0000-0000-0000-000000000003"

PASS = "\033[92mPASS\033[0m"
FAIL = "\033[91mFAIL\033[0m"

failures = 0


async def _reset_test_data() -> None:
    """Reset stateful test fixtures so the suite is idempotent across runs."""
    async with async_session_factory() as session:
        # Must NULL out device_id on the token BEFORE deleting the device (FK constraint)
        await session.execute(
            update(EnrollmentToken)
            .where(EnrollmentToken.token == TEST_ENROLLMENT_TOKEN)
            .values(
                used_at=None,
                device_id=None,
                expires_at=datetime.now(timezone.utc) + timedelta(minutes=15),
            )
        )
        # Now safe to delete the enrolled device
        await session.execute(
            delete(Device).where(Device.udid == "NEW-DEVICE-UDID-001")
        )
        # Remove enrollment tokens for test students before deleting the students
        from app.models.user import User
        test_emails = [
            "student-a@example.com",
            "student-a-updated@example.com",
            "token-student@example.com",
        ]
        student_ids_result = await session.execute(
            select(User.id).where(User.email.in_(test_emails))
        )
        test_student_ids = [row[0] for row in student_ids_result.all()]
        if test_student_ids:
            await session.execute(
                delete(EnrollmentToken).where(
                    EnrollmentToken.student_id.in_(test_student_ids)
                )
            )
        await session.execute(
            delete(User).where(User.email.in_(test_emails))
        )
        await session.commit()


def check(name: str, condition: bool, detail: str = "") -> None:
    global failures
    if condition:
        print(f"  {PASS}  {name}")
    else:
        failures += 1
        print(f"  {FAIL}  {name}" + (f" — {detail}" if detail else ""))


def check_response(name: str, r: httpx.Response, expected_status: int) -> bool:
    ok = r.status_code == expected_status
    check(name, ok, f"got {r.status_code}: {r.text}" if not ok else "")
    return ok


def section(title: str) -> None:
    print(f"\n{title}")
    print("-" * len(title))


asyncio.run(_reset_test_data())

client = httpx.Client(base_url=BASE)

# ── Health ────────────────────────────────────────────────────────────────────
section("Health")
r = client.get("/api/health")
check("GET /api/health returns 200", r.status_code == 200)
check("data.status is ok", r.json().get("data", {}).get("status") == "ok")

# ── Auth ──────────────────────────────────────────────────────────────────────
section("Auth")
r = client.post("/api/auth/login", data={"username": DEV_EMAIL, "password": DEV_PASSWORD})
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
check("email matches", me.get("email") == DEV_EMAIL)

r = client.get("/api/auth/me")
check_response("GET /api/auth/me without token returns 401", r, 401)

r = client.post("/api/auth/login", data={"username": DEV_EMAIL, "password": "wrongpassword"})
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
    r = client.post("/api/mdm/checkin")
    check_response("POST /api/mdm/checkin returns 200", r, 200)
    check("commands list present", "commands" in r.json())

# ── Teacher: students ─────────────────────────────────────────────────────────
section("Teacher: students")

# List students (dev sees all)
r = client.get("/api/teacher/students", headers=auth_headers)
if check_response("GET /api/teacher/students returns 200", r, 200):
    check("data is a list", isinstance(r.json().get("data"), list))

# Create a student
r = client.post("/api/teacher/students", headers=auth_headers, json={
    "email": "student-a@example.com",
    "password": "testpassword123",
    "role": "student",
})
if check_response("POST /api/teacher/students returns 201", r, 201):
    student = r.json().get("data", {})
    check("role is student", student.get("role") == "student")
    check("is_active is true", student.get("is_active") is True)
    student_id = student.get("id")
else:
    student_id = None

# Duplicate email must fail
r = client.post("/api/teacher/students", headers=auth_headers, json={
    "email": "student-a@example.com",
    "password": "testpassword123",
    "role": "student",
})
check_response("POST /api/teacher/students duplicate email returns 409", r, 409)

if student_id:
    # Get student
    r = client.get(f"/api/teacher/students/{student_id}", headers=auth_headers)
    check_response("GET /api/teacher/students/{id} returns 200", r, 200)

    # Update student
    r = client.put(f"/api/teacher/students/{student_id}", headers=auth_headers, json={
        "email": "student-a-updated@example.com",
    })
    if check_response("PUT /api/teacher/students/{id} returns 200", r, 200):
        check("email updated", r.json().get("data", {}).get("email") == "student-a-updated@example.com")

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
    "email": "token-student@example.com",
    "password": "testpassword123",
    "role": "student",
})
token_student_id = r.json().get("data", {}).get("id") if r.status_code == 201 else None

if token_student_id:
    r = client.post("/api/teacher/tokens", headers=auth_headers, json={
        "student_id": token_student_id,
    })
    if check_response("POST /api/teacher/tokens returns 201", r, 201):
        t = r.json().get("data", {})
        check("token is a string", isinstance(t.get("token"), str))
        check("used_at is null", t.get("used_at") is None)
        check("device_id is null", t.get("device_id") is None)

    r = client.get("/api/teacher/tokens", headers=auth_headers)
    if check_response("GET /api/teacher/tokens returns 200", r, 200):
        check("data is a list", isinstance(r.json().get("data"), list))
        check("list is non-empty", len(r.json().get("data", [])) > 0)
else:
    print("  SKIP  token tests — student creation failed")

# Token for unknown student must fail
r = client.post("/api/teacher/tokens", headers=auth_headers, json={
    "student_id": "00000000-0000-0000-0000-999999999999",
})
check_response("POST /api/teacher/tokens unknown student returns 404", r, 404)

# ── Summary ───────────────────────────────────────────────────────────────────
print(f"\n{'─' * 40}")
if failures == 0:
    print(f"  {PASS}  All tests passed")
else:
    print(f"  {FAIL}  {failures} test(s) failed")
    sys.exit(1)
