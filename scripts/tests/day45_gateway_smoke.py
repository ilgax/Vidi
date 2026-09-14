"""Exercise Day 4-5 APIs and DNS policy through the isolated local gateway."""

from __future__ import annotations

import argparse
from concurrent.futures import ThreadPoolExecutor
import json
from pathlib import Path
import sys
import time
from urllib.parse import quote, urlencode
from urllib.request import Request, urlopen
import uuid

sys.path.insert(0, str(Path(__file__).resolve().parent))

from day2_gateway_smoke import (  # noqa: E402
    dns_query,
    read_env_value,
    request,
    require_status,
)


CATEGORY_IDS = {
    "abuse",
    "ads",
    "crypto",
    "drugs",
    "facebook",
    "fraud",
    "gambling",
    "malware",
    "phishing",
    "piracy",
    "porn",
    "ransomware",
    "redirect",
    "scam",
    "tiktok",
    "torrent",
    "tracking",
    "twitter",
}


def response_data(result: tuple[int, bytes], label: str, status: int) -> object:
    body = require_status(label, result, status)
    return json.loads(body)["data"]


def login(base_url: str, env_file: Path) -> str:
    password = read_env_value(env_file, "DEV_PASSWORD")
    body = urlencode({"username": "dev", "password": password}).encode()
    response_body = require_status(
        "dashboard login",
        request(
            base_url,
            "POST",
            "/api/auth/login",
            body=body,
            content_type="application/x-www-form-urlencoded",
        ),
        200,
    )
    payload = json.loads(response_body)
    if "data" in payload:
        payload = payload["data"]
    return payload["access_token"]


def create_student_and_device(
    base_url: str,
    token: str,
    label: str,
) -> tuple[str, str, str]:
    suffix = uuid.uuid4().hex[:10]
    student = response_data(
        request(
            base_url,
            "POST",
            "/api/teacher/students",
            bearer=token,
            body={"role": "student", "name": "Day45", "surname": f"{label}-{suffix}"},
        ),
        f"{label} student creation",
        201,
    )
    student_id = student["id"]
    try:
        enrollment = response_data(
            request(
                base_url,
                "POST",
                "/api/teacher/tokens",
                bearer=token,
                body={"student_id": student_id, "target_platform": "android"},
            ),
            f"{label} enrollment token",
            201,
        )
        device_token = response_data(
            request(
                base_url,
                "POST",
                "/api/mdm/enroll",
                body={
                    "token": enrollment["token"],
                    "udid": f"DAY45-SMOKE-{label.upper()}-{suffix}",
                    "platform": "android",
                    "name": f"Day 4-5 {label}",
                    "model": "API 35",
                    "os_version": "Android 15",
                },
            ),
            f"{label} Android enrollment",
            201,
        )["id"]
        return student_id, device_token.split(".", 2)[1], device_token
    except Exception:
        request(
            base_url,
            "DELETE",
            f"/api/teacher/students/{quote(student_id)}",
            bearer=token,
        )
        raise


def remove_stale_smoke_students(base_url: str, token: str) -> None:
    students = response_data(
        request(base_url, "GET", "/api/teacher/students", bearer=token),
        "stale Day 4-5 student lookup",
        200,
    )
    for student in students:
        if student.get("name") == "Day45" and str(student.get("surname", "")).startswith(
            ("student-a-", "student-b-")
        ):
            request(
                base_url,
                "DELETE",
                f"/api/teacher/students/{quote(student['id'])}",
                bearer=token,
            )


def category_by_id(categories: list[dict], category_id: str) -> dict:
    return next(category for category in categories if category["id"] == category_id)


def pinned_fixture_domain(categories: list[dict], category_id: str) -> str:
    source_url = category_by_id(categories, category_id)["dataset"]["url"]
    req = Request(source_url, headers={"User-Agent": "Vidi-Day45-Smoke"})
    with urlopen(req, timeout=30) as response:
        for raw_line in response:
            candidate = raw_line.decode("utf-8", errors="ignore").strip().lower().rstrip(".")
            if (
                candidate
                and not candidate.startswith(("#", "!"))
                and "." in candidate
                and " " not in candidate
                and len(candidate) < 220
            ):
                return candidate
    raise RuntimeError(f"no fixture domain found for {category_id}")


