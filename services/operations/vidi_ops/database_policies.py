"""Inspect and restore the shipped dns_logs policies without accepting SQL."""

import json
import re
import secrets
import time
from pathlib import Path
from typing import Literal

from pydantic import BaseModel, ConfigDict, Field

from .configuration import atomic_write
from .contracts import canonical
from .database import command

POLICIES = {"compression": (7, 43200), "retention": (30, 86400)}
# Catalog values are hashed in PostgreSQL, never exported. next_start is derived
# execution state; changing it during a normal scheduled run cannot stale a review.
IDENTITY_SQL = """SELECT md5(jsonb_build_object(
 'server',pg_postmaster_start_time(),
 'database',(SELECT oid FROM pg_database WHERE datname=current_database()),
 'extension',(SELECT extversion FROM pg_extension WHERE extname='timescaledb'),
 'relation',to_regclass('public.dns_logs')::oid,
 'hypertable',(SELECT to_jsonb(h)-'num_chunks' FROM timescaledb_information.hypertables h
   WHERE hypertable_schema='public' AND hypertable_name='dns_logs'),
 'columns',(SELECT jsonb_agg(to_jsonb(a) ORDER BY attnum) FROM pg_attribute a
   WHERE attrelid=to_regclass('public.dns_logs') AND attnum>0 AND NOT attisdropped),
 'compression',(SELECT jsonb_agg(to_jsonb(s) ORDER BY attname) FROM timescaledb_information.compression_settings s
   WHERE hypertable_schema='public' AND hypertable_name='dns_logs'),
 'jobs',(SELECT jsonb_agg(to_jsonb(j)-'next_start' ORDER BY job_id) FROM timescaledb_information.jobs j
   WHERE hypertable_schema='public' AND hypertable_name='dns_logs')
)::text)"""

PROBE_SQL = """SELECT coalesce((SELECT extversion FROM pg_extension
 WHERE extname='timescaledb'),'absent');"""

