"""Exercise on-demand screen time against an enrolled Android emulator."""

from __future__ import annotations

import argparse
from pathlib import Path
import subprocess
import sys
import time
from urllib.parse import quote

sys.path.insert(0, str(Path(__file__).resolve().parent))

from day2_gateway_smoke import request  # noqa: E402
from day45_gateway_smoke import login, response_data  # noqa: E402


PACKAGE = "dev.ilgax.vidi"
ACTIVITY = f"{PACKAGE}/com.vidi.android.MainActivity"


def adb(adb_path: str, serial: str, *args: str) -> str:
    result = subprocess.run(
        [adb_path, "-s", serial, *args],
        check=False,
        capture_output=True,
        text=True,
        timeout=30,
    )
    if result.returncode != 0:
        detail = result.stderr.strip() or result.stdout.strip()
        raise RuntimeError(f"adb {' '.join(args)} failed: {detail}")
    return result.stdout.strip()


def list_devices(base_url: str, token: str) -> list[dict]:
    devices = response_data(
        request(base_url, "GET", "/api/teacher/devices", bearer=token),
        "teacher device list",
        200,
    )
    if not isinstance(devices, list):
        raise RuntimeError("teacher device list returned an unexpected payload")
    return devices


def select_emulator(devices: list[dict], requested_id: str | None) -> dict:
    if requested_id:
        matches = [device for device in devices if device.get("id") == requested_id]
    else:
        matches = [
            device
            for device in devices
            if device.get("platform") == "android"
            and not str(device.get("udid", "")).startswith(("DAY2-SMOKE-", "DAY45-SMOKE-"))
            and device.get("last_checkin")
        ]
        matches.sort(key=lambda device: device["last_checkin"], reverse=True)
    if not matches:
        raise RuntimeError("no enrolled Android emulator was found")
    return matches[0]


def read_screen_time(base_url: str, token: str, device_id: str) -> dict:
    return response_data(
        request(
            base_url,
            "GET",
            f"/api/teacher/devices/{quote(device_id)}/screen-time",
            bearer=token,
        ),
        "screen-time read",
        200,
    )


def create_screen_time_request(base_url: str, token: str, device_id: str) -> dict:
    return response_data(
        request(
            base_url,
            "POST",
            f"/api/teacher/devices/{quote(device_id)}/screen-time/requests",
            bearer=token,
        ),
        "screen-time request",
        202,
    )


def restart_vidi(adb_path: str, serial: str) -> None:
    adb(adb_path, serial, "shell", "am", "force-stop", PACKAGE)
    adb(adb_path, serial, "shell", "am", "start", "-n", ACTIVITY)


def wait_for_result(
    base_url: str,
    token: str,
    device_id: str,
    request_id: str,
    expected_status: str,
    timeout_seconds: int = 60,
) -> dict:
    deadline = time.monotonic() + timeout_seconds
    while time.monotonic() < deadline:
        current = read_screen_time(base_url, token, device_id)
        latest = current.get("latest_result")
        if latest and latest.get("request_id") == request_id:
            if latest.get("status") != expected_status:
                raise RuntimeError(
                    f"screen-time request {request_id} ended as {latest.get('status')}"
                )
            return current
        time.sleep(1)
    raise RuntimeError(f"screen-time request {request_id} did not finish within 60 seconds")


def wait_for_usage_health(
    base_url: str,
    token: str,
    device_id: str,
    expected: str,
    timeout_seconds: int = 30,
) -> None:
    deadline = time.monotonic() + timeout_seconds
    while time.monotonic() < deadline:
        device = next(
            (item for item in list_devices(base_url, token) if item.get("id") == device_id),
            None,
        )
        health = (device or {}).get("protection_health") or {}
        if health.get("usage_access") == expected:
            return
        time.sleep(1)
    raise RuntimeError(f"Usage Access health did not become {expected}")


def assert_pending(base_url: str, token: str, device_id: str, request_id: str) -> None:
    current = read_screen_time(base_url, token, device_id)
    pending = current.get("pending_request")
    if not pending or pending.get("id") != request_id:
        raise RuntimeError("offline screen-time request did not remain pending")


