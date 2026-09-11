"""Bounded PostgreSQL metadata and single-session recovery. Never read query text."""

import json
import re
import secrets
import time
from pathlib import Path
from typing import Literal

from pydantic import BaseModel, ConfigDict, Field

from .configuration import atomic_write
from .contracts import canonical, digest

APPLICATIONS = ("vidi-admin", "vidi-core", "vidi-core-nanomdm", "vidi-dns", "vidi-mdm")
APP_SQL = ",".join("'" + name + "'" for name in APPLICATIONS)
STATES = ("active", "idle", "idle in transaction", "idle in transaction (aborted)")
STATE_SQL = ",".join("'" + name + "'" for name in STATES)
IDENTITY = (
    "pid",
    "backend_start_us",
    "query_start_us",
    "xact_start_us",
    "state_change_us",
    "application",
    "database_oid",
    "state",
)

# One short JSON record per row stays below the command runner's per-line cap.
# Both unknown application names and database names stay private. Only catalog
# statistics and relation metadata are read, never query text or application rows.
SNAPSHOT_SQL = f"""
WITH activity AS MATERIALIZED (
 SELECT pid, datid, backend_type,
   CASE WHEN application_name IN ({APP_SQL}) THEN application_name ELSE 'other' END application,
   CASE WHEN state IN ({STATE_SQL}) THEN state ELSE 'other' END state,
   (extract(epoch FROM backend_start)*1000000)::bigint::text backend_start_us,
   (extract(epoch FROM query_start)*1000000)::bigint::text query_start_us,
   (extract(epoch FROM xact_start)*1000000)::bigint::text xact_start_us,
   (extract(epoch FROM state_change)*1000000)::bigint::text state_change_us,
   greatest(0,extract(epoch FROM now()-xact_start))::float8 transaction_age_seconds,
   greatest(0,extract(epoch FROM now()-query_start))::float8 query_age_seconds,
   CASE WHEN wait_event_type IN ('Lock','IO','Client','LWLock','Activity','IPC','Timeout','Extension','BufferPin')
        THEN wait_event_type ELSE 'other' END wait_type,
   CASE WHEN wait_event_type='Lock' THEN pg_blocking_pids(pid) ELSE ARRAY[]::int[] END blockers
 FROM pg_stat_activity WHERE pid<>pg_backend_pid()
), sessions AS MATERIALIZED (
 SELECT a.*, (SELECT count(*)::int FROM activity w WHERE a.pid=ANY(w.blockers)) blocking_count
 FROM activity a WHERE backend_type='client backend'
), problems AS MATERIALIZED (
 SELECT * FROM sessions WHERE blocking_count>0 OR cardinality(blockers)>0
   OR (state LIKE 'idle in transaction%' AND transaction_age_seconds>=60)
   OR (state='active' AND query_age_seconds>=30)
)
SELECT json_build_object('kind','summary','data',json_build_object(
 'observed_at',extract(epoch FROM now())::float8,
 'server_started_us',(extract(epoch FROM pg_postmaster_start_time())*1000000)::bigint::text,
 'max_connections',current_setting('max_connections')::int,
 'reserved',current_setting('superuser_reserved_connections')::int + current_setting('reserved_connections')::int,
 'connections',(SELECT count(*) FROM sessions),
 'recovering',pg_is_in_recovery(), 'database_bytes',pg_database_size(current_database()),
 'blocked',(SELECT count(*) FROM problems WHERE cardinality(blockers)>0),
 'idle_transactions',(SELECT count(*) FROM sessions WHERE state LIKE 'idle in transaction%'),
 'truncated',(SELECT count(*)>100 FROM problems)))
UNION ALL
SELECT json_build_object('kind','application','data',json_build_object(
 'application',application,'state',state,'connections',count(*)))
 FROM sessions GROUP BY application,state
UNION ALL
SELECT json_build_object('kind','session','data',json_build_object(
 'pid',pid,'database_oid',datid::bigint,'application',application,'state',state,
 'backend_start_us',backend_start_us,'query_start_us',query_start_us,
 'xact_start_us',xact_start_us,'state_change_us',state_change_us,
 'transaction_age_seconds',transaction_age_seconds,'query_age_seconds',query_age_seconds,
 'wait_type',wait_type,'blocking_count',blocking_count,'blockers',blockers[1:20]))
 FROM (SELECT * FROM problems ORDER BY blocking_count DESC,transaction_age_seconds DESC,pid LIMIT 100) p
UNION ALL
SELECT json_build_object('kind','table','data',json_build_object(
 'name',relname,'bytes',pg_total_relation_size(relid),
 'live_rows',n_live_tup,'dead_rows',n_dead_tup,
 'last_vacuum_at',extract(epoch FROM greatest(last_vacuum,last_autovacuum))::float8,
 'last_analyze_at',extract(epoch FROM greatest(last_analyze,last_autoanalyze))::float8))
 FROM (SELECT * FROM pg_stat_user_tables WHERE schemaname='public' AND relname ~ '^[a-z_][a-z0-9_]{{0,62}}$'
       ORDER BY pg_total_relation_size(relid) DESC,relname LIMIT 20) t;
"""