SNAPSHOT_SQL = """WITH h AS (
 SELECT * FROM timescaledb_information.hypertables
 WHERE hypertable_schema='public' AND hypertable_name='dns_logs'
), jobs AS (
 SELECT * FROM timescaledb_information.jobs
 WHERE hypertable_schema='public' AND hypertable_name='dns_logs'
), settings AS (
 SELECT * FROM timescaledb_information.compression_settings
 WHERE hypertable_schema='public' AND hypertable_name='dns_logs'
), policies(kind,days,seconds) AS (VALUES ('compression',7,43200),('retention',30,86400))
SELECT json_build_object(
 'format',1, 'available',true, 'observed_at',extract(epoch FROM now())::float8,
 'fingerprint',(__IDENTITY__),
 'recovering',pg_is_in_recovery(),
 'table_supported',EXISTS(SELECT 1 FROM h WHERE num_dimensions=1)
   AND EXISTS(SELECT 1 FROM timescaledb_information.dimensions WHERE hypertable_schema='public'
     AND hypertable_name='dns_logs' AND column_name='queried_at' AND column_type='timestamp with time zone'::regtype)
   AND EXISTS(SELECT 1 FROM pg_attribute WHERE attrelid=to_regclass('public.dns_logs')
     AND attname='device_id' AND atttypid='uuid'::regtype AND NOT attisdropped),
 'compression_enabled',coalesce((SELECT compression_enabled FROM h),false),
 'compression_settings_match',(SELECT count(*)=2 AND count(*) FILTER(WHERE
     (attname='device_id' AND segmentby_column_index=1 AND orderby_column_index IS NULL)
     OR (attname='queried_at' AND orderby_column_index=1 AND NOT orderby_asc
       AND orderby_nullsfirst AND segmentby_column_index IS NULL))=2 FROM settings),
 'total_chunks',(SELECT count(*) FROM timescaledb_information.chunks WHERE hypertable_schema='public' AND hypertable_name='dns_logs'),
 'compressed_chunks',(SELECT count(*) FROM timescaledb_information.chunks WHERE hypertable_schema='public' AND hypertable_name='dns_logs' AND is_compressed),
 'retention_eligible',(SELECT count(*) FROM timescaledb_information.chunks WHERE hypertable_schema='public' AND hypertable_name='dns_logs' AND range_end<=now()-interval '30 days'),
 'compression_eligible',(SELECT count(*) FROM timescaledb_information.chunks WHERE hypertable_schema='public' AND hypertable_name='dns_logs' AND NOT is_compressed AND range_end<=now()-interval '7 days'),
 'policies',(SELECT json_agg(json_build_object(
   'kind',p.kind,'days',p.days,'schedule_seconds',p.seconds,
   'current_days',CASE WHEN pg_input_is_valid(j.config->>CASE WHEN p.kind='compression' THEN 'compress_after' ELSE 'drop_after' END,'interval')
     THEN extract(epoch FROM (j.config->>CASE WHEN p.kind='compression' THEN 'compress_after' ELSE 'drop_after' END)::interval)::float8/86400 END,
   'current_schedule_seconds',extract(epoch FROM j.schedule_interval)::float8,
   'job_id',j.job_id,'scheduled',j.scheduled,
   'configuration_match',coalesce(j.config=jsonb_build_object('hypertable_id',j.config->'hypertable_id',
       CASE WHEN p.kind='compression' THEN 'compress_after' ELSE 'drop_after' END,p.days::text||' days')
     AND j.schedule_interval=make_interval(secs=>p.seconds) AND NOT j.fixed_schedule,false),
   'job_supported',j.job_id IS NULL OR (j.proc_schema IN ('_timescaledb_functions','_timescaledb_internal')
     AND j.check_schema=j.proc_schema AND j.check_name='policy_'||p.kind||'_check'
     AND j.owner=current_user::text::regrole AND jsonb_typeof(j.config->'hypertable_id')='number'),
   'job_state',CASE WHEN s.job_status IN ('Running','Scheduled','Paused') THEN s.job_status ELSE 'Unknown' END,
   'last_run',CASE WHEN s.last_run_status IN ('Success','Failed') THEN s.last_run_status ELSE 'Unknown' END,
   'last_started_at',CASE WHEN isfinite(s.last_run_started_at) THEN extract(epoch FROM s.last_run_started_at)::float8 END,
   'last_success_at',CASE WHEN isfinite(s.last_successful_finish) THEN extract(epoch FROM s.last_successful_finish)::float8 END,
   'next_start_at',CASE WHEN isfinite(j.next_start) THEN extract(epoch FROM j.next_start)::float8 END,
   'total_runs',coalesce(s.total_runs,0),'total_failures',coalesce(s.total_failures,0)
 ) ORDER BY p.kind) FROM policies p LEFT JOIN jobs j ON j.proc_name='policy_'||p.kind
 LEFT JOIN timescaledb_information.job_stats s ON s.job_id=j.job_id)
);""".replace("__IDENTITY__", IDENTITY_SQL)


class Record(BaseModel):
    model_config = ConfigDict(extra="forbid", strict=True, allow_inf_nan=False)


class Policy(Record):
    kind: Literal["compression", "retention"]
    days: int
    schedule_seconds: int
    current_days: float | None
    current_schedule_seconds: float | None
    job_id: int | None = Field(ge=1, le=2147483647)
    scheduled: bool | None
    configuration_match: bool
    job_supported: bool
    job_state: Literal["Running", "Scheduled", "Paused", "Unknown"]
    last_run: Literal["Success", "Failed", "Unknown"]
    last_started_at: float | None
    last_success_at: float | None
    next_start_at: float | None
    total_runs: int = Field(ge=0)
    total_failures: int = Field(ge=0)


class Snapshot(Record):
    format: Literal[1]
    available: Literal[True]
    observed_at: float = Field(gt=0)
    fingerprint: str = Field(pattern=r"^[a-f0-9]{32}$")
    recovering: bool
    table_supported: bool
    compression_enabled: bool
    compression_settings_match: bool
    total_chunks: int = Field(ge=0)
    compressed_chunks: int = Field(ge=0)
    retention_eligible: int = Field(ge=0)
    compression_eligible: int = Field(ge=0)
    policies: list[Policy] = Field(min_length=2, max_length=2)


