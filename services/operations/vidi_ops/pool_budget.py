"""Reviewed connection budgets; no SQL console or database-ceiling changes."""

import json
import os
import re
import subprocess
import sys
import tempfile
import threading
import time
import uuid
from pathlib import Path

POOLS = {
    "admin": {"ADMIN_DB_POOL_SIZE": 5, "ADMIN_DB_MAX_OVERFLOW": 5},
    "core": {"CORE_DB_MAX_CONNS": 12, "CORE_NANOMDM_DB_MAX_CONNS": 2},
    "dns": {"DNS_DB_MAX_CONNS": 5},
    "mdm": {"NANOMDM_DB_MAX_CONNS": 8},
}
KEYS = {key for settings in POOLS.values() for key in settings}
HEADROOM = 20
# Relay runs as its own normal production service with a fixed least-privilege
# contract: three policy/telemetry workers plus one authorization refresh.
RELAY_BUDGET = 4
LIVE_SQL = """SELECT json_build_object(
 'maximum',current_setting('max_connections')::int,
 'reserved',current_setting('superuser_reserved_connections')::int
   + COALESCE(current_setting('reserved_connections',true),'0')::int,
 'used',(SELECT count(*) FROM pg_stat_activity WHERE backend_type='client backend'),
 'started',(extract(epoch FROM pg_postmaster_start_time())*1000000)::bigint::text,
 'recovering',pg_is_in_recovery());"""


def integer(value, *, zero=False):
    if type(value) not in {str, int} or not re.fullmatch(r"[0-9]{1,10}", str(value)):
        raise ValueError("Unrecognized database connection budget")
    number = int(value)
    if not (0 if zero else 1) <= number <= 2147483647:
        raise ValueError("Unbounded database connection budget")
    return number


def configured_budget(config, *, tolerate_invalid=False):
    """Match the release gate's pool, replica and worker contract."""
    rows, total = [], 0
    for name, defaults in POOLS.items():
        service = config["services"][name]
        env = service.get("environment", {})
        if service.get("entrypoint") or (name != "mdm" and service.get("command")):
            raise ValueError(
                "Custom application commands require a reviewed capacity policy"
            )
        if str(env.get("WEB_CONCURRENCY", "1")) != "1":
            raise ValueError(
                "Multiple application workers require a reviewed capacity policy"
            )
        replicas = integer(service.get("deploy", {}).get("replicas", 1))
        for key, default in defaults.items():
            source = "configured" if key in env else "contract_default"
            try:
                value = integer(
                    env.get(key, default), zero=key == "ADMIN_DB_MAX_OVERFLOW"
                )
            except ValueError:
                if not tolerate_invalid:
                    raise
                value, source = None, "invalid"
            rows.append(
                {
                    "service": name,
                    "key": key,
                    "value": value,
                    "replicas": replicas,
                    "source": source,
                }
            )
            total = None if value is None or total is None else total + replicas * value
    return {"rows": rows, "total": None if total is None else total + RELAY_BUDGET}


def bounded(command, *, env=None, limit=1048576, timeout=30):
    """Raw Compose configuration remains inside this short-lived private process."""
    child = subprocess.Popen(
        command,
        stdout=subprocess.PIPE,
        stderr=subprocess.DEVNULL,
        stdin=subprocess.DEVNULL,
        env=env,
    )
    result, overflow = bytearray(), [False]

    def drain():
        while chunk := child.stdout.read(4096):
            if len(result) + len(chunk) > limit:
                overflow[0] = True
            elif not overflow[0]:
                result.extend(chunk)

    thread = threading.Thread(target=drain, daemon=True)
    thread.start()
    try:
        code = child.wait(timeout=timeout)
    except subprocess.TimeoutExpired:
        child.kill()
        child.wait()
        raise ValueError("Database budget inspection timed out") from None
    finally:
        thread.join(timeout=5)
        if not thread.is_alive():
            child.stdout.close()
    if code or overflow[0] or thread.is_alive():
        raise ValueError("Database budget inspection is unavailable")
    return bytes(result).decode("utf-8")


def probe(candidate=None):
    env = dict(os.environ)
    file = candidate or ".env"
    if candidate:
        env["DAY2_ENV_FILE"] = candidate
    compose = [
        "docker",
        "compose",
        "--env-file",
        file,
        "--env-file",
        ".deploy/image-tag.env",
        "-f",
        "docker-compose.yml",
    ]
    configured = configured_budget(
        json.loads(bounded(compose + ["config", "--format", "json"], env=env)),
        tolerate_invalid=candidate is None,
    )
    return configured


