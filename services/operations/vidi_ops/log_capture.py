"""Bounded log captures with validated time windows and redaction before filtering."""

import json
import re
import shlex
import time
import uuid
from datetime import datetime

from .contracts import (
    ALL_LOG_SERVICES,
    RESULT_LIMIT,
    SERVICES,
    TIMERS,
    canonical,
    redact,
)

LEVELS = {"debug", "info", "warning", "error", "critical", "unknown"}
ALIASES = {
    "trace": "debug",
    "warn": "warning",
    "fatal": "critical",
    "panic": "critical",
}
REQUEST_KEYS = ("request_id", "requestId", "requestID", "req_id")
REQUEST_ID = re.compile(r"[A-Za-z0-9][A-Za-z0-9_.:-]{0,127}\Z")
TIMESTAMP = re.compile(
    r"^(\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d(?:\.\d{1,9})?(?:Z|[+-]\d\d:?\d\d))\s+"
)
LIMIT = 500
CORRELATION_KEYS = ("device_id", "message_id", "command_uuid")
LOG_UNITS = ("vidi-operations.service", "vidi-operations-executor.service")


def timestamp_key(row):
    try:
        return datetime.fromisoformat(row["timestamp"]).timestamp()
    except (TypeError, ValueError):
        return float("-inf")


def validate_query(arguments, role):
    if role not in {"production", "verifier"}:
        raise ValueError("Log source is not available on this host")
    allowed = {
        "service",
        "since",
        "until",
        "severity",
        "request_id",
        "device_id",
        "message_id",
        "command_uuid",
        "text",
    }
    if set(arguments) - allowed:
        raise ValueError("Unknown log search arguments")
    result = {"severity": "all", "request_id": "", **arguments}
    sources = (
        SERVICES + TIMERS[:3] + LOG_UNITS + ("all", "operations")
        if role == "production"
        else TIMERS[3:]
    )
    if result.get("service") not in sources:
        raise ValueError("Log source is not available on this host")
    if (
        any(
            type(result.get(key)) is not int or not 0 < result[key] <= 4102444800
            for key in ("since", "until")
        )
        or not 0 < result["until"] - result["since"] <= 86400
    ):
        raise ValueError("Choose a log time range of at most 24 hours")
    if not isinstance(result["severity"], str) or result["severity"] not in LEVELS | {
        "all"
    }:
        raise ValueError("Choose a supported log severity")
    if (
        not isinstance(result["request_id"], str)
        or result["request_id"]
        and not REQUEST_ID.fullmatch(result["request_id"])
    ):
        raise ValueError("Enter a valid complete request ID")
    for key in CORRELATION_KEYS:
        value = result.get(key, "")
        if not isinstance(value, str) or value and not REQUEST_ID.fullmatch(value):
            raise ValueError("Enter a valid complete correlation ID")
        if key in {"device_id", "command_uuid"} and value:
            try:
                result[key] = str(uuid.UUID(value))
            except ValueError:
                raise ValueError("Enter a complete UUID") from None
    value = result.get("text", "")
    if (
        not isinstance(value, str)
        or len(value) > 200
        or any(ord(c) < 32 for c in value)
    ):
        raise ValueError("Text search must contain at most 200 printable characters")
    return result


def level_name(value):
    if not isinstance(value, str):
        return "unknown"
    value = value.lower()
    value = ALIASES.get(value, value)
    return value if value in LEVELS else "unknown"


def entry(line):
    stamp = TIMESTAMP.match(line)
    body = line[stamp.end() :] if stamp else line
    payload = None
    # journal prefixes precede the application's JSON or logfmt message.
    # JSON embedded in a message cannot supply structured attribution.
    candidate = body.lstrip()
    journal = re.match(r"^[^\s]+ [^\s:]+(?:\[\d+\])?: (\{.*)$", candidate)
    if journal:
        candidate = journal[1]
    if candidate.startswith("{"):
        try:
            payload = json.loads(candidate)
        except (ValueError, RecursionError):
            pass
    level, request = "unknown", None
    correlation = {}
    if isinstance(payload, dict):
        correlation = {key: payload.get(key) for key in CORRELATION_KEYS}
        level = level_name(payload.get("level", payload.get("severity")))
        request = next(
            (payload[key] for key in REQUEST_KEYS if isinstance(payload.get(key), str)),
            None,
        )
    else:
        # Quoted message values must not supply a severity or request identity.
        # A valid JSON record above likewise uses only its structured fields.
        try:
            tokens = shlex.split(body)
        except ValueError:
            tokens = []
        fields = {}
        for token in tokens:
            key, separator, value = token.partition("=")
            if separator and key in {
                "level",
                "severity",
                *REQUEST_KEYS,
                *CORRELATION_KEYS,
            }:
                fields.setdefault(key, []).append(value)
        levels = fields.get("level", fields.get("severity", []))
        level = level_name(levels[0]) if len(levels) == 1 else "unknown"
        requests = next((fields[key] for key in REQUEST_KEYS if key in fields), [])
        request = requests[0] if len(requests) == 1 else None
        correlation = {
            key: values[0]
            for key, values in fields.items()
            if key in CORRELATION_KEYS and len(values) == 1
        }
        if not levels:
            match = re.match(
                r"(?i)^(?:\[(debug|trace|info|warn(?:ing)?|error|fatal|critical|panic)\]|"
                r"(debug|trace|info|warn(?:ing)?|error|fatal|critical|panic):)(?:\s|$)",
                body,
            )
            if match:
                level = level_name(match[1] or match[2])
    if request is not None and not REQUEST_ID.fullmatch(request):
        request = None
    return {
        **{
            key: value
            for key, value in correlation.items()
            if isinstance(value, str) and REQUEST_ID.fullmatch(value)
        },
        "timestamp": stamp[1] if stamp else None,
        "severity": level,
        "request_id": request,
        "message": body,
    }


