"""SQLite-backed management state, independent from the production cluster."""

import hashlib
import json
import secrets
import sqlite3
import time
import uuid
from contextlib import contextmanager, nullcontext
from pathlib import Path

from .contracts import (
    CAPABILITIES,
    HOST_ROLES,
    RESULT_LIMIT,
    canonical,
    digest,
    validate,
)
from .resource_history import accumulate, metrics

SCHEMA = """
PRAGMA journal_mode=WAL;
CREATE TABLE IF NOT EXISTS operators (
 id TEXT PRIMARY KEY, name TEXT UNIQUE NOT NULL, password TEXT NOT NULL,
 version INTEGER NOT NULL DEFAULT 0, active INTEGER NOT NULL DEFAULT 1);
CREATE TABLE IF NOT EXISTS sessions (
 token TEXT PRIMARY KEY, operator_id TEXT NOT NULL, version INTEGER NOT NULL,
 expires REAL NOT NULL, verified REAL NOT NULL);
CREATE TABLE IF NOT EXISTS recovery_sessions (token TEXT PRIMARY KEY);
CREATE TABLE IF NOT EXISTS recovery_codes (
 operator_id TEXT NOT NULL, batch TEXT NOT NULL, digest TEXT NOT NULL,
 created REAL NOT NULL, active INTEGER NOT NULL DEFAULT 0, used INTEGER NOT NULL DEFAULT 0,
 PRIMARY KEY(operator_id,digest));
CREATE TABLE IF NOT EXISTS challenges (
 id TEXT PRIMARY KEY, operator_id TEXT NOT NULL, kind TEXT NOT NULL,
 value TEXT NOT NULL, expires REAL NOT NULL);
CREATE TABLE IF NOT EXISTS passkeys (
 id TEXT PRIMARY KEY, operator_id TEXT NOT NULL, public_key TEXT NOT NULL,
 sign_count INTEGER NOT NULL, name TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS hosts (
 id TEXT PRIMARY KEY, name TEXT NOT NULL, role TEXT NOT NULL, token TEXT NOT NULL,
 active INTEGER NOT NULL DEFAULT 1, seen REAL, revision TEXT, observation TEXT,
 capabilities TEXT NOT NULL DEFAULT '[]');
CREATE TABLE IF NOT EXISTS operations (
 id TEXT PRIMARY KEY, actor TEXT NOT NULL, host TEXT NOT NULL, action TEXT NOT NULL,
 arguments TEXT NOT NULL, fingerprint TEXT NOT NULL, request_key TEXT NOT NULL,
 expected_revision TEXT, status TEXT NOT NULL, created REAL NOT NULL, expires REAL NOT NULL,
 started REAL, heartbeat REAL, finished REAL, receipt TEXT, result TEXT,
 UNIQUE(actor, request_key));
CREATE INDEX IF NOT EXISTS operations_queue ON operations(host,status,created);
CREATE TABLE IF NOT EXISTS maintenance_checks (
 operation TEXT PRIMARY KEY REFERENCES operations(id), probes TEXT NOT NULL,
 received REAL, local_completed REAL);
CREATE TABLE IF NOT EXISTS audit (
 seq INTEGER PRIMARY KEY AUTOINCREMENT, at REAL NOT NULL, actor TEXT NOT NULL,
 action TEXT NOT NULL, target TEXT NOT NULL, details TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS attempts (key TEXT PRIMARY KEY, count INTEGER NOT NULL, until REAL NOT NULL);
CREATE TABLE IF NOT EXISTS resource_samples(host TEXT NOT NULL,bucket INTEGER NOT NULL,data TEXT NOT NULL,PRIMARY KEY(host,bucket));
CREATE TABLE IF NOT EXISTS resource_hours(host TEXT NOT NULL,bucket INTEGER NOT NULL,data TEXT NOT NULL,PRIMARY KEY(host,bucket));
CREATE TABLE IF NOT EXISTS secrets(name TEXT PRIMARY KEY,value TEXT NOT NULL,updated REAL NOT NULL);
CREATE TABLE IF NOT EXISTS monitor_state(id TEXT PRIMARY KEY,status TEXT NOT NULL,observed REAL NOT NULL,changed REAL NOT NULL,details TEXT NOT NULL,notified_status TEXT,notified REAL,notified_fingerprint TEXT);
CREATE TABLE IF NOT EXISTS maintenance(key TEXT PRIMARY KEY,value REAL NOT NULL);
CREATE TABLE IF NOT EXISTS maintenance_schedules (
 host TEXT PRIMARY KEY REFERENCES hosts(id), id TEXT UNIQUE NOT NULL,
 actor TEXT NOT NULL REFERENCES operators(id), actor_version INTEGER NOT NULL,
 configuration TEXT NOT NULL, updated REAL NOT NULL, next_at REAL,
 request_key TEXT NOT NULL, request_fingerprint TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS maintenance_runs (
 id TEXT PRIMARY KEY, host TEXT NOT NULL REFERENCES hosts(id), schedule TEXT NOT NULL,
 opens REAL NOT NULL, closes REAL NOT NULL, phase TEXT NOT NULL, reason TEXT NOT NULL,
 inspection TEXT REFERENCES operations(id), operation TEXT REFERENCES operations(id),
 updated REAL NOT NULL, UNIQUE(schedule,opens));
"""