class ReviewedPolicy(Policy):
    ready: bool
    can_repair: bool


class ReviewedSnapshot(Snapshot):
    inspection_id: str = Field(pattern=r"^[a-f0-9]{32}$")
    inspected_at: float = Field(gt=0)
    host_revision: str = Field(min_length=1, max_length=128)
    policies: list[ReviewedPolicy] = Field(min_length=2, max_length=2)


def parse_reviewed(data):
    parsed = ReviewedSnapshot.model_validate(data).model_dump()
    raw = {
        k: v
        for k, v in parsed.items()
        if k not in {"inspection_id", "inspected_at", "host_revision"}
    }
    raw["policies"] = [
        {k: v for k, v in p.items() if k not in {"ready", "can_repair"}}
        for p in parsed["policies"]
    ]
    parse_snapshot(canonical(raw))
    return parsed


def parse_snapshot(output):
    if len(output) > 16384:
        raise ValueError("Policy inspection exceeded its limit")
    data = Snapshot.model_validate_json(output).model_dump()
    if {p["kind"] for p in data["policies"]} != POLICIES.keys() or any(
        (p["days"], p["schedule_seconds"]) != POLICIES[p["kind"]]
        for p in data["policies"]
    ):
        raise ValueError("Invalid policy contract")
    return data


def ready(data, policy):
    return bool(
        policy["scheduled"]
        and policy["configuration_match"]
        and (
            policy["kind"] != "compression"
            or (data["compression_enabled"] and data["compression_settings_match"])
        )
    )


def inspect(runner, compose, state: Path, revision, *, clock=time.time):
    path = state / "database-policies.json"
    # A failed refresh must invalidate the earlier review on the host too.
    path.unlink(missing_ok=True)
    code, version = runner.run(command(compose, PROBE_SQL), timeout=15)
    if code or not re.fullmatch(r"2\.[0-9]{1,2}\.[0-9]{1,2}", version.strip()):
        return {"available": False, "reason": "TimescaleDB policy metadata unavailable"}
    code, output = runner.run(command(compose, SNAPSHOT_SQL), timeout=15)
    if code:
        return {
            "available": False,
            "reason": "Policy metadata unavailable; inspect database health and extension compatibility",
        }
    data = parse_snapshot(output)
    data.update(
        inspection_id=secrets.token_hex(16),
        inspected_at=clock(),
        host_revision=revision,
    )
    for policy in data["policies"]:
        policy["ready"] = ready(data, policy)
        policy["can_repair"] = (
            data["table_supported"]
            and not data["recovering"]
            and policy["job_supported"]
            and policy["job_state"] != "Running"
        )
    atomic_write(path, canonical(data).encode())
    return data


def validate_arguments(arguments):
    if not isinstance(arguments, dict) or set(arguments) != {"inspection_id", "policy"}:
        raise ValueError("Select a policy from a fresh inspection")
    if not isinstance(arguments["inspection_id"], str) or not re.fullmatch(
        r"[a-f0-9]{32}", arguments["inspection_id"]
    ):
        raise ValueError("Invalid policy inspection identity")
    if not isinstance(arguments["policy"], str) or arguments["policy"] not in POLICIES:
        raise ValueError("Unsupported database policy")
    return dict(arguments)


