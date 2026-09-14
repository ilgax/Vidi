"""Safe installed identity and bounded release readiness checks; no discovery."""

import argparse
import json
import re
import subprocess
import time
from pathlib import Path

import httpx


def clean_identity(value):
    if (
        not isinstance(value, dict)
        or set(value) != {"release", "commit"}
        or not isinstance(value["release"], str)
        or not re.fullmatch(r"v[0-9]+\.[0-9]+\.[0-9]+", value["release"])
        or not isinstance(value["commit"], str)
        or not re.fullmatch(r"[a-f0-9]{40}", value["commit"])
    ):
        raise ValueError("Invalid Operations identity")
    return dict(value)


def installed():
    # Resolve the loaded module, not the mutable current pointer. A running old
    # process must never report the identity of its replacement.
    try:
        path = Path(__file__).resolve().parents[3] / "operations-release.json"
        if path.stat().st_size > 256:
            return None
        return clean_identity(json.loads(path.read_bytes()))
    except (OSError, ValueError, TypeError):
        return None


IDENTITY = installed()


def health(origin):
    with httpx.Client(timeout=5, trust_env=False, follow_redirects=False) as client:
        response = client.get(origin.rstrip("/") + "/ops/api/health")
        response.raise_for_status()
        return response.json() == {"status": "ok", "production_dependency": False}


def converged(value, expected, host_id, since):
    return (
        value.get("manager") == expected
        and value.get("executor") == expected
        and value.get("host_id") == host_id
        and value.get("role") == "production"
        and value.get("active") is True
        and value.get("online") is True
        and isinstance(value.get("observed_at"), (int, float))
        and since <= value["observed_at"] <= time.time() + 5
        and 0 <= time.time() - value["observed_at"] <= 90
    )


def check_executor(expected, host_id, origin, since):
    config = json.loads(Path("/etc/vidi/operations-executor.json").read_bytes())
    if (
        config["host_id"] != host_id
        or config["origin"].rstrip("/") != origin.rstrip("/")
        or config["role"] != "production"
    ):
        return False
    with httpx.Client(
        base_url=origin,
        headers={"Authorization": "Bearer " + config["token"]},
        timeout=5,
        trust_env=False,
        follow_redirects=False,
    ) as client:
        response = client.get(f"/ops/api/hosts/{host_id}/operations-release")
        response.raise_for_status()
        return converged(response.json(), expected, host_id, since)


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("mode", choices=("manager", "executor"))
    parser.add_argument("--release")
    parser.add_argument("--commit")
    parser.add_argument("--origin", required=True)
    parser.add_argument("--host-id")
    parser.add_argument("--since", type=float, default=0)
    parser.add_argument("--timeout", type=int, default=120)
    args = parser.parse_args()
    expected = (
        clean_identity({"release": args.release, "commit": args.commit})
        if args.release
        else None
    )
    deadline = time.monotonic() + min(max(args.timeout, 1), 180)
    while True:
        try:
            ok = health(args.origin)
            if args.mode == "manager":
                ok = (
                    ok
                    and health("http://127.0.0.1:8010")
                    and (expected is None or IDENTITY == expected)
                )
                pid = subprocess.check_output(
                    [
                        "systemctl",
                        "show",
                        "-p",
                        "MainPID",
                        "--value",
                        "vidi-operations.service",
                    ],
                    text=True,
                ).strip()
                running = Path(f"/proc/{int(pid)}/cwd").resolve(strict=True)
                current = Path(
                    "/opt/vidi-operations/current/services/operations"
                ).resolve(strict=True)
                ok = ok and running == current
            elif expected is not None:
                ok = (
                    ok
                    and IDENTITY == expected
                    and check_executor(expected, args.host_id, args.origin, args.since)
                )
            else:
                # Legacy rollback: prove authenticated transport still accepts the
                # registered identity without requiring the new reporting schema.
                config = json.loads(
                    Path("/etc/vidi/operations-executor.json").read_bytes()
                )
                with httpx.Client(timeout=5, trust_env=False) as client:
                    response = client.get(
                        args.origin.rstrip("/")
                        + f"/ops/api/hosts/{config['host_id']}/operations-release",
                        headers={"Authorization": "Bearer " + config["token"]},
                    )
                    response.raise_for_status()
                    value = response.json()
                    ok = (
                        ok
                        and value.get("online") is True
                        and value.get("observed_at", 0) >= args.since
                    )
            if ok:
                return
        except (
            httpx.HTTPError,
            OSError,
            ValueError,
            KeyError,
            TypeError,
            subprocess.CalledProcessError,
        ):
            pass
        if time.monotonic() >= deadline:
            raise SystemExit("Operations readiness failed")
        time.sleep(2)


if __name__ == "__main__":
    main()
