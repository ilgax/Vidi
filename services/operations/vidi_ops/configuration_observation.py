"""Bounded, positive projection of file and Docker environment metadata.

Never run `env`, `compose config` or unfiltered `docker inspect` for display.
Neither environment values nor mounts prove application/provider validity.
"""

import ipaddress
import json
import math
import re
import time
from urllib.parse import urlsplit
from zoneinfo import ZoneInfo

from .configuration_catalog import ASSETS, CATALOG

HIDDEN = {"secret", "path", "presence", "build_input"}
CONTAINERS = (
    "admin",
    "core",
    "dns",
    "mdm",
    "postgres",
    "proxy",
    "relay",
    "backup",
    "mdm-init",
    "cert-init",
)


def public_value(kind, value):
    """Reject malformed public fields before any result, log or export is made."""
    if not isinstance(value, str) or not value or len(value) > 256:
        return None
    if any(ord(char) < 32 for char in value) or "$" in value:
        return None
    valid = False
    try:
        if kind == "integer":
            valid = bool(re.fullmatch(r"[0-9]{1,9}", value))
        elif kind == "decimal":
            valid = bool(
                re.fullmatch(r"[0-9]{1,9}(?:\.[0-9]{1,9})?", value)
            ) and math.isfinite(float(value))
        elif kind == "boolean":
            valid = value in {"true", "false", "1", "0"}
        elif kind == "country":
            valid = bool(re.fullmatch(r"[A-Z]{2}", value))
        elif kind == "timezone":
            ZoneInfo(value)
            valid = True
        elif kind == "algorithm":
            valid = value in {"HS256", "HS384", "HS512"}
        elif kind == "label":
            valid = (
                value == value.strip()
                and len(value) <= 80
                and value[0].isalnum()
                and all(char.isalnum() or char in " ._-" for char in value)
            )
        elif kind == "identifier":
            valid = bool(re.fullmatch(r"[A-Za-z0-9][A-Za-z0-9_. -]{0,127}", value))
        elif kind == "fingerprint":
            valid = bool(re.fullmatch(r"(?:[A-Fa-f0-9]{64}|[A-Fa-f0-9]{2}(?::[A-Fa-f0-9]{2}){31})", value))
        elif kind == "hostname":
            valid = valid_hostname(value)
        elif kind == "authority":
            parts = urlsplit("http://" + value)
            valid = not (
                parts.username
                or parts.password
                or parts.path
                or parts.query
                or parts.fragment
            ) and (valid_hostname(parts.hostname or "") or value.startswith(":"))
            valid = valid and (parts.port is None or 1 <= parts.port <= 65535)
        elif kind in {"url", "origin", "origins"}:
            parts_list = value.split(",") if kind == "origins" else [value]
            valid = len(parts_list) <= 10 and all(
                valid_url(part.strip(), kind == "url") for part in parts_list
            )
        elif kind == "cidrs":
            networks = value.split(",")
            valid = len(networks) <= 20 and all(
                ipaddress.ip_network(part.strip(), strict=False) for part in networks
            )
    except (ValueError, KeyError):
        return None
    return value if valid else None


def valid_hostname(value):
    return bool(
        re.fullmatch(r"[A-Za-z0-9](?:[A-Za-z0-9.-]{0,251}[A-Za-z0-9])?", value)
    ) and all(0 < len(label) <= 63 for label in value.split("."))


def valid_url(value, allow_path):
    parts = urlsplit(value)
    return (
        parts.scheme in {"http", "https"}
        and valid_hostname(parts.hostname or "")
        and not (parts.username or parts.password or parts.query or parts.fragment)
        and (parts.port is None or 1 <= parts.port <= 65535)
        and (allow_path or parts.path in {"", "/"})
        and not re.search(r"[\s\\%]", value)
    )


