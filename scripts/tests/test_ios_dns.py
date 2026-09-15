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


def parse_mobileconfig(body: bytes) -> tuple[dict, dict, dict, dict]:
    plist = plistlib.loads(body)
    payloads = plist.get("PayloadContent")
    if plist.get("PayloadType") != "Configuration" or not isinstance(payloads, list):
        raise ValueError("profile is not a Configuration plist")
    by_type = {payload.get("PayloadType"): payload for payload in payloads}
    if (
        set(by_type)
        != {
            "com.apple.mdm",
            "com.apple.security.pkcs12",
            "com.apple.dnsSettings.managed",
        }
        or len(payloads) != 3
    ):
        raise ValueError(
            "profile must contain exactly MDM, PKCS#12, and managed DNS payloads"
        )
    return (
        plist,
        by_type["com.apple.mdm"],
        by_type["com.apple.security.pkcs12"],
        by_type["com.apple.dnsSettings.managed"],
    )


def check_mobileconfig_contract(body: bytes) -> str:
    plist, mdm, p12, dns = parse_mobileconfig(body)
    check("PayloadVersion is 1", plist.get("PayloadVersion") == 1)
    check(
        "child PayloadVersions are 1",
        all(p.get("PayloadVersion") == 1 for p in plist["PayloadContent"]),
    )
    check(
        "MDM uses the configured endpoint",
        mdm.get("ServerURL") == "https://mdm.example.com/mdm",
    )
    expected_topic = os.getenv("MDM_PUSH_TOPIC", "").strip()
    check("MDM APNs topic is present", bool(mdm.get("Topic")))
    if expected_topic:
        check("MDM uses the configured APNs topic", mdm.get("Topic") == expected_topic)
    check("MDM checkout removal is enabled", mdm.get("CheckOutWhenRemoved") is True)
    check(
        "MDM references the PKCS#12 payload",
        mdm.get("IdentityCertificateUUID") == p12.get("PayloadUUID"),
    )
    dns_settings = dns.get("DNSSettings", {})
    from urllib.parse import urlsplit

    endpoint = urlsplit(dns_settings.get("ServerURL", ""))
    expected = urlsplit(os.environ.get("DNS_PUBLIC_URL", "https://dns.example.com"))
    check(
        "managed DNS uses the dedicated DNS host",
        endpoint.scheme == "https" and endpoint.netloc == expected.netloc,
    )
    parts = endpoint.path.split("/")
    check(
        "managed DNS has a device credential path",
        len(parts) == 4 and parts[1] == "dns-query" and len(parts[3]) == 43,
    )
    for key in (
        "PayloadCertificateUUID",
        "ServerAddresses",
        "SupplementalMatchDomains",
        "AllowFailover",
    ):
        check("managed DNS omits " + key, key not in dns_settings)
    check("profile has System scope", plist.get("PayloadScope") == "System")
    check(
        "captive probe enabled",
        dns.get("OnDemandRules")
        == [
            {
                "Action": "Connect",
                "URLStringProbe": "http://captive.apple.com/hotspot-detect.html",
            }
        ],
    )
    check("managed DNS has no token header", "HTTPExtraHeaders" not in dns_settings)
    check("managed DNS has no custom ServerName", "ServerName" not in dns_settings)
    check(
        "PKCS#12 payload contains identity data",
        bool(p12.get("PayloadContent")) and bool(p12.get("Password")),
    )
    return p12.get("PayloadContent", "")


client = httpx.Client(base_url=BASE, timeout=30.0)

try:
    section("1. Login as dev")
    r = client.post(
        "/api/auth/login", data={"username": DEV_NAME, "password": DEV_PASSWORD}
    )
    check("Login success", r.status_code == 200)
    dev_token = r.json().get("access_token")
    dev_headers = {"Authorization": f"Bearer {dev_token}"}

    section("2. Create a teacher")
    teacher_name = f"iOSTestTeacher-{uuid.uuid4().hex[:6]}"
    teacher_pass = "testpassword123"
    r = client.post(
        "/api/dev/teachers",
        headers=dev_headers,
        json={"name": teacher_name, "password": teacher_pass},
    )
    check("Teacher created", r.status_code == 201)
    teacher_id = r.json().get("data", {}).get("id")

    section("3. Login as teacher")
    r = client.post(
        "/api/auth/login", data={"username": teacher_name, "password": teacher_pass}
    )
    check("Teacher login success", r.status_code == 200)
    teacher_token = r.json().get("access_token")
    teacher_headers = {"Authorization": f"Bearer {teacher_token}"}

    section("4. Create a student")
    r = client.post(
        "/api/teacher/students",
        headers=teacher_headers,
        json={"role": "student", "name": "iOS", "surname": "TestStudent"},
    )
    check("Student created", r.status_code == 201)
    student_id = r.json().get("data", {}).get("id")

    section("5. Generate enrollment token")
    r = client.post(
        "/api/teacher/tokens",
        headers=teacher_headers,
        json={"student_id": student_id, "target_platform": "ios"},
    )
    check("Token generated", r.status_code == 201)
    enrollment_token = r.json().get("data", {}).get("token")

    section("6. Download profile")
    r = client.get(f"/api/mdm/profile/{enrollment_token}")
    check("Profile downloaded", r.status_code == 200)
    profile_content = r.content

    section("7. Verify current combined profile contract")
    first_p12_data = check_mobileconfig_contract(profile_content)

    section("8. Verify reservation retry semantics")
    r = client.get(f"/api/mdm/profile/{enrollment_token}")
    check(
        "Second download preserves the reservation",
        r.status_code in (httpx.codes.OK, httpx.codes.CONFLICT),
    )
    if r.status_code == httpx.codes.OK:
        second_p12_data = check_mobileconfig_contract(r.content)
        check("retry keeps the PKCS#12 payload data", second_p12_data == first_p12_data)

    section("9. Cleanup")
    if student_id:
        client.delete(f"/api/teacher/students/{student_id}", headers=teacher_headers)
    if teacher_id:
        client.delete(f"/api/dev/teachers/{teacher_id}", headers=dev_headers)
    print("Cleanup complete.")

finally:
    client.close()

print(f"\nSummary: {PASS if failures == 0 else FAIL} ({failures} failures)")
if failures > 0:
    sys.exit(1)