class Record(BaseModel):
    model_config = ConfigDict(extra="forbid", strict=True, allow_inf_nan=False)


class Summary(Record):
    observed_at: float = Field(gt=0)
    server_started_us: str = Field(pattern=r"^[0-9]{1,18}$")
    max_connections: int = Field(gt=0)
    reserved: int = Field(ge=0)
    connections: int = Field(ge=0)
    recovering: bool
    database_bytes: int = Field(ge=0)
    blocked: int = Field(ge=0)
    idle_transactions: int = Field(ge=0)
    truncated: bool


ApplicationName = Literal[
    "vidi-admin", "vidi-core", "vidi-core-nanomdm", "vidi-dns", "vidi-mdm", "other"
]
SessionState = Literal[
    "active", "idle", "idle in transaction", "idle in transaction (aborted)", "other"
]


class Application(Record):
    application: ApplicationName
    state: SessionState
    connections: int = Field(ge=0)


class Session(Record):
    pid: int = Field(gt=0, le=2147483647)
    database_oid: int = Field(gt=0, le=4294967295)
    application: ApplicationName
    state: SessionState
    backend_start_us: str = Field(pattern=r"^[0-9]{1,18}$")
    query_start_us: str | None = Field(pattern=r"^[0-9]{1,18}$")
    xact_start_us: str | None = Field(pattern=r"^[0-9]{1,18}$")
    state_change_us: str | None = Field(pattern=r"^[0-9]{1,18}$")
    transaction_age_seconds: float = Field(ge=0)
    query_age_seconds: float = Field(ge=0)
    wait_type: Literal[
        "Lock",
        "IO",
        "Client",
        "LWLock",
        "Activity",
        "IPC",
        "Timeout",
        "Extension",
        "BufferPin",
        "other",
    ]
    blocking_count: int = Field(ge=0)
    blockers: list[int] = Field(max_length=20)


class Table(Record):
    name: str = Field(pattern=r"^[a-z_][a-z0-9_]{0,62}$")
    bytes: int = Field(ge=0)
    live_rows: int = Field(ge=0)
    dead_rows: int = Field(ge=0)
    last_vacuum_at: float | None
    last_analyze_at: float | None


def validate_target(arguments):
    if not isinstance(arguments, dict) or set(arguments) != {"inspection_id", "target"}:
        raise ValueError("Select one session from a fresh database inspection")
    for key, size in (("inspection_id", 32), ("target", 64)):
        if not isinstance(arguments[key], str) or not re.fullmatch(
            rf"[a-f0-9]{{{size}}}", arguments[key]
        ):
            raise ValueError("Invalid database inspection target")
    return dict(arguments)


def command(compose, sql):
    # PGOPTIONS fixes deadlines server-side even if the Docker client disconnects.
    # The SQL is either fixed or compiled only from the validated local snapshot.
    return compose(
        "exec",
        "-T",
        "postgres",
        "sh",
        "-c",
        'export PGAPPNAME=vidi-operations PGOPTIONS="-c statement_timeout=5000 -c lock_timeout=1000"; '
        'exec psql -X -q -A -t -v ON_ERROR_STOP=1 -U "$POSTGRES_USER" -d "$POSTGRES_DB" -c "$1"',
        "vidi-operations",
        sql,
    )


def parse_snapshot(output):
    result = {"applications": [], "sessions": [], "tables": []}
    models = {
        "summary": Summary,
        "application": Application,
        "session": Session,
        "table": Table,
    }
    lines = output.strip().splitlines()
    if not 1 <= len(lines) <= 160 or len(output) > 131072:
        raise ValueError("Database inspection exceeded its limit")
    try:
        for line in lines:
            row = json.loads(line)
            if set(row) != {"kind", "data"} or row["kind"] not in models:
                raise ValueError()
            parsed = models[row["kind"]].model_validate(row["data"]).model_dump()
            if row["kind"] == "summary":
                if "summary" in result:
                    raise ValueError()
                result["summary"] = parsed
            else:
                result[row["kind"] + "s"].append(parsed)
        if (
            "summary" not in result
            or len(result["sessions"]) > 100
            or len(result["tables"]) > 20
        ):
            raise ValueError()
        if len({row["pid"] for row in result["sessions"]}) != len(result["sessions"]):
            raise ValueError()
    except (ValueError, KeyError, TypeError) as error:
        raise ValueError("Database inspection returned invalid metadata") from error
    return result


