"""Shared admission rules. Both the service and host enforce this allowlist."""

import hashlib
import json
import re
from dataclasses import asdict, dataclass
from typing import Any

RESULT_LIMIT = 131072

# The normal production service set. Relay runs in its own Compose project but is
# a first-class production service: health, resources, logs, configuration and
# maintenance evidence all treat it like every other service.
SERVICES = ("admin", "core", "dns", "mdm", "proxy", "postgres", "relay")
# Receipts written before Relay became first-class cannot be resumed with a
# fabricated Relay identity; they require an explicit recovery review.
LEGACY_SERVICES = tuple(name for name in SERVICES if name != "relay")
# Services that accept application log reads through Compose. PostgreSQL and every
# other service are routed by the executor to the project that owns them.
ALL_LOG_SERVICES = ("admin", "core", "dns", "mdm", "proxy", "relay")
HOST_ROLES = ("production", "verifier")
TIMERS = (
    "vidi-backup.timer",
    "vidi-backup-request.timer",
    "vidi-backup-watchdog.timer",
    "vidi-backup-verify.timer",
)
TAG = re.compile(r"v[0-9]+\.[0-9]+\.[0-9]+\Z")
SNAPSHOT_KEY = re.compile(
    r"(?:rolling|monthly)/[0-9]{4}/[0-9]{2}/vidi-[A-Za-z0-9_.-]+-sha256_[a-f0-9]{64}\.tar\.age\Z"
)


@dataclass(frozen=True)
class Capability:
    title: str
    roles: tuple[str, ...]
    disruptive: bool = False
    timeout: int = 60
    description: str = ""


CAPABILITIES = {
    "diagnostics": Capability("Refresh diagnostics", HOST_ROLES),
    "operations_configuration": Capability("Inspect Operations inputs", HOST_ROLES),
    "logs": Capability("Read service logs", HOST_ROLES),
    "search_logs": Capability("Search service logs", HOST_ROLES),
    "database": Capability("Database capacity", ("production",)),
    "database_policies": Capability("Inspect database policies", ("production",)),
    "pool_budget": Capability(
        "Review database connection budget", ("production",), timeout=180
    ),
    "apply_pool_budget": Capability(
        "Apply reviewed connection budget",
        ("production",),
        True,
        2700,
        "Applies the six reviewed connection limits through the current release's capacity, backup and deployment checks, then verifies running container settings. Application services are interrupted during deployment.",
    ),
    "repair_database_policy": Capability(
        "Restore a DNS log policy",
        ("production",),
        True,
        60,
        "Restores the reviewed DNS log policy: compression after 7 days or retention for 30 days. The background job may compress or delete eligible old chunks after scheduling resumes. Job success is verified separately.",
    ),
    "host_maintenance": Capability("Inspect host maintenance", ("production",)),
    "restart_database": Capability(
        "Back up and restart database",
        ("production",),
        True,
        5400,
        "Verifies a fresh backup, stops application services and PostgreSQL, starts the same database container and restores the current release through deployment and independent public health checks.",
    ),
    "security_updates": Capability(
        "Inspect security updates", ("production",), timeout=90
    ),
    "refresh_security_updates": Capability(
        "Refresh security package indexes",
        ("production",),
        timeout=900,
        description="Refreshes Ubuntu package indexes and inspects available security updates. It does not install packages or restart services.",
    ),
    "reboot_host": Capability(
        "Back up and reboot host",
        ("production",),
        True,
        5400,
        "Creates and verifies a fresh backup, stops application writers, reboots Ubuntu 24.04, and restores services through deployment checks.",
    ),
    "resume_host_maintenance": Capability(
        "Recover interrupted host maintenance",
        ("production",),
        True,
        3000,
        "Uses the saved maintenance receipt to restore the current release. It does not request another reboot.",
    ),
    "apply_security_updates": Capability(
        "Install reviewed security updates and reboot",
        ("production",),
        True,
        7200,
        "Retains the reviewed Ubuntu security packages, verifies a fresh backup, stops application services, installs the exact updates and reboots through ordered recovery and independent checks.",
    ),
    "cancel_database_query": Capability(
        "Cancel blocking database query",
        ("production",),
        True,
        30,
        "Cancels the selected query after rechecking its session and blocking state. Inspect again to confirm recovery.",
    ),
    "terminate_database_session": Capability(
        "Terminate blocking database session",
        ("production",),
        True,
        30,
        "Disconnects one blocking application session and rolls back its uncommitted work. Inspect again to confirm recovery.",
    ),
    "backup": Capability("Create backup", ("production",), timeout=3700),
    "backup_inventory": Capability(
        "List backup snapshots", ("production",), timeout=120
    ),
    "verify_backup": Capability(
        "Verify backup in isolation", ("verifier",), timeout=7200
    ),
    "reconcile": Capability(
        "Reconcile current release",
        ("production",),
        True,
        2400,
        "Uses the deployed release bundle and ordered deployment gates.",
    ),
    "reload_proxy": Capability("Validate and reload proxy", ("production",), True),
    "repair_timer": Capability(
        "Restore backup schedule",
        HOST_ROLES,
        True,
        180,
        "Restores the shipped timer and service definitions, enables the schedule and verifies activation. A missed backup or verification may start immediately; job success is checked separately.",
    ),
    "configuration": Capability("Inspect configuration", ("production",), timeout=120),
    "apply_configuration": Capability(
        "Apply validated configuration", ("production",), True, 2400
    ),
    "restore_configuration": Capability(
        "Restore previous configuration", ("production",), True, 2400
    ),
}