def main() -> int:
    parser = argparse.ArgumentParser()
    parser.add_argument("--env-file", type=Path, default=Path("day2.env"))
    parser.add_argument("--base-url", default="http://localhost:8000")
    parser.add_argument("--adb", default="adb")
    parser.add_argument("--serial", default="emulator-5554")
    parser.add_argument("--device-id")
    args = parser.parse_args()

    token = login(args.base_url, args.env_file)
    device = select_emulator(list_devices(args.base_url, token), args.device_id)
    device_id = device["id"]
    package_list = adb(args.adb, args.serial, "shell", "pm", "list", "packages", PACKAGE)
    if f"package:{PACKAGE}" not in package_list:
        raise RuntimeError(f"{PACKAGE} is not installed on {args.serial}")

    print(f"emulator: {device.get('name') or device.get('model') or device_id}")
    try:
        adb(args.adb, args.serial, "shell", "appops", "set", PACKAGE, "GET_USAGE_STATS", "ignore")
        restart_vidi(args.adb, args.serial)
        wait_for_usage_health(args.base_url, token, device_id, "denied")
        denied = create_screen_time_request(args.base_url, token, device_id)
        denied_id = denied["request"]["id"]
        restart_vidi(args.adb, args.serial)
        denied_result = wait_for_result(
            args.base_url, token, device_id, denied_id, "permission_denied"
        )
        latest_denied = denied_result["latest_result"]
        if latest_denied.get("failure_code") != "permission_denied":
            raise RuntimeError("denied Usage Access returned the wrong failure code")
        print("ok: Usage Access denial reported")

        adb(args.adb, args.serial, "shell", "appops", "set", PACKAGE, "GET_USAGE_STATS", "allow")
        adb(
            args.adb,
            args.serial,
            "shell",
            "am",
            "start",
            "-a",
            "android.intent.action.VIEW",
            "-d",
            "https://example.org",
            "com.android.chrome",
        )
        time.sleep(3)
        restart_vidi(args.adb, args.serial)
        wait_for_usage_health(args.base_url, token, device_id, "allowed")
        allowed = create_screen_time_request(args.base_url, token, device_id)
        allowed_id = allowed["request"]["id"]
        restart_vidi(args.adb, args.serial)
        allowed_result = wait_for_result(
            args.base_url, token, device_id, allowed_id, "completed"
        )
        snapshot = allowed_result.get("snapshot")
        if not snapshot or snapshot.get("request_id") != allowed_id:
            raise RuntimeError("completed request did not produce the latest snapshot")
        if not snapshot.get("entries") or snapshot.get("total_foreground_ms", 0) <= 0:
            raise RuntimeError("emulator returned an empty screen-time snapshot")
        print(f"ok: on-demand snapshot contains {len(snapshot['entries'])} apps")

        adb(
            args.adb,
            args.serial,
            "shell",
            "cmd",
            "connectivity",
            "set-package-networking-enabled",
            "false",
            PACKAGE,
        )
        adb(
            args.adb,
            args.serial,
            "shell",
            "cmd",
            "connectivity",
            "set-chain3-enabled",
            "true",
        )
        offline = create_screen_time_request(args.base_url, token, device_id)
        offline_id = offline["request"]["id"]
        restart_vidi(args.adb, args.serial)
        time.sleep(2)
        assert_pending(args.base_url, token, device_id, offline_id)
        print("ok: request remains pending while Vidi networking is disabled")

        adb(
            args.adb,
            args.serial,
            "shell",
            "cmd",
            "connectivity",
            "set-package-networking-enabled",
            "true",
            PACKAGE,
        )
        adb(
            args.adb,
            args.serial,
            "shell",
            "cmd",
            "connectivity",
            "set-chain3-enabled",
            "false",
        )
        restart_vidi(args.adb, args.serial)
        offline_result = wait_for_result(
            args.base_url, token, device_id, offline_id, "completed"
        )
        offline_snapshot = offline_result.get("snapshot")
        if not offline_snapshot or offline_snapshot.get("request_id") != offline_id:
            raise RuntimeError("reconnected device did not replace the latest snapshot")
        time.sleep(2)
        unchanged = read_screen_time(args.base_url, token, device_id).get("snapshot")
        if not unchanged or unchanged.get("request_id") != offline_id:
            raise RuntimeError("snapshot changed without another teacher request")
        print("ok: offline heartbeat reconciliation and pull-only behavior")
    finally:
        adb(args.adb, args.serial, "shell", "appops", "set", PACKAGE, "GET_USAGE_STATS", "allow")
        adb(
            args.adb,
            args.serial,
            "shell",
            "cmd",
            "connectivity",
            "set-package-networking-enabled",
            "true",
            PACKAGE,
        )
        adb(
            args.adb,
            args.serial,
            "shell",
            "cmd",
            "connectivity",
            "set-chain3-enabled",
            "false",
        )
        restart_vidi(args.adb, args.serial)

    return 0


if __name__ == "__main__":
    raise SystemExit(main())