def query_and_wait_for_log(
    base_url: str,
    token: str,
    device_id: str,
    device_token: str,
    domain: str,
) -> dict:
    require_status(
        f"DoH query for {domain}",
        request(
            base_url,
            "POST",
            "/dns-query",
            body=dns_query(domain),
            content_type="application/dns-message",
            extra_headers={
                "Accept": "application/dns-message",
                "X-Device-ID": device_token,
            },
        ),
        200,
    )
    path = (
        f"/api/teacher/dns-logs?device_id={quote(device_id)}"
        f"&domain={quote(domain)}&limit=10"
    )
    for _ in range(40):
        page = response_data(
            request(base_url, "GET", path, bearer=token),
            "DNS history lookup",
            200,
        )
        for item in page["items"]:
            if item["domain"] == domain:
                return item
        time.sleep(0.25)
    raise RuntimeError(f"DNS log did not appear for {domain}")


def update_category(
    base_url: str,
    token: str,
    category: str,
    mode: str,
    student_id: str | None = None,
) -> None:
    body: dict[str, str] = {"mode": mode}
    if student_id is not None:
        body["student_id"] = student_id
    require_status(
        f"category {category} -> {mode}",
        request(
            base_url,
            "PUT",
            f"/api/teacher/categories/{quote(category)}",
            bearer=token,
            body=body,
        ),
        200,
    )


def wait_for_policy_log(
    base_url: str,
    token: str,
    device_id: str,
    device_token: str,
    suffix: str,
    expected_blocked: bool,
) -> dict:
    for attempt in range(20):
        domain = f"day45-{attempt}-{uuid.uuid4().hex[:8]}.{suffix}"
        log = query_and_wait_for_log(base_url, token, device_id, device_token, domain)
        if log["blocked"] is expected_blocked:
            return log
        time.sleep(0.25)
    raise RuntimeError(
        f"DNS policy did not converge to blocked={expected_blocked} for {suffix}"
    )