def token_hash(token: str) -> str:
    return hashlib.sha256(token.encode()).hexdigest()


class Conflict(ValueError):
    pass


class Store:
    def __init__(self, path: str | Path, clock=time.time):
        self.path = str(path)
        self.clock = clock
        Path(path).parent.mkdir(parents=True, exist_ok=True, mode=0o700)
        with self.connect() as connection:
            connection.executescript(SCHEMA)
            connection.execute(
                "PRAGMA max_page_count=131072"
            )  # 512 MiB at SQLite's default 4 KiB page size.
            # Existing manager backups and installations retain their delivery
            # history. An old coarse status cannot prove which issue was sent.
            connection.execute("BEGIN IMMEDIATE")
            columns = {
                row["name"] for row in connection.execute("PRAGMA table_info(monitor_state)")
            }
            if "notified_fingerprint" not in columns:
                connection.execute(
                    "ALTER TABLE monitor_state ADD COLUMN notified_fingerprint TEXT"
                )

            if "accepted_at" not in columns:
                connection.execute(
                    "ALTER TABLE monitor_state ADD COLUMN accepted_at REAL"
                )

    @contextmanager
    def connect(self):
        connection = sqlite3.connect(self.path, timeout=5)
        connection.row_factory = sqlite3.Row
        connection.execute("PRAGMA foreign_keys=ON")
        connection.execute("PRAGMA journal_size_limit=16777216")
        connection.execute("PRAGMA wal_autocheckpoint=256")
        try:
            with connection:
                yield connection
        finally:
            connection.close()

    @staticmethod
    def audit(connection, actor, action, target, details=None):
        connection.execute(
            "INSERT INTO audit(at,actor,action,target,details) VALUES(?,?,?,?,?)",
            (time.time(), actor, action, target, canonical(details or {})),
        )

    def hosts(self):
        with self.connect() as connection:
            rows = connection.execute("SELECT * FROM hosts ORDER BY name").fetchall()
        return [
            {
                "id": r["id"],
                "name": r["name"],
                "role": r["role"],
                "active": bool(r["active"]),
                "last_seen": r["seen"],
                "online": r["seen"] is not None and 0 <= self.clock() - r["seen"] <= 90,
                "revision": r["revision"],
                "observation": json.loads(r["observation"] or "{}"),
                "capabilities": json.loads(r["capabilities"]),
            }
            for r in rows
        ]

    def register_host(self, actor, name, role):
        if role not in HOST_ROLES or not 1 <= len(name.strip()) <= 80:
            raise ValueError("Invalid host name or role")
        host_id, token = str(uuid.uuid4()), secrets.token_urlsafe(48)
        with self.connect() as connection:
            if (
                connection.execute(
                    "SELECT count(*) FROM hosts WHERE active=1"
                ).fetchone()[0]
                >= 64
            ):
                raise Conflict(
                    "Retire an unused host before registering more than 64 hosts"
                )
            connection.execute(
                "INSERT INTO hosts(id,name,role,token) VALUES(?,?,?,?)",
                (host_id, name.strip(), role, token_hash(token)),
            )
            self.audit(connection, actor, "host.registered", host_id)
        return {"id": host_id, "token": token}

    def authenticate_host(self, host_id, token):
        with self.connect() as connection:
            row = connection.execute(
                "SELECT * FROM hosts WHERE id=? AND active=1", (host_id,)
            ).fetchone()
        if row is None or not secrets.compare_digest(row["token"], token_hash(token)):
            raise PermissionError("Host authentication failed")
        return dict(row)

    def observe(self, host_id, revision, observation, capabilities):
        if not isinstance(revision, str) or len(revision) > 128:
            raise ValueError("Invalid host revision")
        encoded = canonical(observation)
        if len(encoded) > 131072:
            raise ValueError("Observation is too large")
        now = self.clock()
        with self.connect() as connection:
            connection.execute(
                "UPDATE hosts SET seen=?,revision=?,observation=?,capabilities=? WHERE id=?",
                (now, revision, encoded, canonical(capabilities), host_id),
            )
            observed = observation.get("observed_at")
            if type(observed) not in (int, float) or not 0 <= now - observed <= 120:
                # Liveness does not establish a fresh resource measurement.
                # Leave a gap instead of creating new samples from stale data.
                return
            bucket = int(observed // 30) * 30
            previous_sample = connection.execute(
                "SELECT data FROM resource_samples WHERE host=? AND bucket=?",
                (host_id, bucket),
            ).fetchone()
            if (
                previous_sample
                and json.loads(previous_sample[0]).get("observed_at", -1) >= observed
            ):
                return
            sample = {
                key: observation[key]
                for key in (
                    "observed_at",
                    "disk",
                    "memory",
                    "inodes",
                    "load",
                    "cpu",
                    "docker_disk",
                    "container_resources",
                    "services",
                    "service_probe",
                )
                if key in observation
            }
            connection.execute(
                "INSERT OR REPLACE INTO resource_samples VALUES(?,?,?)",
                (host_id, bucket, canonical(sample)),
            )
            # Hourly worst-resource sample keeps capacity regressions visible.
            hour = int(observed // 3600) * 3600
            old = connection.execute(
                "SELECT data FROM resource_hours WHERE host=? AND bucket=?",
                (host_id, hour),
            ).fetchone()
            aggregate = json.loads(old[0]) if old else {}
            for resource, fields in {
                "disk": ("free", "total"),
                "memory": ("MemAvailable", "MemTotal"),
                "inodes": ("free", "total"),
            }.items():
                if resource in sample:
                    previous = aggregate.get(resource, {})
                    aggregate[resource] = {
                        field: min(previous.get(field, value), value)
                        if field in {"free", "MemAvailable"}
                        else value
                        for field, value in sample[resource].items()
                        if field in fields
                    }
            connection.execute(
                "INSERT OR REPLACE INTO resource_hours VALUES(?,?,?)",
                (host_id, hour, canonical(aggregate)),
            )
            # Ratios are calculated from one observation, before aggregation.
            # Do not combine yesterday's capacity with today's free space, or
            # count a cached Docker scan as a new measurement on every heartbeat.
            metric_hours = {}
            for name, (measured, value) in metrics(sample).items():
                metric_hour = int(measured // 3600) * 3600
                metric_hours.setdefault(metric_hour, {})[name] = (measured, value)
            for metric_hour, readings in metric_hours.items():
                row = connection.execute(
                    "SELECT data FROM resource_hours WHERE host=? AND bucket=?",
                    (host_id, metric_hour),
                ).fetchone()
                values = json.loads(row[0]) if row else {}
                peaks = values.setdefault("metrics", {})
                for name, (measured, value) in readings.items():
                    peaks[name] = accumulate(peaks.get(name), measured, value)
                connection.execute(
                    "INSERT OR REPLACE INTO resource_hours VALUES(?,?,?)",
                    (host_id, metric_hour, canonical(values)),
                )

    def maintain(self):
        now = self.clock()
        with self.connect() as connection:
            # Withdraw only work that was never claimed. An old executor's
            # running/unknown receipt must retain its actual uncertain outcome.
            for row in connection.execute(
                "SELECT id FROM operations WHERE status='queued' AND action IN "
                "('sync_certificates','renew_certificates','runner_maintenance')"
            ).fetchall():
                connection.execute(
                    "UPDATE operations SET status='cancelled',finished=?,result=? WHERE id=?",
                    (
                        now,
                        canonical(
                            {"message": "This capability was removed before execution"}
                        ),
                        row["id"],
                    ),
                )
                self.audit(connection, "system", "operation.cancelled", row["id"])
            connection.execute("DELETE FROM sessions WHERE expires<?", (now,))
            connection.execute(
                "DELETE FROM recovery_sessions WHERE token NOT IN (SELECT token FROM sessions)"
            )
            connection.execute("DELETE FROM challenges WHERE expires<?", (now,))
            connection.execute("DELETE FROM attempts WHERE until<?", (now,))
            connection.execute(
                "DELETE FROM resource_samples WHERE bucket<?", (now - 86400,)
            )
            connection.execute(
                "DELETE FROM resource_hours WHERE bucket<?", (now - 30 * 86400,)
            )
            connection.execute(
                "DELETE FROM maintenance_runs WHERE phase IN ('succeeded','skipped','attention') AND opens<?",
                (now - 90 * 86400,),
            )
            for table, column, limit in (
                ("resource_samples", "bucket", 100000),
                ("resource_hours", "bucket", 50000),
                ("audit", "seq", 100000),
            ):
                connection.execute(
                    f"DELETE FROM {table} WHERE rowid IN (SELECT rowid FROM {table} ORDER BY {column} DESC LIMIT -1 OFFSET ?)",
                    (limit,),
                )
            # Keep small idempotency receipts forever; bound large terminal outputs.
            connection.execute(
                "UPDATE operations SET result=? WHERE status IN ('succeeded','failed','cancelled','resolved_unknown') AND created<? AND length(result)>512",
                (
                    canonical(
                        {
                            "message": "Detailed output expired after 30 days; execution receipt retained"
                        }
                    ),
                    now - 30 * 86400,
                ),
            )
            connection.execute(
                "INSERT OR REPLACE INTO maintenance VALUES('retention',?)", (now,)
            )

    def samples(self, host_id, hourly=False):
        table = "resource_hours" if hourly else "resource_samples"
        with self.connect() as connection:
            return [
                {"at": row["bucket"], **json.loads(row["data"])}
                for row in connection.execute(
                    f"SELECT bucket,data FROM {table} WHERE host=? ORDER BY bucket DESC LIMIT 2880",
                    (host_id,),
                ).fetchall()
            ][::-1]

    def submit(
        self,
        actor,
        host_id,
        action,
        arguments,
        request_key,
        expected_revision,
        *,
        public_checks=None,
        _connection=None,
    ):
        if not 8 <= len(request_key) <= 128:
            raise ValueError("An idempotency key is required")
        now = self.clock()
        with (
            self.connect()
            if _connection is None
            else nullcontext(_connection) as connection
        ):
            if _connection is None:
                connection.execute("BEGIN IMMEDIATE")
            host = connection.execute(
                "SELECT * FROM hosts WHERE id=?", (host_id,)
            ).fetchone()
            if host is None:
                raise ValueError("Host is unavailable")
            arguments = validate(action, arguments, host["role"])
            fingerprint = digest([host_id, action, arguments, expected_revision])
            old = connection.execute(
                "SELECT * FROM operations WHERE actor=? AND request_key=?",
                (actor, request_key),
            ).fetchone()
            if old:
                if old["fingerprint"] != fingerprint:
                    raise Conflict("Idempotency key belongs to a different request")
                return self.public_operation(old)
            if not host["active"]:
                raise ValueError("Host is unavailable")
            if host["seen"] is None or not 0 <= now - host["seen"] <= 90:
                raise Conflict("Host heartbeat is stale")
            if action not in json.loads(host["capabilities"]):
                raise Conflict("This host has not enabled the action")
            if CAPABILITIES[action].disruptive and (
                not expected_revision or expected_revision != host["revision"]
            ):
                raise Conflict("Host state changed; refresh before confirming")
            unfinished = connection.execute(
                "SELECT status FROM operations WHERE host=? AND status IN ('queued','running','unknown')",
                (host_id,),
            ).fetchall()
            if any(row["status"] != "unknown" for row in unfinished) or (
                unfinished
                and action
                not in {
                    "diagnostics",
                    "logs",
                    "search_logs",
                    "database",
                    "database_policies",
                    "configuration",
                    "operations_configuration",
                    "pool_budget",
                    "reconcile",
                    "restore_configuration",
                    "host_maintenance",
                    "security_updates",
                    "resume_host_maintenance",
                }
            ):
                raise Conflict("Host already has an unfinished operation")
            operation_id = str(uuid.uuid4())
            checks = None
            if action == "apply_security_updates":
                from .security_updates import Available

                inspection = connection.execute(
                    "SELECT status,result FROM operations WHERE host=? AND action IN ('security_updates','refresh_security_updates') ORDER BY created DESC,rowid DESC LIMIT 1",
                    (host_id,),
                ).fetchone()
                if not inspection or inspection["status"] != "succeeded":
                    raise ValueError(
                        "Inspect security packages successfully before installation"
                    )
                packages = Available.model_validate(
                    json.loads(inspection["result"]).get("data")
                )
                if (
                    not packages.count
                    or packages.fingerprint != arguments["package_fingerprint"]
                    or not 0 <= now - packages.observed_at <= 120
                    or packages.index_freshness != "fresh"
                    or not 0 <= now - packages.index_refreshed_at <= 21600
                ):
                    raise ValueError(
                        "Review a fresh package inspection before installation"
                    )
            if action in {
                "restart_database",
                "reboot_host",
                "apply_security_updates",
                "resume_host_maintenance",
            }:
                from .maintenance_checks import admission

                checks = admission(host, action, arguments, public_checks)
            connection.execute(
                """INSERT INTO operations
                (id,actor,host,action,arguments,fingerprint,request_key,expected_revision,status,created,expires)
                VALUES(?,?,?,?,?,?,?,?, 'queued',?,?)""",
                (
                    operation_id,
                    actor,
                    host_id,
                    action,
                    canonical(arguments),
                    fingerprint,
                    request_key,
                    expected_revision,
                    now,
                    now + 300,
                ),
            )
            if checks is not None:
                connection.execute(
                    "INSERT INTO maintenance_checks(operation,probes) VALUES(?,?)",
                    (operation_id, canonical(checks)),
                )
            self.audit(
                connection,
                actor,
                "operation.requested",
                operation_id,
                {"action": action, "host": host_id},
            )
            return self.public_operation(
                connection.execute(
                    "SELECT * FROM operations WHERE id=?", (operation_id,)
                ).fetchone()
            )

    def request_operation(self, actor, request_key):
        with self.connect() as connection:
            row = connection.execute(
                "SELECT * FROM operations WHERE actor=? AND request_key=?",
                (actor, request_key),
            ).fetchone()
            return self.public_operation(row) if row else None

    def withdraw(
        self, actor, host_id, action, arguments, request_key, expected_revision
    ):
        """Cancel admission durably, including a submit still in transit."""
        if not 8 <= len(request_key) <= 128:
            raise ValueError("An idempotency key is required")
        now = self.clock()
        with self.connect() as connection:
            connection.execute("BEGIN IMMEDIATE")
            host = connection.execute(
                "SELECT * FROM hosts WHERE id=?", (host_id,)
            ).fetchone()
            if host is None:
                raise ValueError("Host is unavailable")
            arguments = validate(action, arguments, host["role"])
            fingerprint = digest([host_id, action, arguments, expected_revision])
            row = connection.execute(
                "SELECT * FROM operations WHERE actor=? AND request_key=?",
                (actor, request_key),
            ).fetchone()
            if row and row["fingerprint"] != fingerprint:
                raise Conflict("Idempotency key belongs to a different request")
            if row is None:
                operation_id = str(uuid.uuid4())
                connection.execute(
                    """INSERT INTO operations
                    (id,actor,host,action,arguments,fingerprint,request_key,expected_revision,status,created,expires,finished)
                    VALUES(?,?,?,?,?,?,?,?,'cancelled',?,?,?)""",
                    (
                        operation_id,
                        actor,
                        host_id,
                        action,
                        canonical(arguments),
                        fingerprint,
                        request_key,
                        expected_revision,
                        now,
                        now,
                        now,
                    ),
                )
            else:
                operation_id = row["id"]
                # The host may already own the operation. Return its real state;
                # never interrupt a mutation or replace an unknown outcome.
                if row["status"] != "queued":
                    return self.public_operation(row)
                connection.execute(
                    "UPDATE operations SET status='cancelled',finished=? WHERE id=?",
                    (now, operation_id),
                )
            self.audit(connection, actor, "operation.withdrawn", operation_id)
            return self.public_operation(
                connection.execute(
                    "SELECT * FROM operations WHERE id=?", (operation_id,)
                ).fetchone()
            )

    def claim(self, host_id):
        now = self.clock()
        with self.connect() as connection:
            connection.execute("BEGIN IMMEDIATE")
            connection.execute(
                "UPDATE operations SET status='failed',finished=?,result=? WHERE host=? AND status='queued' AND expires<?",
                (
                    now,
                    canonical({"message": "Request expired before execution"}),
                    host_id,
                    now,
                ),
            )
            row = connection.execute(
                "SELECT * FROM operations WHERE host=? AND status='running' ORDER BY created LIMIT 1",
                (host_id,),
            ).fetchone()
            if row:
                # Redeliver the same identity for local receipt reconciliation, never a new execution.
                return dict(row)
            row = connection.execute(
                "SELECT * FROM operations WHERE host=? AND status='queued' ORDER BY created LIMIT 1",
                (host_id,),
            ).fetchone()
            if not row:
                unknown = connection.execute(
                    "SELECT * FROM operations WHERE host=? AND status='unknown' ORDER BY created LIMIT 1",
                    (host_id,),
                ).fetchone()
                return dict(unknown) if unknown else None
            from .scheduling import claim_allowed

            if not claim_allowed(connection, row, now):
                connection.execute(
                    "UPDATE operations SET status='cancelled',finished=?,result=? WHERE id=?",
                    (
                        now,
                        canonical(
                            {
                                "message": "Scheduled maintenance authorization expired before execution"
                            }
                        ),
                        row["id"],
                    ),
                )
                return None
            receipt = secrets.token_urlsafe(32)
            connection.execute(
                "UPDATE operations SET status='running',started=?,heartbeat=?,receipt=? WHERE id=?",
                (now, now, receipt, row["id"]),
            )
            self.audit(connection, host_id, "operation.started", row["id"])
            return dict(
                connection.execute(
                    "SELECT * FROM operations WHERE id=?", (row["id"],)
                ).fetchone()
            )

    def complete(self, host_id, operation_id, receipt, status, result):
        if (
            status not in {"succeeded", "failed", "unknown", "running"}
            or len(canonical(result)) > RESULT_LIMIT
        ):
            raise ValueError("Invalid operation result")
        with self.connect() as connection:
            connection.execute("BEGIN IMMEDIATE")
            row = connection.execute(
                "SELECT * FROM operations WHERE id=? AND host=?",
                (operation_id, host_id),
            ).fetchone()
            if (
                row is None
                or not row["receipt"]
                or not secrets.compare_digest(row["receipt"], receipt)
            ):
                raise PermissionError("Invalid execution receipt")
            if row["status"] in {
                "succeeded",
                "failed",
                "cancelled",
                "resolved_unknown",
            }:
                return  # A late heartbeat or repeated ACK cannot overwrite a terminal result.
            from .contracts import sanitize

            if (
                row["action"] in {"security_updates", "refresh_security_updates"}
                and status == "succeeded"
            ):
                from .security_updates import clean_result

                result = clean_result(result)
            else:
                result = sanitize(result)
            if row["action"] in {
                "restart_database",
                "reboot_host",
                "apply_security_updates",
                "resume_host_maintenance",
            }:
                if status == "succeeded":
                    from .maintenance_checks import complete

                    status, result = complete(connection, row, result, self.clock())
                elif (
                    status == "running"
                    and connection.execute(
                        "SELECT 1 FROM maintenance_checks WHERE operation=? AND received IS NOT NULL",
                        (operation_id,),
                    ).fetchone()
                ):
                    return  # A late worker heartbeat cannot erase local completion evidence.
            connection.execute(
                "UPDATE operations SET status=?,heartbeat=?,finished=?,result=? WHERE id=?",
                (
                    status,
                    self.clock(),
                    self.clock() if status in {"succeeded", "failed"} else None,
                    canonical(result),
                    operation_id,
                ),
            )
            if status != "running":
                self.audit(connection, host_id, "operation." + status, operation_id)
            if status == "succeeded" and row["action"] == "resume_host_maintenance":
                maintenance_id = json.loads(row["arguments"])["maintenance_id"]
                for unresolved in connection.execute(
                    "SELECT id,arguments,result FROM operations WHERE host=? AND status='unknown' "
                    "AND action IN ('reboot_host','apply_security_updates','resume_host_maintenance','restart_database') AND created<?",
                    (host_id, row["created"]),
                ).fetchall():
                    # Initial requests also carry a start window or package
                    # fingerprint. Recovery binds to their durable receipt ID.
                    if (
                        json.loads(unresolved["arguments"]).get("maintenance_id")
                        != maintenance_id
                    ):
                        continue
                    evidence = json.loads(unresolved["result"] or "{}")
                    evidence.update(
                        recovery_operation=operation_id,
                        recovery_note="Original outcome unknown; saved host maintenance recovered and public checks passed",
                    )
                    connection.execute(
                        "UPDATE operations SET status='resolved_unknown',finished=?,result=? WHERE id=?",
                        (self.clock(), canonical(evidence), unresolved["id"]),
                    )
                    self.audit(
                        connection,
                        host_id,
                        "operation.reconciled",
                        unresolved["id"],
                        {"recovery_operation": operation_id},
                    )
            if (
                status == "succeeded"
                and row["action"] == "database"
                and isinstance(result.get("data"), dict)
                and isinstance(result["data"].get("summary"), dict)
                and result["data"].get("host_revision")
                == connection.execute(
                    "SELECT revision FROM hosts WHERE id=?", (host_id,)
                ).fetchone()[0]
            ):
                # A new inspection allows a new, explicit decision. It does not
                # retroactively prove whether an uncertain signal was delivered.
                # Never clear unrelated unknown host operations this way.
                for unresolved in connection.execute(
                    "SELECT id,result FROM operations WHERE host=? AND status='unknown' "
                    "AND action IN ('cancel_database_query','terminate_database_session') AND created<?",
                    (host_id, row["created"]),
                ).fetchall():
                    evidence = json.loads(unresolved["result"] or "{}")
                    evidence.update(
                        recovery_operation=operation_id,
                        recovery_note="Original signal outcome unknown; database inspected again for a new operator decision",
                    )
                    connection.execute(
                        "UPDATE operations SET status='resolved_unknown',finished=?,result=? WHERE id=?",
                        (self.clock(), canonical(evidence), unresolved["id"]),
                    )
                    self.audit(
                        connection,
                        host_id,
                        "operation.reconciled",
                        unresolved["id"],
                        {"recovery_operation": operation_id},
                    )
            if status == "succeeded" and row["action"] == "database_policies":
                from .database_policies import parse_reviewed

                data = result.get("data") or {}
                try:
                    # Reject incomplete/unavailable reports before releasing an
                    # unknown repair for a new, explicitly reviewed decision.
                    parsed = parse_reviewed(data)
                    fresh = all(
                        0 <= self.clock() - parsed[key] <= 60
                        for key in ("observed_at", "inspected_at")
                    )
                except (ValueError, TypeError, KeyError):
                    fresh = False
                if (
                    fresh
                    and data.get("host_revision")
                    == connection.execute(
                        "SELECT revision FROM hosts WHERE id=?", (host_id,)
                    ).fetchone()[0]
                ):
                    for unresolved in connection.execute(
                        "SELECT id,result FROM operations WHERE host=? AND status='unknown' "
                        "AND action='repair_database_policy' AND created<?",
                        (host_id, row["created"]),
                    ).fetchall():
                        evidence = json.loads(unresolved["result"] or "{}")
                        evidence.update(
                            recovery_operation=operation_id,
                            recovery_note="Original policy repair outcome unknown; fresh policy inspection permits a new reviewed decision",
                        )
                        connection.execute(
                            "UPDATE operations SET status='resolved_unknown',finished=?,result=? WHERE id=?",
                            (self.clock(), canonical(evidence), unresolved["id"]),
                        )
                        self.audit(
                            connection,
                            host_id,
                            "operation.reconciled",
                            unresolved["id"],
                            {"recovery_operation": operation_id},
                        )
            # A long deployment proves liveness; samples retain observed_at.
            connection.execute(
                "UPDATE hosts SET seen=? WHERE id=?", (self.clock(), host_id)
            )
            if status == "succeeded" and row["action"] in {
                "reconcile",
                "restore_configuration",
            }:
                # The original outcome stays explicitly unknown in its result; a
                # successful guarded deployment establishes a usable current state.
                for unresolved in connection.execute(
                    "SELECT id,result FROM operations WHERE host=? AND status='unknown' AND id<>? "
                    "AND action NOT IN ('reboot_host','apply_security_updates','resume_host_maintenance','restart_database','repair_database_policy')",
                    (host_id, operation_id),
                ).fetchall():
                    evidence = json.loads(unresolved["result"] or "{}")
                    evidence.update(
                        recovery_operation=operation_id,
                        recovery_note="Original outcome unknown; current release recovered by a later operation",
                    )
                    connection.execute(
                        "UPDATE operations SET status='resolved_unknown',finished=?,result=? WHERE id=?",
                        (self.clock(), canonical(evidence), unresolved["id"]),
                    )
                    self.audit(
                        connection,
                        host_id,
                        "operation.reconciled",
                        unresolved["id"],
                        {"recovery_operation": operation_id},
                    )

    def cancel(self, actor, operation_id):
        with self.connect() as connection:
            cursor = connection.execute(
                "UPDATE operations SET status='cancelled',finished=? WHERE id=? AND status='queued'",
                (self.clock(), operation_id),
            )
            if cursor.rowcount != 1:
                raise Conflict("Only queued operations can be cancelled")
            self.audit(connection, actor, "operation.cancelled", operation_id)

    def operations(self, before=None):
        with self.connect() as connection:
            # A silent executor is unknown, never automatically retryable.
            connection.execute(
                "UPDATE operations SET status='unknown' WHERE status='running' AND heartbeat<?",
                (self.clock() - 120,),
            )
            rows = connection.execute(
                "SELECT * FROM operations WHERE created<? ORDER BY created DESC LIMIT 100",
                (before or self.clock() + 1,),
            ).fetchall()
        return [self.public_operation(row) for row in rows]

    @staticmethod
    def public_operation(row):
        result = dict(row)
        for key in ("receipt", "fingerprint", "request_key"):
            result.pop(key, None)
        result["arguments"] = json.loads(result["arguments"])
        result["result"] = json.loads(result["result"] or "{}")
        return result