def read_file(text):
    """Recognize simple dotenv values; never guess interpolation or multiline text."""
    values, duplicates = {}, set()
    quote = None
    for line_number, line in enumerate(text.splitlines()):
        if quote:
            if re.search(r"(?<!\\)" + quote + r"\s*(?:#.*)?$", line):
                quote = None
            continue
        match = re.fullmatch(
            r"\s*(?:export\s+)?([A-Z][A-Z0-9_]{0,99})\s*=\s*(.*)", line
        )
        if not match:
            continue
        key, raw = match.groups()
        if key in values:
            duplicates.add(key)
        status, value = "set", raw.strip()
        if value.startswith(("'", '"')):
            matched = re.fullmatch(r"(['\"])(.*?)\1\s*(?:#.*)?", value)
            if matched:
                value = matched[2]
            else:
                quote = value[0]
                status, value = "unresolved", None
        else:
            value = re.split(r"\s+#", value, maxsplit=1)[0].strip()
        if value is not None and ("$" in value or "\\" in value):
            status, value = "unresolved", None
        values[key] = {"status": status if value != "" else "empty", "raw": value, "line": line_number}
    for key in duplicates:
        values[key] = {"status": "duplicate", "raw": None}
    return values


def file_value(spec, entry):
    if entry is None:
        return {"status": "absent"}
    if entry["status"] != "set":
        return {"status": entry["status"]}
    if spec.kind in HIDDEN:
        return {"status": "present"}
    value = public_value(spec.kind, entry["raw"])
    return (
        {"status": "set", "value": value}
        if value is not None
        else {"status": "invalid"}
    )


def inspect_template(service):
    # Names and destinations are compile-time constants. Docker performs the secret
    # presence projection; private values never leave the Docker inspection process.
    keys = [
        key
        for key, spec in CATALOG.items()
        if service in spec.owners and spec.workflow != "build"
    ]
    parts = [
        '{"kind":"state","running":{{json .State.Running}}}{{println}}',
        '{{if .State.Running}}{{range .Config.Env}}{{$parts := split . "="}}{{$key := index $parts 0}}',
    ]
    for key in keys:
        parts.append('{{if eq $key "' + key + '"}}')
        if CATALOG[key].kind in HIDDEN:
            parts.append(
                '{"kind":"presence","key":"'
                + key
                + '","configured":{{gt (len .) '
                + str(len(key) + 1)
                + "}}}"
            )
        else:
            parts.append('{"kind":"value","entry":{{json .}}}')
        parts.append("{{println}}{{end}}")
    parts.append("{{end}}{{range .Mounts}}")
    destinations = sorted(
        {
            destinations[service]
            for _, _, destinations in ASSETS.values()
            if service in destinations
        }
    )
    for destination in destinations:
        parts.append(
            '{{if eq .Destination "'
            + destination
            + '"}}{"kind":"mount","target":"'
            + destination
            + '","writable":{{json .RW}},"type":{{json .Type}}}{{println}}{{end}}'
        )
    parts.append("{{end}}{{end}}")
    return "".join(parts)


def parse_inspection(service, output):
    if len(output) > 32768 or len(output.splitlines()) > 180:
        raise ValueError("Configuration inspection is oversized")
    records = [json.loads(line) for line in output.splitlines() if line.strip()]
    if (
        not records
        or records[0].get("kind") != "state"
        or type(records[0].get("running")) is not bool
    ):
        raise ValueError("Invalid configuration inspection")
    if not records[0]["running"]:
        if len(records) != 1:
            raise ValueError("Unexpected stopped container values")
        return {"status": "stopped", "values": {}, "mounts": {}}
    values, mounts = {}, {}
    for row in records[1:]:
        if row.get("kind") == "mount":
            target = row.get("target")
            if (
                target not in {paths.get(service) for _, _, paths in ASSETS.values()}
                or target in mounts
                or row.get("type") not in {"bind", "volume", "tmpfs"}
                or type(row.get("writable")) is not bool
            ):
                raise ValueError("Invalid mount projection")
            mounts[target] = {
                "status": "mounted",
                "writable": row["writable"],
                "type": row["type"],
            }
            continue
        if row.get("kind") == "value":
            key, separator, value = row["entry"].partition("=")
            if not separator or key not in CATALOG or CATALOG[key].kind in HIDDEN:
                raise ValueError("Unexpected value projection")
            checked = public_value(CATALOG[key].kind, value)
            projected = (
                {"status": "set", "value": checked}
                if checked is not None
                else {"status": "empty" if not value else "invalid"}
            )
        elif row.get("kind") == "presence":
            key = row.get("key")
            if (
                key not in CATALOG
                or CATALOG[key].kind not in HIDDEN
                or type(row.get("configured")) is not bool
            ):
                raise ValueError("Unexpected presence projection")
            projected = {"status": "present" if row["configured"] else "empty"}
        else:
            raise ValueError("Invalid inspection record")
        if service not in CATALOG[key].owners or key in values:
            raise ValueError("Ambiguous configuration inspection")
        values[key] = projected
    return {"status": "running", "values": values, "mounts": mounts}


