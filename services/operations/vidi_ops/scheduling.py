"""Opt-in Ubuntu maintenance windows, independent of the application stack.

Schedule approval and operation enqueue share the management transaction. The
executor still enforces the window at the point of service interruption. Neither
this scheduler nor a delayed queue may authorize a second attempt in one window.
"""

import json
import uuid
from datetime import UTC, datetime, time, timedelta
from functools import lru_cache
from typing import Annotated, Literal
from zoneinfo import ZoneInfo, available_timezones

from pydantic import BaseModel, ConfigDict, Field, field_validator

from .contracts import canonical, digest
from .monitor import validate_probes
from .security_updates import Available
from .store import Conflict


@lru_cache(maxsize=1)
def timezones():
    return sorted(zone for zone in available_timezones() if len(zone) <= 80)


class Policy(BaseModel):
    model_config = ConfigDict(extra="forbid", strict=True, allow_inf_nan=False)

    enabled: bool = False
    timezone: str = Field(default="UTC", min_length=1, max_length=80)
    weekdays: list[Annotated[int, Field(ge=0, le=6)]] = Field(
        default_factory=lambda: [6], min_length=1, max_length=7
    )
    start: str = Field(default="03:00", pattern=r"^(?:[01][0-9]|2[0-3]):[0-5][0-9]$")
    window_minutes: Literal[30, 60, 120, 180] = 60

    @field_validator("timezone")
    @classmethod
    def zone(cls, value):
        try:
            ZoneInfo(value)
        except (KeyError, ValueError) as error:
            raise ValueError("Choose an available IANA time zone") from error
        return value

    @field_validator("weekdays")
    @classmethod
    def days(cls, value):
        if len(set(value)) != len(value):
            raise ValueError("Each weekday may be selected only once")
        return sorted(value)


def next_window(policy, after):
    """First future occurrence; skip nonexistent times, use first DST fold only."""
    zone = ZoneInfo(policy.timezone)
    day = datetime.fromtimestamp(after, UTC).astimezone(zone).date()
    hour, minute = map(int, policy.start.split(":"))
    for offset in range(15):
        date = day + timedelta(days=offset)
        if date.weekday() not in policy.weekdays:
            continue
        wall = datetime.combine(date, time(hour, minute), tzinfo=zone)
        stamp = wall.timestamp()
        # datetime construction permits times skipped by a clock transition.
        # A UTC round trip identifies those without guessing a replacement time.
        if datetime.fromtimestamp(stamp, zone).replace(tzinfo=None) != wall.replace(
            tzinfo=None
        ):
            continue
        if stamp > after:
            return stamp
    raise ValueError("The next maintenance window could not be determined")


def approval(connection, schedule):
    actor = connection.execute(
        "SELECT active,version FROM operators WHERE id=?", (schedule["actor"],)
    ).fetchone()
    return bool(
        actor
        and actor["active"]
        and actor["version"] == schedule["actor_version"]
        and connection.execute(
            "SELECT 1 FROM passkeys WHERE operator_id=? LIMIT 1", (schedule["actor"],)
        ).fetchone()
        and connection.execute(
            "SELECT 1 FROM recovery_codes WHERE operator_id=? AND active=1 AND used=0 LIMIT 1",
            (schedule["actor"],),
        ).fetchone()
    )


def host_ready(host, now):
    if not host or not host["active"] or host["role"] != "production":
        return False
    observation = json.loads(host["observation"] or "{}")
    maintenance = observation.get("host_maintenance") or {}
    return bool(
        host["seen"] is not None
        and 0 <= now - host["seen"] <= 90
        and 0 <= now - observation.get("observed_at", 0) <= 120
        and maintenance.get("scheduling_supported") is True
        and maintenance.get("update_coordination") == "ready"
        and {
            "refresh_security_updates",
            "apply_security_updates",
            "reboot_host",
        }.issubset(json.loads(host["capabilities"]))
    )


def cancel_queued(connection, run, now, reason):
    for identity in (run["inspection"], run["operation"]):
        if identity:
            connection.execute(
                "UPDATE operations SET status='cancelled',finished=?,result=? WHERE id=? AND status='queued'",
                (
                    now,
                    canonical(
                        {
                            "message": "Scheduled maintenance was cancelled before execution",
                            "reason": reason,
                        }
                    ),
                    identity,
                ),
            )