def capture(runner, compose, arguments, role, *, clock=time.time):
    query = validate_query(arguments, role)
    now = clock()
    if query["until"] > now + 60:
        raise ValueError("Log time range is in the future; check the selected time")
    until = min(query["until"], int(now))
    if until <= query["since"]:
        raise ValueError("Log time range has not started")
    service = query["service"]
    if service in {"all", "operations"}:
        # Explicit semantic set: "all" covers every application log source
        # (including Relay) plus the Operations units, never a positional slice.
        sources = (*ALL_LOG_SERVICES, *LOG_UNITS) if service == "all" else LOG_UNITS
        captures = [
            capture(runner, compose, {**query, "service": source}, role, clock=clock)
            for source in sources
        ]
        failed = [
            source
            for source, result in zip(sources, captures, strict=True)
            if result["exit_code"]
        ]
        if len(failed) == len(sources):
            return {
                "exit_code": 1,
                "message": "Log capture failed for every selected source",
            }
        records = [
            row
            for result in captures
            if not result["exit_code"]
            for row in result["data"]["entries"]
        ]
        records.sort(key=timestamp_key)
        return bounded(
            {
                "exit_code": 0,
                "data": {
                    "format": 1,
                    "source": service,
                    "since": query["since"],
                    "until": until,
                    "observed_at": now,
                    "severity": query["severity"],
                    "request_id": query["request_id"],
                    "limit": LIMIT,
                    "scanned": sum(
                        result.get("data", {}).get("scanned", 0) for result in captures
                    ),
                    "failed_sources": failed,
                    "truncated": bool(failed)
                    or len(records) > LIMIT
                    or any(
                        result.get("data", {}).get("truncated") for result in captures
                    ),
                    "entries": records[-LIMIT:],
                },
            }
        )
    command = (
        compose(
            "logs",
            "--no-color",
            "--no-log-prefix",
            "--timestamps",
            "--tail",
            str(LIMIT),
            "--since",
            str(query["since"]),
            "--until",
            str(until),
            service,
        )
        if service in SERVICES
        else [
            "journalctl",
            "--quiet",
            "--no-pager",
            "--output=short-iso-precise",
            "--lines",
            str(LIMIT),
            "--since",
            "@" + str(query["since"]),
            "--until",
            "@" + str(until),
            "--unit",
            service.replace(".timer", ".service"),
        ]
    )
    code, output = runner.run(command)
    if code:
        # Diagnostic failures must not become apparently successful empty searches.
        return {
            "exit_code": code,
            "message": "Log capture failed; refresh host diagnostics before retrying",
        }
    # Preserve multiline redaction state across the entire capture. Filtering
    # first could discard a PEM header and expose the remaining key material.
    lines = redact(output).splitlines()
    entries = [{**entry(line), "service": service} for line in lines]
    filtered = [
        row
        for row in entries
        if (query["severity"] == "all" or row["severity"] == query["severity"])
        and (not query["request_id"] or row["request_id"] == query["request_id"])
        and all(
            not query.get(key) or row.get(key) == query[key] for key in CORRELATION_KEYS
        )
        and (
            not query.get("text")
            or query["text"].casefold() in row["message"].casefold()
        )
    ]
    return bounded(
        {
            "exit_code": 0,
            "data": {
                "format": 1,
                "source": service,
                "since": query["since"],
                "until": until,
                "observed_at": now,
                "severity": query["severity"],
                "request_id": query["request_id"],
                "limit": LIMIT,
                "scanned": len(lines),
                "truncated": len(output.splitlines()) >= LIMIT
                or any(len(line) > 1500 for line in output.splitlines())
                or len(output) >= 64000
                or "[oversized log line omitted]" in output,
                "entries": filtered,
            },
        }
    )


def bounded(result):
    """Keep complete log entries within the manager's serialized result budget."""
    if len(canonical(result)) <= RESULT_LIMIT:
        return result
    data = result.get("data", {})
    if not isinstance(data, dict) or not isinstance(data.get("entries"), list):
        return result  # The executor handles other oversized result shapes.
    entries = data["entries"]
    result = {**result, "data": {**data, "truncated": True, "entries": []}}
    low, high = 0, len(entries)
    while low < high:
        middle = (low + high + 1) // 2
        result["data"]["entries"] = entries[:middle]
        if len(canonical(result)) <= RESULT_LIMIT:
            low = middle
        else:
            high = middle - 1
    result["data"]["entries"] = entries[:low]
    return result