def running_budget(runner, compose):
    from .configuration_observation import inspect_template, parse_inspection

    rows, identities, total = [], {}, 0
    complete = True
    for service, keys in POOLS.items():
        code, output = runner.run(
            compose("ps", "--all", "--quiet", service), timeout=5, stdout_only=True
        )
        ids = output.split()
        if (
            code
            or not 1 <= len(ids) <= 100
            or any(not re.fullmatch(r"[a-f0-9]{12,64}", i) for i in ids)
        ):
            complete = False
            rows.append({"service": service, "status": "unavailable"})
            continue
        identities[service] = sorted(ids)
        for identity in ids:
            code, output = runner.run(
                [
                    "docker",
                    "inspect",
                    "--type",
                    "container",
                    "--format",
                    inspect_template(service),
                    identity,
                ],
                timeout=5,
                stdout_only=True,
            )
            try:
                if code:
                    raise ValueError()
                observed = parse_inspection(service, output)
                if observed["status"] != "running":
                    raise ValueError()
                values = observed["values"]
                workers = values.get("WEB_CONCURRENCY")
                if workers is not None and workers.get("value") != "1":
                    raise ValueError("Running worker count is unverified")
                settings = {}
                for key in keys:
                    # A missing environment value does not establish the default
                    # compiled into an arbitrary running image.
                    settings[key] = integer(
                        values[key]["value"], zero=key == "ADMIN_DB_MAX_OVERFLOW"
                    )
                total += sum(settings.values())
                rows.append(
                    {"service": service, "status": "observed", "settings": settings}
                )
            except (ValueError, KeyError, TypeError):
                complete = False
                rows.append({"service": service, "status": "unverified"})
    return {"rows": rows, "total": total + RELAY_BUDGET if complete else None}, identities


def inspect(adapter, changes):
    from .configuration import atomic_write, stage, validate_changes
    from .configuration_observation import read_file
    from .contracts import canonical, digest
    from .database import command

    if not isinstance(changes, dict) or set(changes) - KEYS:
        raise ValueError("Choose the six supported connection-pool settings")
    if changes:
        changes = validate_changes(changes)
    if (adapter.root / ".env").stat().st_size > 1048576:
        raise ValueError("Runtime configuration exceeds the inspection limit")
    override = read_file((adapter.root / ".env").read_text()).get("DAY2_ENV_FILE")
    if (
        override is not None and override.get("raw") not in {"", ".env"}
    ) or os.environ.get("DAY2_ENV_FILE", ".env") != ".env":
        raise ValueError(
            "A separate runtime environment file requires a reviewed configuration procedure"
        )
    cache = adapter.state / "pool-budget-review.json"
    cache.unlink(missing_ok=True)
    revision = adapter.revision()
    helper = [sys.executable, str(Path(__file__).resolve()), "probe"]
    code, output = adapter.runner.run(helper, timeout=40, stdout_only=True)
    if code:
        raise ValueError("Configured connection budget is unavailable")
    configured = parse_budget(output, allow_invalid=True)
    selected = {
        row["key"]: str(
            row["value"]
            if row["value"] is not None
            else POOLS[row["service"]][row["key"]]
        )
        for row in configured["rows"]
    }
    selected.update(changes)
    try:
        selected = validate_changes(selected)
        valid_settings = True
    except ValueError:
        valid_settings = False
    previous = (adapter.root / ".env").read_bytes()
    proposed = configured
    if valid_settings:
        previous, candidate = stage(adapter.root / ".env", selected)
        with tempfile.TemporaryDirectory(
            prefix="pool-review-", dir=adapter.state
        ) as temporary:
            path = Path(temporary) / "candidate.env"
            atomic_write(path, candidate)
            code, output = adapter.runner.run(
                helper + [str(path)], timeout=40, stdout_only=True
            )
        if code:
            raise ValueError("Proposed connection budget is unavailable")
        proposed = parse_budget(output)
        if any(
            str(row["value"]) != selected[row["key"]] or row["source"] != "configured"
            for row in proposed["rows"]
        ):
            raise ValueError("A Compose override prevents the requested pool settings")
    code, output = adapter.runner.run(
        command(adapter.compose, LIVE_SQL), timeout=15, stdout_only=True
    )
    if code:
        raise ValueError("Live database capacity is unavailable")
    live = parse_live(output)
    running, identities = running_budget(adapter.runner, adapter.compose)
    if (
        revision != adapter.revision()
        or previous != (adapter.root / ".env").read_bytes()
    ):
        raise ValueError("Host configuration changed during budget inspection")
    usable = live["maximum"] - live["reserved"]
    safe = (
        valid_settings
        and not live["recovering"]
        and proposed["total"] + HEADROOM <= usable
        and live["used"] < usable - 10
    )
    now, identity = time.time(), uuid.uuid4().hex
    data = {
        "format": 1,
        "inspection_id": identity,
        "host_revision": revision,
        "observed_at": now,
        "configured": configured,
        "proposed": proposed,
        "running": running,
        "live": live,
        "headroom": HEADROOM,
        "usable": usable,
        "safe": safe,
        "valid_settings": valid_settings,
        "changes": selected,
    }
    atomic_write(
        cache,
        canonical(
            {
                "data": data,
                "fingerprint": digest(
                    [configured, proposed, live["started"], identities]
                ),
            }
        ).encode(),
    )
    return data


