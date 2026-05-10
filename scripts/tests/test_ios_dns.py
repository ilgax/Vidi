import sys
import uuid
import httpx
import plistlib
import os

# Default to local dev port 8001
BASE = sys.argv[1].rstrip("/") if len(sys.argv) > 1 else "http://localhost:8001"

# Credentials
DEV_NAME = "dev"
DEV_PASSWORD = os.getenv("DEV_PASSWORD") or "changethisinproduction"

PASS = "\033[92mPASS\033[0m"
FAIL = "\033[91mFAIL\033[0m"

failures = 0

def check(name: str, condition: bool, detail: str = "") -> None:
    global failures
    if condition:
        print(f"  {PASS}  {name}")
    else:
        failures += 1
        print(f"  {FAIL}  {name}" + (f" - {detail}" if detail else ""))

def section(title: str) -> None:
    print(f"\n{title}")
    print("-" * len(title))

def extract_device_id(body: bytes) -> str:
    """Extract X-Device-ID from the .mobileconfig plist."""
    try:
        plist = plistlib.loads(body)
        for payload in plist.get("PayloadContent", []):
            if payload.get("PayloadType") == "com.apple.dnsSettings.managed":
                return payload.get("DNSSettings", {}).get("HTTPExtraHeaders", {}).get("X-Device-ID", "")
    except Exception as e:
        print(f"Error parsing plist: {e}")
    return ""

client = httpx.Client(base_url=BASE, timeout=30.0)

try:
    section("1. Login as dev")
    r = client.post("/api/auth/login", data={"username": DEV_NAME, "password": DEV_PASSWORD})
    check("Login success", r.status_code == 200)
    dev_token = r.json().get("access_token")
    dev_headers = {"Authorization": f"Bearer {dev_token}"}

    section("2. Create a teacher")
    teacher_name = f"iOSTestTeacher-{uuid.uuid4().hex[:6]}"
    teacher_pass = "testpassword123"
    r = client.post("/api/dev/teachers", headers=dev_headers, json={"name": teacher_name, "password": teacher_pass})
    check("Teacher created", r.status_code == 201)
    teacher_id = r.json().get("data", {}).get("id")

    section("3. Login as teacher")
    r = client.post("/api/auth/login", data={"username": teacher_name, "password": teacher_pass})
    check("Teacher login success", r.status_code == 200)
    teacher_token = r.json().get("access_token")
    teacher_headers = {"Authorization": f"Bearer {teacher_token}"}

    section("4. Create a student")
    r = client.post("/api/teacher/students", headers=teacher_headers, json={"role": "student", "name": "iOS", "surname": "TestStudent"})
    check("Student created", r.status_code == 201)
    student_id = r.json().get("data", {}).get("id")

    section("5. Generate enrollment token")
    r = client.post("/api/teacher/tokens", headers=teacher_headers, json={"student_id": student_id})
    check("Token generated", r.status_code == 201)
    enrollment_token = r.json().get("data", {}).get("token")

    section("6. Download profile")
    r = client.get(f"/api/mdm/profile/{enrollment_token}")
    check("Profile downloaded", r.status_code == 200)
    profile_content = r.content

    section("7. Verify token consumed (409)")
    r = client.get(f"/api/mdm/profile/{enrollment_token}")
    check("Second download returns 409", r.status_code == 409)

    section("8. Parse pre_device_id")
    pre_device_id_str = extract_device_id(profile_content)
    check("Parsed pre_device_id", bool(pre_device_id_str))
    pre_device_id = uuid.UUID(pre_device_id_str)

    section("9. Send DNS log (Auto-enroll)")
    r = client.post("/api/dns/log", json={"device_id": str(pre_device_id), "domain": "example.com", "blocked": False})
    check("DNS log accepted", r.status_code == 200)

    section("10. Verify Device record")
    r = client.get("/api/teacher/devices", headers=teacher_headers)
    devices = r.json().get("data", [])
    device = next((d for d in devices if d.get("id") == str(pre_device_id)), None)
    check("Device automatically created", device is not None)

    section("11. Verify Device metadata")
    if device:
        check("Platform is ios", device.get("platform") == "ios")
        check("Status is active", device.get("status") == "active")

    section("12. Cleanup")
    if student_id:
        client.delete(f"/api/teacher/students/{student_id}", headers=teacher_headers)
    if teacher_id:
        client.delete(f"/api/dev/teachers/{teacher_id}", headers=dev_headers)
    print("Cleanup complete.")

finally:
    client.close()

print(f"\nSummary: {PASS if failures == 0 else FAIL} ({failures} failures)")
if failures > 0: sys.exit(1)
