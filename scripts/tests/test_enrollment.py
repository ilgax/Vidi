"""
Vidi — Android Enrollment Smoke Test
=====================================
Simulates the full Android enrollment + heartbeat flow against the
production server (or any base URL you specify).

Usage:
    python test_enrollment.py https://panel.example.com  # explicit deployment
    python test_enrollment.py http://localhost:8001    # local dev

Steps:
    1. Login as dev
    2. Create a teacher
    3. Login as teacher
    4. Create a student
    5. Generate an enrollment token
    6. Enroll an Android device using that token
    7. Send a heartbeat checkin
    8. Verify device appears in teacher's device list
    9. Cleanup (unenroll device, delete student, delete teacher)
"""

import sys
import argparse
import uuid
import httpx

parser = argparse.ArgumentParser(description="Enrollment smoke test against an explicit disposable deployment")
parser.add_argument("base_url", help="Explicit API gateway URL")
BASE = parser.parse_args().base_url.rstrip("/")

# ── Credentials ───────────────────────────────────────────────────────────────
DEV_NAME = "dev"
DEV_PASSWORD = input(f"Enter dev password for {BASE}: ").strip()

PASS = "\033[92mPASS\033[0m"
FAIL = "\033[91mFAIL\033[0m"

failures = 0


def check(name: str, condition: bool, detail: str = "") -> None:
    global failures
    if condition:
        print(f"  {PASS}  {name}")
    else:
        failures += 1
        print(f"  {FAIL}  {name}" + (f" — {detail}" if detail else ""))


def section(title: str) -> None:
    print(f"\n{title}")
    print("-" * len(title))


client = httpx.Client(base_url=BASE, timeout=30.0)

# ── 1. Login as dev ───────────────────────────────────────────────────────────
section("1. Login as dev")
r = client.post("/api/auth/login", data={"username": DEV_NAME, "password": DEV_PASSWORD})
check("POST /api/auth/login returns 200", r.status_code == 200, r.text)
dev_token = r.json().get("access_token", "")
check("Got access_token", bool(dev_token))
if not dev_token:
    print("\nCannot continue without dev token.")
    sys.exit(1)
dev_headers = {"Authorization": f"Bearer {dev_token}"}

# ── 2. Create a teacher ───────────────────────────────────────────────────────
section("2. Create a teacher")
teacher_name = f"EnrollTestTeacher-{uuid.uuid4().hex[:6]}"
r = client.post("/api/dev/teachers", headers=dev_headers, json={
    "name": teacher_name,
    "password": "testpassword123",
})
check("POST /api/dev/teachers returns 201", r.status_code == 201, r.text)
teacher_id = r.json().get("data", {}).get("id")
check("Got teacher id", bool(teacher_id))

# ── 3. Login as teacher ───────────────────────────────────────────────────────
section("3. Login as teacher")
r = client.post("/api/auth/login", data={"username": teacher_name, "password": "testpassword123"})
check("POST /api/auth/login as teacher returns 200", r.status_code == 200, r.text)
teacher_token = r.json().get("access_token", "")
check("Got teacher access_token", bool(teacher_token))
teacher_headers = {"Authorization": f"Bearer {teacher_token}"}

# ── 4. Create a student ───────────────────────────────────────────────────────
section("4. Create a student")
r = client.post("/api/teacher/students", headers=teacher_headers, json={
    "role": "student",
    "name": "Enroll",
    "surname": "TestStudent",
})
check("POST /api/teacher/students returns 201", r.status_code == 201, r.text)
student_id = r.json().get("data", {}).get("id")
check("Got student id", bool(student_id))

# ── 5. Generate enrollment token ──────────────────────────────────────────────
section("5. Generate enrollment token")
r = client.post("/api/teacher/tokens", headers=teacher_headers, json={
    "student_id": student_id,
    "target_platform": "android",
})
check("POST /api/teacher/tokens returns 201", r.status_code == 201, r.text)
token_data = r.json().get("data", {})
enrollment_token = token_data.get("token")
check("Got enrollment token", bool(enrollment_token))
print(f"         Token: {enrollment_token}")
print(f"         Profile URL: {BASE}/api/mdm/profile/{enrollment_token}")

# ── 6. Enroll Android device ──────────────────────────────────────────────────
section("6. Enroll Android device")
test_udid = f"android-test-{uuid.uuid4().hex[:8]}"
r = client.post("/api/mdm/enroll", json={
    "token": enrollment_token,
    "udid": test_udid,
    "platform": "android",
    "name": "Test Android Phone",
    "model": "Pixel 9",
    "os_version": "15",
})
check("POST /api/mdm/enroll returns 200", r.status_code == 200, r.text)
device_data = r.json().get("data", {})
device_id = device_data.get("id")
check("Got device id", bool(device_id))
check("Platform is android", device_data.get("platform") == "android")
check("Enrollment status is enrolled", device_data.get("enrollment_status") == "enrolled")
check("Name matches", device_data.get("name") == "Test Android Phone")
print(f"         Device ID: {device_id}")

# ── 7. Send heartbeat checkin ─────────────────────────────────────────────────
section("7. Send heartbeat checkin")
r = client.post("/api/mdm/checkin", headers={"X-Device-ID": device_id}, json={
    "os_version": "15",
    "model": "Pixel 9 Pro",
    "name": "Test Android Phone",
})
check("POST /api/mdm/checkin returns 200", r.status_code == 200, r.text)
checkin_data = r.json().get("data", {})
check("Enrollment status is enrolled", checkin_data.get("enrollment_status") == "enrolled")
check("DNS status is derived", checkin_data.get("dns_status") in {"active", "silent", "degraded", "unknown"})
check("Commands list present", isinstance(checkin_data.get("commands"), list))

# ── 8. Verify device in teacher's device list ─────────────────────────────────
section("8. Verify device in teacher's device list")
r = client.get("/api/teacher/devices", headers=teacher_headers)
check("GET /api/teacher/devices returns 200", r.status_code == 200, r.text)
devices = r.json().get("data", [])
enrolled = next((d for d in devices if d.get("id") == device_id), None)
check("Device appears in teacher's list", enrolled is not None)
if enrolled:
    check("last_checkin is set", enrolled.get("last_checkin") is not None)
    check("model updated by checkin", enrolled.get("model") == "Pixel 9 Pro")

# ── 9. Cleanup ────────────────────────────────────────────────────────────────
section("9. Cleanup")
if device_id:
    r = client.delete(f"/api/teacher/devices/{device_id}", headers=teacher_headers)
    check("DELETE /api/teacher/devices/{id} removes enrollment", r.status_code == 200, r.text)

if student_id:
    r = client.delete(f"/api/teacher/students/{student_id}", headers=teacher_headers)
    check("DELETE /api/teacher/students/{id} returns 200", r.status_code == 200, r.text)

if teacher_id:
    r = client.delete(f"/api/dev/teachers/{teacher_id}", headers=dev_headers)
    check("DELETE /api/dev/teachers/{id} returns 200", r.status_code == 200, r.text)

# ── Summary ───────────────────────────────────────────────────────────────────
print(f"\n{'─' * 40}")
if failures == 0:
    print(f"  {PASS}  All enrollment tests passed!")
else:
    print(f"  {FAIL}  {failures} test(s) failed.")
    sys.exit(1)