def inspect(runner, compose, state: Path, revision, *, clock=time.time):
    code, output = runner.run(command(compose, SNAPSHOT_SQL), timeout=15)
    if code:
        raise ValueError(
            "Database inspection unavailable; inspect service health and logs"
        )
    data = parse_snapshot(output)
    data.update(
        inspection_id=secrets.token_hex(16),
        host_revision=revision,
        inspected_at=clock(),
    )
    for session in data["sessions"]:
        session["target"] = digest(
            [data["summary"]["server_started_us"], *[session[key] for key in IDENTITY]]
        )
        allowed = (
            session["application"] in APPLICATIONS
            and session["blocking_count"] > 0
            and not data["summary"]["recovering"]
        )
        session["can_cancel"] = allowed and session["state"] == "active"
        session["can_terminate"] = allowed and session["state"] in {
            "active",
            "idle in transaction",
            "idle in transaction (aborted)",
        }
    atomic_write(state / "database-inspection.json", canonical(data).encode())
    return data


def recovery_sql(summary, session, action):
    # Revalidate local fields before interpolation; all string literals below are
    # allowlisted enums and all identifiers are bounded decimal integers.
    summary = Summary.model_validate(summary).model_dump()
    session = Session.model_validate(
        {
            key: value
            for key, value in session.items()
            if key not in {"target", "can_cancel", "can_terminate"}
        }
    ).model_dump()
    if session["application"] not in APPLICATIONS or session["state"] not in STATES:
        raise ValueError("Protected database session")
    if action not in {"cancel_database_query", "terminate_database_session"}:
        raise ValueError("Unsupported database recovery")
    checks = []
    for column in ("backend_start", "query_start", "xact_start", "state_change"):
        value = session[column + "_us"]
        checks.append(
            f"(extract(epoch FROM a.{column})*1000000)::bigint IS NOT DISTINCT FROM "
            + (value if value is not None else "NULL")
        )
    signal = (
        "pg_cancel_backend(a.pid)"
        if action == "cancel_database_query"
        else "pg_terminate_backend(a.pid)"
    )
    return f"""SELECT coalesce((SELECT {signal} FROM pg_stat_activity a
 WHERE a.pid={session["pid"]} AND a.pid<>pg_backend_pid() AND a.datid={session["database_oid"]}
 AND a.backend_type='client backend' AND a.application_name='{session["application"]}'
 AND a.state='{session["state"]}' AND {" AND ".join(checks)}
 AND (extract(epoch FROM pg_postmaster_start_time())*1000000)::bigint={summary["server_started_us"]}
 AND NOT pg_is_in_recovery()
 AND EXISTS (SELECT 1 FROM pg_stat_activity w WHERE w.wait_event_type='Lock' AND a.pid=ANY(pg_blocking_pids(w.pid)))
 ),false);"""


def recover(
    runner, compose, state: Path, revision, action, arguments, *, clock=time.time
):
    arguments = validate_target(arguments)
    try:
        path = state / "database-inspection.json"
        if path.stat().st_size > 131072:
            raise ValueError()
        data = json.loads(path.read_text())
        if (
            data["inspection_id"] != arguments["inspection_id"]
            or data["host_revision"] != revision
            or not 0 <= clock() - data["inspected_at"] <= 60
        ):
            raise ValueError()
        target = next(
            item for item in data["sessions"] if item["target"] == arguments["target"]
        )
        allowed = "can_cancel" if action == "cancel_database_query" else "can_terminate"
        if not target[allowed]:
            raise ValueError()
        sql = recovery_sql(data["summary"], target, action)
    except (OSError, ValueError, KeyError, TypeError, StopIteration) as error:
        raise ValueError(
            "Database inspection expired or target unavailable; inspect again"
        ) from error
    code, output = runner.run(command(compose, sql), timeout=15)
    # Even a true result confirms only signal delivery. A lost response stays
    # unknown; it must not be automatically retried against this session.
    outcome = (
        "unknown"
        if code or output.strip() not in {"t", "f"}
        else "signal_sent"
        if output.strip() == "t"
        else "not_sent"
    )
    return {
        "exit_code": 0 if outcome == "signal_sent" else 1,
        "outcome_unknown": outcome == "unknown",
        "data": {
            "inspection_id": arguments["inspection_id"],
            "target": arguments["target"],
            "outcome": outcome,
            "refresh_required": True,
        },
        "message": {
            "unknown": "Database signal outcome unknown; inspect again before further action",
            "signal_sent": "Signal sent; inspect again to confirm recovery",
            "not_sent": "No signal confirmed; the target changed, stopped blocking, or could not be signalled",
        }[outcome],
    }