class Scheduler:
    def __init__(self, store, probes):
        self.store, self.probes = store, probes

    def view(self, host_id):
        with self.store.connect() as connection:
            host = connection.execute(
                "SELECT * FROM hosts WHERE id=?", (host_id,)
            ).fetchone()
            if host is None or host["role"] != "production":
                raise ValueError("Ubuntu scheduling requires a production host")
            row = connection.execute(
                "SELECT * FROM maintenance_schedules WHERE host=?", (host_id,)
            ).fetchone()
            runs = connection.execute(
                "SELECT * FROM maintenance_runs WHERE host=? ORDER BY opens DESC LIMIT 20",
                (host_id,),
            ).fetchall()
            policy = (
                Policy.model_validate_json(row["configuration"]) if row else Policy()
            )
            approved = bool(row and approval(connection, row))
        return {
            "host": host_id,
            "timezones": timezones(),
            "revision": row["id"] if row else None,
            "configuration": policy.model_dump(),
            "approved": approved,
            "supported": host_ready(host, self.store.clock()),
            "next_at": row["next_at"] if row and policy.enabled and approved else None,
            "updated": row["updated"] if row else None,
            "runs": [
                {
                    key: value[key]
                    for key in (
                        "id",
                        "opens",
                        "closes",
                        "phase",
                        "reason",
                        "inspection",
                        "operation",
                        "updated",
                    )
                }
                for value in runs
            ],
        }

    def configure(self, user, host_id, configuration, expected_revision, request_key):
        policy = Policy.model_validate(configuration)
        if str(uuid.UUID(request_key)) != request_key:
            raise ValueError("A schedule request identity is required")
        fingerprint = digest(
            [user["id"], host_id, policy.model_dump(), expected_revision]
        )
        now = self.store.clock()
        probes = validate_probes(self.probes()) if policy.enabled else []
        with self.store.connect() as connection:
            connection.execute("BEGIN IMMEDIATE")
            actor = connection.execute(
                "SELECT active,version FROM operators WHERE id=?", (user["id"],)
            ).fetchone()
            if not actor or not actor["active"] or actor["version"] != user["version"]:
                raise PermissionError("The Operations account changed")
            row = connection.execute(
                "SELECT * FROM maintenance_schedules WHERE host=?", (host_id,)
            ).fetchone()
            if row and row["request_key"] == request_key:
                if row["request_fingerprint"] != fingerprint:
                    raise Conflict(
                        "Schedule request identity belongs to another review"
                    )
                return self.view(host_id)
            if (row["id"] if row else None) != expected_revision:
                raise Conflict(
                    "The maintenance schedule changed; review its current settings"
                )
            host = connection.execute(
                "SELECT * FROM hosts WHERE id=?", (host_id,)
            ).fetchone()
            if not host or host["role"] != "production" or not host["active"]:
                raise ValueError("Ubuntu scheduling requires an active production host")
            approved = {"actor": user["id"], "actor_version": actor["version"]}
            if policy.enabled and (
                not approval(connection, approved)
                or not probes
                or not host_ready(host, now)
            ):
                raise ValueError(
                    "Scheduling requires tested recovery codes, a passkey, public probes and a ready Ubuntu executor"
                )
            if row:
                for run in connection.execute(
                    "SELECT * FROM maintenance_runs WHERE schedule=? AND phase IN ('waiting','checking','maintaining')",
                    (row["id"],),
                ).fetchall():
                    cancel_queued(connection, run, now, "schedule_changed")
            identity = str(uuid.uuid4())
            connection.execute(
                "INSERT OR REPLACE INTO maintenance_schedules VALUES(?,?,?,?,?,?,?,?,?)",
                (
                    host_id,
                    identity,
                    user["id"],
                    actor["version"],
                    canonical(policy.model_dump()),
                    now,
                    next_window(policy, now) if policy.enabled else None,
                    request_key,
                    fingerprint,
                ),
            )
            self.store.audit(
                connection,
                user["id"],
                "maintenance.schedule_changed",
                host_id,
                {"configuration": policy.model_dump(), "revision": identity},
            )
        return self.view(host_id)

    @staticmethod
    def settle(connection, run, phase, reason, now):
        connection.execute(
            "UPDATE maintenance_runs SET phase=?,reason=?,updated=? WHERE id=?",
            (phase, reason, now, run["id"]),
        )

    def once(self):
        now = self.store.clock()
        probes = self.probes()
        with self.store.connect() as connection:
            connection.execute("BEGIN IMMEDIATE")
            schedules = connection.execute(
                "SELECT * FROM maintenance_schedules ORDER BY host"
            ).fetchall()
            for schedule in schedules:
                policy = Policy.model_validate_json(schedule["configuration"])
                if not policy.enabled or not approval(connection, schedule):
                    continue
                due = schedule["next_at"]
                if due is not None and now >= due:
                    connection.execute(
                        "INSERT OR IGNORE INTO maintenance_runs(id,host,schedule,opens,closes,phase,reason,updated) VALUES(?,?,?,?,?,'waiting','waiting',?)",
                        (
                            str(uuid.uuid4()),
                            schedule["host"],
                            schedule["id"],
                            due,
                            due + policy.window_minutes * 60,
                            now,
                        ),
                    )
                    # Coalesce missed windows into one recorded skip. Never run
                    # overdue maintenance immediately when the manager returns.
                    connection.execute(
                        "UPDATE maintenance_schedules SET next_at=? WHERE host=?",
                        (next_window(policy, now), schedule["host"]),
                    )
            runs = connection.execute(
                "SELECT * FROM maintenance_runs WHERE phase IN ('waiting','checking','maintaining') ORDER BY opens LIMIT 128"
            ).fetchall()
            for run in runs:
                self.advance(connection, run, now, probes)

    def advance(self, connection, run, now, probes):
        schedule = connection.execute(
            "SELECT * FROM maintenance_schedules WHERE host=?", (run["host"],)
        ).fetchone()
        operation = (
            connection.execute(
                "SELECT * FROM operations WHERE id=?", (run["operation"],)
            ).fetchone()
            if run["operation"]
            else None
        )
        if operation and operation["status"] in {"running", "unknown"}:
            if operation["status"] == "unknown":
                self.settle(connection, run, "attention", "outcome_unknown", now)
            return  # Admitted maintenance finishes even if the schedule is paused.
        if operation and operation["status"] in {
            "succeeded",
            "failed",
            "cancelled",
            "resolved_unknown",
        }:
            skipped = (
                operation["status"] == "cancelled"
                or json.loads(operation["result"] or "{}").get("window_skipped") is True
            )
            self.settle(
                connection,
                run,
                "skipped"
                if skipped
                else "succeeded"
                if operation["status"] == "succeeded"
                else "attention",
                "window_cancelled"
                if skipped
                else "completed"
                if operation["status"] == "succeeded"
                else "maintenance_failed",
                now,
            )
            return
        valid = bool(
            schedule
            and schedule["id"] == run["schedule"]
            and Policy.model_validate_json(schedule["configuration"]).enabled
            and approval(connection, schedule)
        )
        if not valid or now >= run["closes"]:
            reason = "missed_window" if valid else "approval_changed"
            cancel_queued(connection, run, now, reason)
            self.settle(connection, run, "skipped", reason, now)
            return
        if now < run["opens"]:
            return  # Backward wall-clock adjustment never opens a window early.
        host = connection.execute(
            "SELECT * FROM hosts WHERE id=?", (run["host"],)
        ).fetchone()
        if not host_ready(host, now):
            self.settle(connection, run, run["phase"], "host_unavailable", now)
            return
        if run["phase"] == "waiting":
            action, arguments = "refresh_security_updates", {}
        elif operation:
            return
        else:
            inspection = connection.execute(
                "SELECT * FROM operations WHERE id=?", (run["inspection"],)
            ).fetchone()
            if not inspection or inspection["status"] in {"queued", "running"}:
                return
            if inspection["status"] != "succeeded":
                self.settle(connection, run, "attention", "inspection_failed", now)
                return
            try:
                packages = Available.model_validate(
                    json.loads(inspection["result"]).get("data")
                )
                if (
                    not 0 <= now - packages.observed_at <= 120
                    or packages.index_freshness != "fresh"
                ):
                    raise ValueError("Stale package inspection")
            except ValueError:
                self.settle(connection, run, "attention", "inspection_stale", now)
                return
            if not packages.count and not packages.reboot_required:
                self.settle(connection, run, "succeeded", "no_updates", now)
                return
            action = "apply_security_updates" if packages.count else "reboot_host"
            arguments = {
                "maintenance_id": run["id"].replace("-", ""),
                "window": {"opens": run["opens"], "closes": run["closes"]},
            }
            if packages.count:
                arguments["package_fingerprint"] = packages.fingerprint
        try:
            result = self.store.submit(
                schedule["actor"],
                host["id"],
                action,
                arguments,
                f"schedule:{run['id']}:{action}",
                host["revision"],
                public_checks=probes,
                _connection=connection,
            )
        except Conflict:
            self.settle(connection, run, run["phase"], "host_busy", now)
            return
        except ValueError:
            self.settle(connection, run, "attention", "admission_failed", now)
            return
        column, phase = (
            ("inspection", "checking")
            if action == "refresh_security_updates"
            else ("operation", "maintaining")
        )
        connection.execute(
            f"UPDATE maintenance_runs SET {column}=?,phase=?,reason='running',updated=? WHERE id=?",
            (result["id"], phase, now, run["id"]),
        )


def claim_allowed(connection, operation, now):
    run = connection.execute(
        "SELECT * FROM maintenance_runs WHERE inspection=? OR operation=?",
        (operation["id"], operation["id"]),
    ).fetchone()
    if not run:
        return True
    schedule = connection.execute(
        "SELECT * FROM maintenance_schedules WHERE host=?", (run["host"],)
    ).fetchone()
    return bool(
        schedule
        and schedule["id"] == run["schedule"]
        and Policy.model_validate_json(schedule["configuration"]).enabled
        and approval(connection, schedule)
        and run["opens"] <= now < run["closes"]
    )