def main() -> int:
    parser = argparse.ArgumentParser()
    parser.add_argument("--env-file", type=Path, default=Path("day2.env"))
    parser.add_argument("--base-url", default="http://localhost:8000")
    args = parser.parse_args()

    token = login(args.base_url, args.env_file)
    remove_stale_smoke_students(args.base_url, token)
    student_a: str | None = None
    student_b: str | None = None
    device_a: str | None = None
    device_b: str | None = None
    block_rule_ids: list[str] = []
    original_crypto_mode: str | None = None
    try:
        catalog = response_data(
            request(args.base_url, "GET", "/api/teacher/categories", bearer=token),
            "18-category catalog through Core route",
            200,
        )
        if {entry["id"] for entry in catalog} != CATEGORY_IDS:
            raise RuntimeError("category catalog IDs drifted")
        original_crypto_mode = category_by_id(catalog, "crypto")["global_mode"]
        if any(entry["global_mode"] != "off" for entry in catalog):
            raise RuntimeError("category catalog did not default off")
        if any(
            not entry["dataset"]["revision"]
            or len(entry["dataset"]["sha256"]) != 64
            or entry["dataset"]["domain_count"] <= 0
            for entry in catalog
        ):
            raise RuntimeError("category dataset metadata is incomplete")
        fixture = pinned_fixture_domain(catalog, "crypto")

        student_a, device_a, device_token_a = create_student_and_device(
            args.base_url, token, "student-a"
        )
        student_b, device_b, device_token_b = create_student_and_device(
            args.base_url, token, "student-b"
        )

        update_category(args.base_url, token, "crypto", "on")
        global_a = wait_for_policy_log(
            args.base_url, token, device_a, device_token_a, fixture, True
        )
        if global_a.get("block_reason") != "category" or "crypto" not in global_a.get(
            "block_categories", []
        ):
            raise RuntimeError("category reason did not survive DNS history")
        wait_for_policy_log(args.base_url, token, device_b, device_token_b, fixture, True)

        update_category(args.base_url, token, "crypto", "off", student_a)
        student_catalog = response_data(
            request(
                args.base_url,
                "GET",
                f"/api/teacher/categories?student_id={quote(student_a)}",
                bearer=token,
            ),
            "student category override read",
            200,
        )
        crypto = category_by_id(student_catalog, "crypto")
        if crypto["student_mode"] != "off" or crypto["effective_mode"] != "off":
            raise RuntimeError("student category off override was not effective")
        wait_for_policy_log(args.base_url, token, device_a, device_token_a, fixture, False)
        wait_for_policy_log(args.base_url, token, device_b, device_token_b, fixture, True)

        update_category(args.base_url, token, "crypto", "inherit", student_a)
        wait_for_policy_log(args.base_url, token, device_a, device_token_a, fixture, True)

        allow_suffix = f"allow-{uuid.uuid4().hex[:8]}.{fixture}"
        allow_rule = response_data(
            request(
                args.base_url,
                "POST",
                "/api/teacher/blocks",
                bearer=token,
                body={"domain": allow_suffix, "student_id": student_a, "action": "allow"},
            ),
            "student explicit allow creation",
            201,
        )
        block_rule_ids.append(allow_rule["id"])
        wait_for_policy_log(
            args.base_url, token, device_a, device_token_a, f"deep.{allow_suffix}", False
        )
        wait_for_policy_log(
            args.base_url, token, device_b, device_token_b, f"deep.{allow_suffix}", True
        )
        wait_for_policy_log(
            args.base_url, token, device_a, device_token_a, f"sibling.{fixture}", True
        )

        manual_suffix = f"manual-{uuid.uuid4().hex[:8]}.invalid"
        manual_rule = response_data(
            request(
                args.base_url,
                "POST",
                "/api/teacher/blocks",
                bearer=token,
                body={"domain": manual_suffix, "student_id": student_a, "action": "block"},
            ),
            "student explicit block creation",
            201,
        )
        block_rule_ids.append(manual_rule["id"])
        manual_log = wait_for_policy_log(
            args.base_url, token, device_a, device_token_a, manual_suffix, True
        )
        if manual_log.get("block_reason") != "manual":
            raise RuntimeError("manual block reason did not survive DNS history")

        def create_screen_time_request() -> dict:
            return response_data(
                request(
                    args.base_url,
                    "POST",
                    f"/api/teacher/devices/{quote(device_a)}/screen-time/requests",
                    bearer=token,
                ),
                "concurrent screen-time request",
                202,
            )

        with ThreadPoolExecutor(max_workers=8) as executor:
            results = list(executor.map(lambda _: create_screen_time_request(), range(8)))
        request_ids = {result["request"]["id"] for result in results}
        if len(request_ids) != 1 or any(
            result["delivery"] != "pending_reconciliation" for result in results
        ):
            raise RuntimeError("screen-time request deduplication or delivery state drifted")
        pending_id = next(iter(request_ids))

        heartbeat = response_data(
            request(
                args.base_url,
                "POST",
                "/api/mdm/checkin",
                body={"os_version": "Android 15", "model": "API 35"},
                extra_headers={"X-Device-ID": device_token_a},
            ),
            "heartbeat screen-time reconciliation",
            200,
        )
        pending = heartbeat.get("screen_time_request")
        if pending is None or pending["id"] != pending_id:
            raise RuntimeError("heartbeat omitted the pending screen-time request")

        completion = {
            "status": "completed",
            "request_id": pending_id,
            "captured_at": pending["range_end"],
            "device_timezone": "UTC",
            "apps": [
                {
                    "package_name": "dev.ilgax.day45.fixture",
                    "app_label": "Day 4-5 Fixture",
                    "foreground_ms": 60000,
                }
            ],
        }
        require_status(
            "screen-time completion",
            request(
                args.base_url,
                "POST",
                "/api/mdm/checkin/screen-time",
                body=completion,
                extra_headers={"X-Device-ID": device_token_a},
            ),
            200,
        )
        require_status(
            "idempotent screen-time completion",
            request(
                args.base_url,
                "POST",
                "/api/mdm/checkin/screen-time",
                body=completion,
                extra_headers={"X-Device-ID": device_token_a},
            ),
            200,
        )
        screen_time = response_data(
            request(
                args.base_url,
                "GET",
                f"/api/teacher/devices/{quote(device_a)}/screen-time",
                bearer=token,
            ),
            "authenticated screen-time snapshot read",
            200,
        )
        if (
            screen_time["pending_request"] is not None
            or screen_time["snapshot"]["request_id"] != pending_id
            or len(screen_time["snapshot"]["entries"]) != 1
        ):
            raise RuntimeError("screen-time snapshot persistence drifted")

        print("ok: Day 4-5 gateway and DNS policy smoke")
    finally:
        if student_a is not None:
            update_category(args.base_url, token, "crypto", "inherit", student_a)
        if student_b is not None:
            update_category(args.base_url, token, "crypto", "inherit", student_b)
        if original_crypto_mode is not None:
            update_category(args.base_url, token, "crypto", original_crypto_mode)
        for rule_id in block_rule_ids:
            request(
                args.base_url,
                "DELETE",
                f"/api/teacher/blocks/{quote(rule_id)}",
                bearer=token,
            )
        for student_id in (student_a, student_b):
            if student_id is not None:
                request(
                    args.base_url,
                    "DELETE",
                    f"/api/teacher/students/{quote(student_id)}",
                    bearer=token,
                )

    return 0


if __name__ == "__main__":
    raise SystemExit(main())