def parse_budget(output, *, allow_invalid=False):
    data = json.loads(output)
    if (
        not isinstance(data, dict)
        or set(data) != {"rows", "total"}
        or len(data["rows"]) != len(KEYS)
    ):
        raise ValueError("Invalid budget projection")
    keys, total = set(), 0
    for row in data["rows"]:
        if (
            set(row) != {"key", "service", "value", "replicas", "source"}
            or row["key"] not in POOLS.get(row["service"], {})
            or row["key"] in keys
            or row["source"] not in {"configured", "contract_default", "invalid"}
        ):
            raise ValueError("Invalid budget projection")
        keys.add(row["key"])
        replicas = integer(row["replicas"])
        if row["source"] == "invalid" and allow_invalid and row["value"] is None:
            total = None
        else:
            value = integer(row["value"], zero=row["key"] == "ADMIN_DB_MAX_OVERFLOW")
            if row["source"] == "invalid":
                raise ValueError("Invalid budget projection")
            if total is not None:
                total += replicas * value
    expected = None if total is None else total + RELAY_BUDGET
    if (
        keys != KEYS
        or (expected is not None and type(data["total"]) is not int)
        or data["total"] != expected
    ):
        raise ValueError("Invalid budget total")
    return data


def parse_live(output):
    data = json.loads(output)
    if not isinstance(data, dict) or set(data) != {
        "maximum",
        "reserved",
        "used",
        "started",
        "recovering",
    }:
        raise ValueError("Invalid live capacity projection")
    for key in ("maximum", "reserved", "used"):
        if type(data[key]) is not int:
            raise ValueError("Invalid live capacity value")
        integer(data[key], zero=key != "maximum")
    if (
        data["reserved"] >= data["maximum"]
        or type(data["recovering"]) is not bool
        or not isinstance(data["started"], str)
        or not re.fullmatch(r"[0-9]{1,18}", data["started"])
    ):
        raise ValueError("Invalid live database state")
    return data


def validate_arguments(arguments, *, apply=False):
    from .configuration import validate_changes

    if not isinstance(arguments, dict):
        raise ValueError("Invalid pool budget request")  # noqa: TRY004 - public validation contract
    if apply:
        if (
            set(arguments) != {"inspection_id"}
            or not isinstance(arguments["inspection_id"], str)
            or not re.fullmatch(r"[a-f0-9]{32}", arguments["inspection_id"])
        ):
            raise ValueError("Review a fresh pool budget before applying")
        return dict(arguments)
    if (
        set(arguments) - {"changes"}
        or not isinstance(arguments.get("changes", {}), dict)
        or set(arguments.get("changes", {})) - KEYS
    ):
        raise ValueError("Choose supported pool settings")
    changes = arguments.get("changes", {})
    return {"changes": validate_changes(changes) if changes else {}}


def consume(adapter, identity):
    from .configuration import validate_changes

    path = adapter.state / "pool-budget-review.json"
    if path.is_symlink() or not path.is_file() or path.stat().st_size > 32768:
        raise ValueError("Inspect a fresh pool budget before applying")
    saved = json.loads(path.read_bytes())
    data = saved["data"]
    if (
        data["inspection_id"] != identity
        or data["host_revision"] != adapter.revision()
        or type(data["observed_at"]) not in {int, float}
        or not 0 <= time.time() - data["observed_at"] <= 60
        or data["safe"] is not True
        or set(data["changes"]) != KEYS
    ):
        raise ValueError("Pool budget review expired or changed; inspect again")
    changes = validate_changes(data["changes"])
    fresh = inspect(adapter, changes)
    current = json.loads(path.read_bytes())
    path.unlink()
    if not fresh["safe"] or current["fingerprint"] != saved["fingerprint"]:
        raise ValueError(
            "Database or host capacity changed; review a fresh pool budget"
        )
    return changes


def verify_applied(adapter, changes):
    try:
        data = inspect(adapter, {})
        expected_counts = {
            row["service"]: row["replicas"] for row in data["configured"]["rows"]
        }
        observed_counts = {name: 0 for name in POOLS}
        matched = True
        for row in data["running"]["rows"]:
            observed_counts[row["service"]] += 1
            matched &= row["status"] == "observed" and all(
                row.get("settings", {}).get(key) == int(changes[key])
                for key in POOLS[row["service"]]
            )
        matched &= observed_counts == expected_counts
        matched &= all(
            str(row["value"]) == changes[row["key"]]
            for row in data["configured"]["rows"]
        )
        if matched and data["safe"]:
            return {
                "exit_code": 0,
                "data": data,
                "message": "Deployment checks passed and all running container pool settings match the reviewed budget",
            }
        return {
            "outcome_unknown": True,
            "data": data,
            "message": "Configuration deployment completed; running pool settings or live capacity remain unverified. Inspect before recovery.",
        }
    except (OSError, ValueError, KeyError, TypeError):
        return {
            "outcome_unknown": True,
            "message": "Configuration deployment completed; refresh pool inspection to verify effective container settings",
        }


if __name__ == "__main__":
    try:
        if len(sys.argv) not in {2, 3} or sys.argv[1] != "probe":
            raise ValueError()
        print(
            json.dumps(
                probe(sys.argv[2] if len(sys.argv) == 3 else None),
                separators=(",", ":"),
            )
        )
    except Exception:  # noqa: BLE001 - never emit raw Compose values or driver errors.
        print('{"available":false}')
        sys.exit(1)
