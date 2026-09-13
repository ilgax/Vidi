"""Bounded, nonsecret host evidence for the main developer alert feed.

The authenticated management response carries only fixed signal names, statuses,
timestamps and ratios. Resource timestamps never become heartbeat timestamps.
"""

import json
import math
import os
import stat
import tempfile
import threading
import time
import uuid
from pathlib import Path

from .contracts import SERVICES, TIMERS, canonical

MAX_REPORT_BYTES = 262144
STATUSES = {"healthy", "failure", "unavailable"}
CAPACITY = {"disk", "inodes", "memory", "swap", "cpu"}
_publish_lock = threading.Lock()


def timestamp(value):
    return (
        float(value)
        if type(value) in (int, float) and 0 < value < 1e10 and math.isfinite(value)
        else None
    )


def host_checks(host, now):
    observation = host["observation"]
    observed = timestamp(observation.get("observed_at"))
    seen = timestamp(host["last_seen"])
    fresh = observed is not None and 0 <= now - observed <= 120
    checks = []

    def add(kind, key, status, at, percent=None):
        checks.append(
            {
                "kind": kind,
                "key": key,
                "status": status,
                "observed_at": at,
                "percent": percent,
            }
        )

    for key, at, deadline in (("heartbeat", seen, 90), ("observations", observed, 120)):
        status = (
            "unavailable"
            if at is None or at > now
            else "failure"
            if now - at > deadline
            else "healthy"
        )
        # The manager positively observes liveness/absence at its own current time.
        # This is not a fresh resource sample, nor evidence of a host outage.
        add("worker", key, status, now)

    disk, inodes, memory = (
        observation.get("disk") or {},
        observation.get("inodes") or {},
        observation.get("memory") or {},
    )
    cpu = observation.get("cpu") or {}
    ratios = {
        "disk": (disk.get("total"), disk.get("free")),
        "inodes": (inodes.get("total"), inodes.get("free")),
        "memory": (memory.get("MemTotal"), memory.get("MemAvailable")),
        "swap": (memory.get("SwapTotal"), memory.get("SwapFree")),
    }
    for key, (total, free) in ratios.items():
        percent = None
        if (
            fresh
            and type(total) is int
            and type(free) is int
            and total > 0
            and 0 <= free <= total
        ):
            percent = 100.0 * (total - free) / total
        # No configured swap is a known, applicable absence of swap pressure.
        if fresh and key == "swap" and total == 0 and free == 0:
            percent = 0.0
        threshold = 80 if key == "swap" else 90
        status = (
            "unavailable"
            if percent is None
            else "failure"
            if percent >= threshold
            else "healthy"
        )
        add("capacity", key, status, observed, percent)
    percent = cpu.get("busy_percent") if fresh else None
    if (
        type(percent) not in (float, int)
        or not math.isfinite(percent)
        or not 0 <= percent <= 100
    ):
        percent = None
    add(
        "capacity",
        "cpu",
        "unavailable" if percent is None else "failure" if percent >= 90 else "healthy",
        observed,
        percent,
    )

    if host["role"] == "production":
        services = {item["Service"]: item for item in observation.get("services", [])}
        for name in SERVICES:
            service = services.get(name) or {}
            status = "unavailable"
            if fresh and observation.get("service_probe") == "ok":
                if (
                    service.get("State") in {"exited", "dead", "restarting", "paused"}
                    or service.get("Health") == "unhealthy"
                ):
                    status = "failure"
                elif (
                    service.get("State") == "running"
                    and service.get("Health") == "healthy"
                ):
                    status = "healthy"
            add("service", name, status, observed)

    timers = {item["name"]: item for item in observation.get("timers", [])}
    for name in TIMERS:
        if (name == "vidi-backup-verify.timer") != (host["role"] == "verifier"):
            continue
        timer = timers.get(name) or {}
        status = "unavailable"
        if fresh and timer.get("available") is True:
            if timer.get("service_state") == "failed" or timer.get("ready") is False:
                status = "failure"
            elif timer.get("ready") is True and timer.get("service_state") in {
                "active",
                "inactive",
            }:
                status = "healthy"
        add("timer", name, status, observed)
    return checks


def project_health(store):
    now = store.clock()
    hosts = []
    for host in store.hosts():
        if host["active"]:
            hosts.append(
                {
                    "id": host["id"],
                    "role": host["role"],
                    "checks": host_checks(host, now),
                }
            )
    return validate_projection({"format": 1, "generated_at": now, "hosts": hosts})


