import sys
import uuid
import httpx
import os

# Default to local dev port 8001
BASE = sys.argv[1].rstrip("/") if len(sys.argv) > 1 else "http://localhost:8001"

# Credentials
DEV_NAME = "dev"
DEV_PASSWORD = os.getenv("DEV_PASSWORD") or "changethisinproduction"

PASS = "\033[92mPASS\033[0m"
FAIL = "\033[91mFAIL\033[0m"

failures = 0

def check(name: str, condition: bool, detail: str = "", response: httpx.Response = None) -> None:
    global failures
    if condition:
        print(f"  {PASS}  {name}")
    else:
        failures += 1
        print(f"  {FAIL}  {name}" + (f" - {detail}" if detail else ""))
        if response is not None:
            print(f"    Status: {response.status_code}")
            try:
                print(f"    Body: {response.json()}")
            except:
                print(f"    Body: {response.text}")

def section(title: str) -> None:
    print(f"\n{title}")
    print("-" * len(title))

client = httpx.Client(base_url=BASE, timeout=30.0)

try:
    section("1. Login as dev")
    r = client.post("/api/auth/login", data={"username": DEV_NAME, "password": DEV_PASSWORD})
    check("Login success", r.status_code == 200)
    dev_token = r.json().get("access_token")
    dev_headers = {"Authorization": f"Bearer {dev_token}"}

    section("2. Setup Teacher & Student")
    teacher_name = f"IPTestTeacher-{uuid.uuid4().hex[:6]}"
    r = client.post("/api/dev/teachers", headers=dev_headers, json={"name": teacher_name, "password": "testpassword123"})
    teacher_id = r.json().get("data", {}).get("id")
    
    r = client.post("/api/auth/login", data={"username": teacher_name, "password": "testpassword123"})
    teacher_token = r.json().get("access_token")
    teacher_headers = {"Authorization": f"Bearer {teacher_token}"}

    r = client.post("/api/teacher/students", headers=teacher_headers, json={"role": "student", "name": "IP", "surname": "Tester"})
    student_id = r.json().get("data", {}).get("id")

    section("3. Generate enrollment token & download profile")
    r = client.post("/api/teacher/tokens", headers=teacher_headers, json={"student_id": student_id, "target_platform": "ios"})
    enrollment_token = r.json().get("data", {}).get("token")
    
    r = client.get(f"/api/mdm/profile/{enrollment_token}")
    import plistlib
    plist = plistlib.loads(r.content)
    device_id = ""
    for payload in plist.get("PayloadContent", []):
        if payload.get("PayloadType") == "com.apple.dnsSettings.managed":
            device_id = payload.get("DNSSettings", {}).get("HTTPExtraHeaders", {}).get("X-Device-ID", "")
    
    check("Got device_id", bool(device_id))

    section("4. Send DNS log with IP (8.8.8.8)")
    # Use a known datacenter IP (Google)
    test_ip = "8.8.8.8"
    r = client.post("/api/dns/log", json={
        "device_id": device_id, 
        "domain": "test-ip.com", 
        "blocked": False,
        "ip": test_ip
    })
    check("DNS log with IP accepted", r.status_code == 200, response=r)

    section("5. Verify Device metadata update")
    r = client.get("/api/teacher/devices", headers=teacher_headers)
    devices = r.json().get("data", [])
    device = next((d for d in devices if d.get("id") == device_id), None)
    
    check("Device exists", device is not None, response=r)
    if device:
        check(f"last_ip is {test_ip}", device.get("last_ip") == test_ip)
        check("last_ip_type is datacenter or vpn", device.get("last_ip_type") in ("datacenter", "vpn"), detail=f"Actual: {device.get('last_ip_type')}")
        check("last_asn is populated", bool(device.get("last_asn")))
        print(f"    ASN: {device.get('last_asn')}")

    section("6. Cleanup")
    if student_id: client.delete(f"/api/teacher/students/{student_id}", headers=teacher_headers)
    if teacher_id: client.delete(f"/api/dev/teachers/{teacher_id}", headers=dev_headers)

finally:
    client.close()

print(f"\nSummary: {PASS if failures == 0 else FAIL} ({failures} failures)")
if failures > 0: sys.exit(1)