def observe_containers(runner, compose_service):
    """observe_containers routes each service to the Compose project that owns it."""
    observed = {}
    for service in CONTAINERS:
        try:
            code, output = runner.run(
                compose_service(service, "ps", "--all", "--quiet", service), timeout=5
            )
            ids = output.split()
            if code != 0:
                raise ValueError("Container lookup unavailable")
            if not ids:
                observed[service] = {"status": "absent"}
                continue
            if len(ids) != 1 or not re.fullmatch(r"[a-f0-9]{12,64}", ids[0]):
                raise ValueError("Container identity is ambiguous")
            code, output = runner.run(
                [
                    "docker",
                    "inspect",
                    "--type",
                    "container",
                    "--format",
                    inspect_template(service),
                    ids[0],
                ],
                timeout=5,
            )
            if code != 0:
                raise ValueError("Container inspection unavailable")
            observed[service] = parse_inspection(service, output)
        except (OSError, ValueError, KeyError, TypeError, AttributeError):
            observed[service] = {"status": "unavailable"}
    return observed


def catalog_inventory(text, editable, observed=None):
    entries = read_file(text)
    observed = observed or {}
    rows = []
    for key, spec in CATALOG.items():
        configured = file_value(spec, entries.get(key))
        running = []
        for owner in spec.owners:
            container = observed.get(owner, {"status": "unavailable"})
            value = (
                container.get("values", {}).get(key, {"status": "absent"})
                if container["status"] == "running"
                else {"status": container["status"]}
            )
            if spec.workflow in {"build", "release"}:
                value = {"status": "not_runtime"}
            comparison = "unknown"
            if "value" in value and "value" in configured:
                comparison = (
                    "same" if value["value"] == configured["value"] else "different"
                )
                if comparison == "different" and owner in spec.overrides:
                    comparison = "override"
            running.append({"service": owner, **value, "comparison": comparison})
        rows.append(
            {
                "key": key,
                "type": spec.kind,
                "group": spec.group,
                "owners": list(spec.owners),
                "workflow": spec.workflow,
                "dependencies": list(spec.dependencies),
                "sensitive": spec.kind == "secret",
                "editable": key in editable,
                "file": configured,
                "running": running,
                "defaults": spec.defaults,
                "overrides": spec.overrides,
            }
        )
    assets = []
    for name, (group, workflow, destinations) in ASSETS.items():
        mounts = []
        for service, target in destinations.items():
            container = observed.get(service, {"status": "unavailable"})
            mount = (
                container.get("mounts", {}).get(target, {"status": "absent"})
                if container["status"] == "running"
                else {"status": container["status"]}
            )
            mounts.append({"service": service, **mount})
        assets.append(
            {"name": name, "group": group, "workflow": workflow, "mounts": mounts}
        )
    return {
        "catalog": rows,
        "assets": assets,
        "observed_at": time.time(),
        "unrecognized": [key for key in entries if key not in CATALOG][:100],
        "unrecognized_count": sum(key not in CATALOG for key in entries),
    }
