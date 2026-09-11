"""Shared admission rules. Both the service and host enforce this allowlist."""

import hashlib
import json
import re
from dataclasses import asdict, dataclass
from typing import Any

SERVICES = ("admin", "core", "dns", "mdm", "proxy", "postgres")
TIMERS = (
    "vidi-backup.timer",
    "vidi-backup-request.timer",
    "vidi-backup-watchdog.timer",
    "vidi-backup-verify.timer",
    "vidi-runner-maintenance.timer",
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
    "diagnostics": Capability(
        "Refresh diagnostics", ("production", "runner", "verifier")
    ),
    "logs": Capability("Read service logs", ("production", "runner", "verifier")),
    "database": Capability("Database capacity", ("production",)),
    "backup": Capability("Create backup", ("production",), timeout=3700),
    "backup_inventory": Capability(
        "List backup snapshots", ("production",), timeout=120
    ),
    "verify_backup": Capability(
        "Verify backup in isolation", ("verifier",), timeout=7200
    ),
    "sync_certificates": Capability(
        "Synchronize TLS certificates", ("production",), True, 300
    ),
    "renew_certificates": Capability(
        "Renew TLS certificates", ("production",), True, 900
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
        "Enable maintenance timer", ("production", "runner", "verifier"), True
    ),
    "runner_maintenance": Capability(
        "Run guarded runner maintenance", ("runner",), True, 7200
    ),
    "configuration": Capability("Inspect configuration", ("production",)),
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
        "repair_timer": {"timer"},
        "apply_configuration": {"changes"},
    }.get(action, set())
    if set(arguments) - allowed:
        raise ValueError("Unknown action arguments")
    result = dict(arguments)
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
            "runner": TIMERS[4:],
        }
        if result.get("timer") not in permitted[role]:
            raise ValueError("Timer is not available on this host")
    if action == "apply_configuration":
        from .configuration import validate_changes

        result["changes"] = validate_changes(result.get("changes"))
    return result


def redact(value: str) -> str:
    """Fail closed on credential-bearing lines; never store arbitrary raw output."""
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
                "[redacted opaque value]",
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