def canonical(value: Any) -> str:
    return json.dumps(value, sort_keys=True, separators=(",", ":"), allow_nan=False)


def digest(value: Any) -> str:
    return hashlib.sha256(canonical(value).encode()).hexdigest()


def catalog(role: str) -> list[dict]:
    return [
        dict(action=action, **asdict(capability))
        for action, capability in CAPABILITIES.items()
        if role in capability.roles
    ]


def validate(action: str, arguments: dict, role: str) -> dict:
    if action not in CAPABILITIES or role not in CAPABILITIES[action].roles:
        raise ValueError("Action is not available for this host")
    if not isinstance(arguments, dict):
        raise TypeError("Arguments must be an object")
    allowed = {
        "logs": {"service", "lines"},
        "search_logs": {
            "service",
            "since",
            "until",
            "severity",
            "request_id",
            "device_id",
            "message_id",
            "command_uuid",
            "text",
        },
        "repair_timer": {"timer", "timer_revision"},
        "apply_configuration": {"changes"},
        "cancel_database_query": {"inspection_id", "target"},
        "terminate_database_session": {"inspection_id", "target"},
        "repair_database_policy": {"inspection_id", "policy"},
        "pool_budget": {"changes"},
        "apply_pool_budget": {"inspection_id"},
        "reboot_host": {"maintenance_id", "window"},
        "restart_database": {"maintenance_id", "window"},
        "apply_security_updates": {"maintenance_id", "package_fingerprint", "window"},
        "resume_host_maintenance": {"maintenance_id"},
    }.get(action, set())
    if set(arguments) - allowed:
        raise ValueError("Unknown action arguments")
    result = dict(arguments)
    if action in {"pool_budget", "apply_pool_budget"}:
        from .pool_budget import validate_arguments

        return validate_arguments(result, apply=action == "apply_pool_budget")
    if action == "repair_database_policy":
        from .database_policies import validate_arguments

        return validate_arguments(result)
    if action == "search_logs":
        from .log_capture import validate_query

        return validate_query(result, role)
    if action in {
        "reboot_host",
        "apply_security_updates",
        "resume_host_maintenance",
        "restart_database",
    }:
        from .maintenance import validate_arguments

        return validate_arguments(
            result,
            updates=action == "apply_security_updates",
            allow_window=action != "resume_host_maintenance",
        )
    if action in {"cancel_database_query", "terminate_database_session"}:
        from .database import validate_target

        return validate_target(result)
    if action == "logs":
        if result.get("service") not in SERVICES + TIMERS:
            raise ValueError("Choose a supported service")
        count = result.setdefault("lines", 100)
        if type(count) is not int or not 1 <= count <= 500:
            raise ValueError("Log limit must be between 1 and 500")
        if role != "production" and result["service"] not in TIMERS:
            raise ValueError("Service is not available on this host")
    if action == "repair_timer":
        permitted = {
            "production": TIMERS[:3],
            "verifier": TIMERS[3:4],
        }
        if result.get("timer") not in permitted[role]:
            raise ValueError("Timer is not available on this host")
        if not isinstance(result.get("timer_revision"), str) or not re.fullmatch(
            r"[a-f0-9]{64}", result["timer_revision"]
        ):
            raise ValueError("Refresh diagnostics and review the timer configuration")
    if action == "apply_configuration":
        from .configuration import validate_changes
        from .pool_budget import KEYS

        result["changes"] = validate_changes(result.get("changes"))
        if set(result["changes"]) & KEYS:
            raise ValueError(
                "Use the reviewed pool-budget procedure for connection limits"
            )
    return result