def validate_projection(report):
    """Recheck the positive schema before writing a world-readable local report."""
    if not isinstance(report, dict) or set(report) != {
        "format",
        "generated_at",
        "hosts",
    }:
        raise ValueError("Invalid health projection")
    if (
        type(report["format"]) is not int
        or report["format"] != 1
        or timestamp(report["generated_at"]) is None
    ):
        raise ValueError("Invalid health projection version or time")
    hosts = report["hosts"]
    if not isinstance(hosts, list) or len(hosts) > 64:
        raise ValueError("Invalid health projection hosts")
    identities = set()
    for host in hosts:
        if not isinstance(host, dict) or set(host) != {"id", "role", "checks"}:
            raise ValueError("Invalid projected host")
        if (
            not isinstance(host["id"], str)
            or str(uuid.UUID(host["id"])) != host["id"]
            or uuid.UUID(host["id"]).int == 0
            or host["id"] in identities
            or host["role"] not in {"production", "verifier"}
        ):
            raise ValueError("Invalid projected host identity")
        identities.add(host["id"])
        expected = {("capacity", key) for key in CAPACITY} | {
            ("worker", key) for key in ("heartbeat", "observations")
        }
        if host["role"] == "production":
            expected |= {("service", key) for key in SERVICES}
        expected |= {
            ("timer", key)
            for key in TIMERS
            if (key == "vidi-backup-verify.timer") == (host["role"] == "verifier")
        }
        checks = host["checks"]
        if not isinstance(checks, list) or len(checks) != len(expected):
            raise ValueError("Incomplete projected host signals")
        found = set()
        for check in checks:
            if not isinstance(check, dict) or set(check) != {
                "kind",
                "key",
                "status",
                "observed_at",
                "percent",
            }:
                raise ValueError("Invalid projected signal")
            key = (check["kind"], check["key"])
            if key not in expected or key in found or check["status"] not in STATUSES:
                raise ValueError("Invalid projected signal identity")
            found.add(key)
            if (
                check["observed_at"] is not None
                and timestamp(check["observed_at"]) is None
            ):
                raise ValueError("Invalid projected signal time")
            percent = check["percent"]
            if percent is not None and (
                check["kind"] != "capacity"
                or type(percent) not in (int, float)
                or not 0 <= percent <= 100
                or not math.isfinite(percent)
            ):
                raise ValueError("Invalid projected capacity")
    if len(canonical(report).encode()) > MAX_REPORT_BYTES:
        raise ValueError("Health projection exceeds its limit")
    return report


def publish_projection(root: Path, report):
    encoded = canonical(validate_projection(report)).encode()
    directory = root / ".operations-health"
    directory.mkdir(mode=0o755, exist_ok=True)
    metadata = directory.lstat()
    if (
        not stat.S_ISDIR(metadata.st_mode)
        or metadata.st_mode & 0o022
        or (hasattr(os, "getuid") and metadata.st_uid != os.getuid())
    ):
        raise ValueError("Health projection directory is not protected")
    # The executor intentionally runs with UMask=0077. Only this sanitized
    # projection directory is traversable by Core's unprivileged container user.
    directory.chmod(0o755)
    target = directory / "current.json"
    # The executor owns a process-wide instance lock. Serialize its normal and
    # long-operation heartbeat threads through the read/replace sequence too.
    with _publish_lock:
        if target.exists() or target.is_symlink():
            metadata = target.lstat()
            if (
                not stat.S_ISREG(metadata.st_mode)
                or metadata.st_size > MAX_REPORT_BYTES
            ):
                raise ValueError("Invalid retained health projection")
            previous = json.loads(target.read_text())
            previous_time = validate_projection(previous)["generated_at"]
            # A manager clock error must not pin a future-dated file forever
            # after the clock is corrected. Core rejects future evidence itself.
            if (
                previous_time <= time.time() + 30
                and previous_time >= report["generated_at"]
            ):
                return
        descriptor, name = tempfile.mkstemp(prefix=".health-", dir=directory)
        try:
            with os.fdopen(descriptor, "wb") as handle:
                handle.write(encoded)
                handle.flush()
                os.fsync(handle.fileno())
            os.chmod(name, 0o644)
            os.replace(name, target)
            if os.name == "posix":
                descriptor = os.open(directory, os.O_RDONLY | os.O_DIRECTORY)
                try:
                    os.fsync(descriptor)
                finally:
                    os.close(descriptor)
        finally:
            Path(name).unlink(missing_ok=True)