def repair_sql(data, kind):
    fingerprint = data["fingerprint"]
    if kind not in POLICIES or not re.fullmatch(r"[a-f0-9]{32}", fingerprint):
        raise ValueError("Invalid policy repair")
    days, seconds = POLICIES[kind]
    config_key = "compress_after" if kind == "compression" else "drop_after"
    compression = (
        ""
        if kind != "compression"
        else """
 ALTER TABLE public.dns_logs SET (timescaledb.compress,
   timescaledb.compress_segmentby='device_id',timescaledb.compress_orderby='queried_at DESC');"""
    )
    # Lock metadata only, never update internal catalogs. The fixed table lock
    # excludes schema changes; the job catalog lock excludes concurrent policy
    # edits/addition. Short SQL/lock deadlines abort without a partial repair.
    # alter_job preserves the job identity and failure history; deleting a job
    # would erase that history and can cancel an executing worker.
    return f"""DO $vidi$
DECLARE actual text; selected_id integer; hypertable_id integer;
BEGIN
 PERFORM pg_advisory_xact_lock(7242090951);
 LOCK TABLE public.dns_logs IN ACCESS EXCLUSIVE MODE;
 LOCK TABLE _timescaledb_config.bgw_job IN SHARE ROW EXCLUSIVE MODE;
 SELECT value INTO actual FROM ({IDENTITY_SQL}) identity(value);
 IF actual IS DISTINCT FROM '{fingerprint}' OR pg_is_in_recovery() THEN
   RAISE EXCEPTION 'Policy review changed';
 END IF;
 IF EXISTS(SELECT 1 FROM timescaledb_information.job_stats s
   JOIN timescaledb_information.jobs j USING(job_id)
   WHERE j.hypertable_schema='public' AND j.hypertable_name='dns_logs'
     AND j.proc_name='policy_{kind}' AND s.job_status='Running') THEN
   RAISE EXCEPTION 'Policy job is running';
 END IF;
 SELECT id INTO STRICT hypertable_id FROM _timescaledb_catalog.hypertable
   WHERE schema_name='public' AND table_name='dns_logs';
 SELECT job_id INTO selected_id FROM timescaledb_information.jobs
   WHERE hypertable_schema='public' AND hypertable_name='dns_logs' AND proc_name='policy_{kind}';
 {compression}
 IF selected_id IS NULL THEN
   SELECT add_{kind}_policy('public.dns_logs',INTERVAL '{days} days',
     schedule_interval=>make_interval(secs=>{seconds})) INTO selected_id;
 END IF;
 PERFORM alter_job(selected_id, scheduled=>true, fixed_schedule=>false,
   schedule_interval=>make_interval(secs=>{seconds}),next_start=>now()+interval '1 minute',
   config=>jsonb_build_object('hypertable_id',hypertable_id,'{config_key}','{days} days'));
END $vidi$;"""


def repair(runner, compose, state: Path, revision, arguments, *, clock=time.time):
    arguments = validate_arguments(arguments)
    path = state / "database-policies.json"
    try:
        if path.is_symlink() or path.stat().st_size > 16384:
            raise ValueError()
        data = parse_reviewed(json.loads(path.read_text()))
        if (
            data["inspection_id"] != arguments["inspection_id"]
            or data["host_revision"] != revision
            or not 0 <= clock() - data["inspected_at"] <= 60
        ):
            raise ValueError()
        policy = next(p for p in data["policies"] if p["kind"] == arguments["policy"])
        if (
            not policy["can_repair"]
            or not data["table_supported"]
            or data["recovering"]
            or not policy["job_supported"]
            or policy["job_state"] == "Running"
        ):
            raise ValueError()
        sql = repair_sql(data, arguments["policy"])
    except (OSError, ValueError, KeyError, TypeError, StopIteration) as error:
        raise ValueError(
            "Policy inspection expired or unsupported; inspect again"
        ) from error
    path.unlink()  # Every new attempt requires a new inspection, including lost ACKs.
    code, _ = runner.run(command(compose, sql), timeout=15)
    if code:
        return {
            "exit_code": 1,
            "outcome_unknown": True,
            "message": "Policy repair was not confirmed. Inspect again before another decision.",
        }
    observed = inspect(runner, compose, state, revision, clock=clock)
    restored = observed.get("available") and any(
        p["kind"] == arguments["policy"] and p["ready"] for p in observed["policies"]
    )
    return {
        "exit_code": 0 if restored else 1,
        "data": observed,
        "outcome_unknown": not bool(restored),
        "message": "Policy configuration restored; scheduled job success still requires fresh evidence."
        if restored
        else "Policy verification unavailable; inspect again.",
    }