def redact(value: str) -> str:
    """Fail closed on credential-bearing lines; never store arbitrary raw output."""
    # Strip the complete path suffix, including malformed credentials and GET wire data.
    value = re.sub(
        r"/dns-query/[^\s\"\'<>]*", "/dns-query/[REDACTED]", value, flags=re.IGNORECASE
    )
    output = []
    in_pem = False
    for line in value[:262144].splitlines()[:500]:
        if "-----BEGIN" in line:
            in_pem = True
        if in_pem:
            if "-----END" in line:
                in_pem = False
            output.append("[redacted key material]")
            continue
        if re.search(
            r"(?i)password|passwd|secret|authorization|credential|private.?key|"
            r"bearer\s|-----BEGIN|token[\s\"':=]|identity_p12|DATABASE_URL|"
            r"postgres(?:ql)?://|https?://[^\s/]+@",
            line,
        ):
            output.append("[redacted credential-bearing line]")
        else:
            line = re.sub(
                r"(?<![A-Za-z0-9])[A-Za-z0-9+/=_-]{48,}(?![A-Za-z0-9])",
                lambda match: (
                    match[0]
                    if re.fullmatch(
                        r"(?:command_uuid|enrollment_token_id)=[0-9a-fA-F]{8}(?:-[0-9a-fA-F]{4}){3}-[0-9a-fA-F]{12}",
                        match[0],
                    )
                    else "[redacted opaque value]"
                ),
                line,
            )
            # Request paths can contain enrollment credentials. Retain route family only.
            line = re.sub(
                r"(/(?:api/)?(?:mdm/profile|enroll|fix-issue)/)[^\s?\"]+",
                r"\1[redacted]",
                line,
            )
            line = re.sub(r"(https?://[^\s?]+)\?[^\s]+", r"\1?[redacted]", line)
            output.append(line[:1500])
    return "\n".join(output)[:65536]


def sanitize(value, depth=0):
    """Bound and redact nested executor results before persistence or export."""
    if depth > 12:
        raise ValueError("Result nesting is too deep")
    if isinstance(value, dict):
        if len(value) > 100:
            raise ValueError("Result has too many fields")
        return {
            str(key)[:128]: (
                "[redacted]"
                if re.search(
                    r"(?i)password|secret|private_key|credential|authorization|^token$",
                    str(key),
                )
                and not isinstance(item, bool)
                else sanitize(item, depth + 1)
            )
            for key, item in value.items()
        }
    if isinstance(value, list):
        if len(value) > 500:
            raise ValueError("Result has too many records")
        return [sanitize(item, depth + 1) for item in value]
    if isinstance(value, str):
        if SNAPSHOT_KEY.fullmatch(value):
            return value
        # Uppercase configuration names and hex revisions are public metadata.
        if re.fullmatch(r"[A-Z][A-Z0-9_]{0,99}|[a-f0-9]{64}", value):
            return value
        return redact(value)
    if value is None or type(value) in {int, float, bool}:
        canonical(value)  # Reject NaN and Infinity.
        return value
    raise ValueError("Unsupported result value")
