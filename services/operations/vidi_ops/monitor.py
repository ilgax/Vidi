"""Independent probes and durable notification state, without Core/FCM/PostgreSQL."""

import ipaddress
import json
import socket
from urllib.parse import urlsplit

import httpx

from .auto_reboot import STATE_KEY as AUTO_REBOOT_KEY
from .auto_reboot import AutoReboot
from .contracts import canonical, digest
from .health_projection import host_checks
from .management_backup import backup_health


def public_url(value, *, resolve=False):
    parts = urlsplit(value)
    if (
        parts.scheme != "https"
        or not parts.hostname
        or parts.username
        or parts.password
        or parts.fragment
        or parts.port not in (None, 443)
        or len(value) > 2000
    ):
        raise ValueError("Expected a public HTTPS endpoint")
    if resolve:
        addresses = socket.getaddrinfo(parts.hostname, 443, type=socket.SOCK_STREAM)
        if not addresses or any(
            not ipaddress.ip_address(item[4][0]).is_global for item in addresses
        ):
            raise ValueError("Endpoint must resolve to public addresses")
    return value


def validate_probes(probes):
    if not isinstance(probes, list) or len(probes) > 5:
        raise ValueError("Configure at most five public probes")
    result = []
    for probe in probes:
        if (
            not isinstance(probe, dict)
            or set(probe) != {"name", "url"}
            or not isinstance(probe["name"], str)
            or not 1 <= len(probe["name"]) <= 80
        ):
            raise ValueError("Invalid public probe")
        result.append({"name": probe["name"], "url": public_url(probe["url"])})
        if urlsplit(probe["url"]).query:
            raise ValueError("Health endpoints cannot contain query credentials")
    return result


def notification_fingerprint(status, details):
    # Failure identities are stable across measurement timestamps, display-name
    # changes and response diagnostics. A different probe is a different subject.
    return digest(
        [status, sorted(set(details.get("issues", []))), details.get("configuration")]
    )


class Monitor:
    def __init__(self, store, vault, client=None, resolve=True):
        self.store, self.vault = store, vault
        self.client = client or httpx.Client(
            timeout=8, follow_redirects=False, trust_env=False
        )
        self.resolve = resolve

    def status(self):
        with self.store.connect() as connection:
            return [
                {
                    **dict(row),
                    "details": json.loads(row["details"]),
                    "notification_accepted": row["accepted_at"] is not None
                    and row["notified_fingerprint"]
                    == notification_fingerprint(
                        row["status"], json.loads(row["details"])
                    ),
                }
                for row in connection.execute("SELECT * FROM monitor_state ORDER BY id")
            ]

    def record(self, key, status, details):
        now = self.store.clock()
        with self.store.connect() as connection:
            connection.execute("BEGIN IMMEDIATE")
            old = connection.execute(
                "SELECT * FROM monitor_state WHERE id=?", (key,)
            ).fetchone()
            old_details = json.loads(old["details"]) if old else {}
            changed_state = not old or notification_fingerprint(
                old["status"], old_details
            ) != notification_fingerprint(status, details)
            changed = now if changed_state else old["changed"]
            connection.execute(
                "INSERT INTO monitor_state(id,status,observed,changed,details) VALUES(?,?,?,?,?) ON CONFLICT(id) DO UPDATE SET status=excluded.status,observed=excluded.observed,changed=excluded.changed,details=excluded.details",
                (key, status, now, changed, canonical(details)),
            )
            if old and old_details.get("configuration") != details.get("configuration"):
                # Index-based public-check IDs must not transfer an old endpoint's
                # failure, recovery or retry cooldown to its replacement.
                connection.execute(
                    "UPDATE monitor_state SET notified_status=NULL,notified=NULL,"
                    "notified_fingerprint=NULL,accepted_at=NULL WHERE id=?",
                    (key,),
                )
            if old and changed_state:
                self.store.audit(connection, "monitor", "health." + status, key)

    def once(self):
        self.store.maintain()
        backup = backup_health(self.store.path, self.store.clock())
        self.record(
            "system:management-backup",
            "attention" if backup["issues"] else "healthy",
            backup,
        )
        for host in self.store.hosts():
            if not host["active"]:
                self.record("host:" + host["id"], "retired", {"name": host["name"]})
                continue
            observation = host["observation"]
            issues = []
            if not host["online"]:
                issues.append("executor_heartbeat_missing")
            elif not 0 <= self.store.clock() - observation.get("observed_at", 0) <= 120:
                issues.append("resource_observation_stale")
            else:
                for check in host_checks(host, self.store.clock()):
                    if check["kind"] == "capacity" and check["status"] == "failure":
                        issues.append(check["key"] + "_pressure")
                if observation.get("recovery_required"):
                    issues.append("deployment_recovery_required")
                if host["role"] == "verifier":
                    verification = observation.get("backup_verification") or {}
                    latest = verification.get("latest") or {}
                    success = verification.get("last_success") or {}
                    if not verification.get("available"):
                        issues.append("backup_verification_unavailable")
                    elif latest.get("status") == "failed":
                        issues.append("backup_verification_failed")
                    elif (
                        latest.get("status") == "running"
                        and self.store.clock() - latest.get("started_at", 0) > 4 * 3600
                    ):
                        issues.append("backup_verification_interrupted")
                    # The existing verifier schedule is weekly, with a one-day grace.
                    if (
                        not success.get("completed_at")
                        or not 0
                        <= self.store.clock() - (success.get("completed_at") or 0)
                        <= 8 * 86400
                    ):
                        issues.append("backup_verification_stale")
                if host["role"] == "production":
                    maintenance = observation.get("host_maintenance") or {}
                    if maintenance.get("receipt_unavailable"):
                        issues.append("host_maintenance_receipt_unavailable")
                    elif (maintenance.get("current") or {}).get(
                        "stage"
                    ) == "recovery_required":
                        issues.append("host_maintenance_recovery_required")
                    if (
                        observation.get("service_probe") != "ok"
                        or len(observation.get("services", [])) < 6
                    ):
                        issues.append("service_observation_unavailable")
                    for service in observation.get("services", []):
                        if (
                            service.get("State")
                            and service["State"] != "running"
                            or service.get("Health") == "unhealthy"
                        ):
                            issues.append("service_failed:" + service["Service"])
                        elif (
                            service.get("State") != "running"
                            or service.get("Health") != "healthy"
                        ):
                            issues.append(
                                "service_observation_unavailable:" + service["Service"]
                            )
                for timer in observation.get("timers", []):
                    if not timer["available"] or "ActiveState=active" not in timer.get(
                        "status", ""
                    ):
                        issues.append("timer_inactive:" + timer["name"])
                    elif timer.get("ready") is False:
                        issues.append("timer_configuration_drift:" + timer["name"])
                    if timer.get("service_state") == "failed":
                        issues.append("timer_job_failed:" + timer["name"])
            self.record(
                "host:" + host["id"],
                "attention" if issues else "healthy",
                {"name": host["name"], "issues": issues},
            )
        configured = json.loads(self.vault.get("public_probes") or "[]")
        current = set()
        for number, probe in enumerate(configured):
            key = "probe:" + str(number)
            current.add(key)
            try:
                public_url(probe["url"], resolve=self.resolve)
                # Never retain response bodies, cookies, redirects or signed URLs.
                with self.client.stream("GET", probe["url"]) as response:
                    status = "healthy" if response.status_code == 200 else "attention"
                    details = {
                        "name": probe["name"],
                        "http_status": response.status_code,
                    }
            except (ValueError, OSError, httpx.HTTPError):
                status, details = (
                    "attention",
                    {"name": probe["name"], "failure": "public_probe_unavailable"},
                )
            self.record(key, status, {**details, "configuration": digest(probe)})
        with self.store.connect() as connection:
            for row in connection.execute(
                "SELECT id FROM monitor_state WHERE id LIKE 'probe:%'"
            ).fetchall():
                if row["id"] not in current:
                    connection.execute(
                        "DELETE FROM monitor_state WHERE id=?", (row["id"],)
                    )
        self.auto_reboot()
        self.notify()

    def auto_reboot(self):
        rows = {item["id"]: item for item in self.status()}
        probes = [item for key, item in rows.items() if key.startswith("probe:")]
        previous = rows.get(AUTO_REBOOT_KEY, {}).get("details", {})
        result = AutoReboot(self.store, self.vault, self.client).run(
            self.record, self.store.hosts(), probes, previous
        )
        if result is False and AUTO_REBOOT_KEY in rows:
            # Disabled or unconfigured: no stale state or notification remains.
            with self.store.connect() as connection:
                connection.execute(
                    "DELETE FROM monitor_state WHERE id=?", (AUTO_REBOOT_KEY,)
                )

    def notify(self):
        endpoint = self.vault.get("outage_webhook")
        if not endpoint:
            return
        attempted = 0
        for item in self.status():
            fingerprint = notification_fingerprint(item["status"], item["details"])
            if (
                item["status"] == "retired"
                or fingerprint == item["notified_fingerprint"]
                or (item["status"] == "healthy" and item["notified_status"] is None)
            ):
                continue
            # Debounce both failures and recovery; leave unchanged state quiet.
            now = self.store.clock()
            if now - item["changed"] < 60 or (
                item["notified"] and now - item["notified"] < 300
            ):
                continue
            succeeded = False
            if attempted >= 5:
                break
            attempted += 1
            try:
                public_url(endpoint, resolve=self.resolve)
                with self.client.stream(
                    "POST",
                    endpoint,
                    json={
                        "source": "vidi-operations",
                        "id": item["id"],
                        "status": item["status"],
                        "changed_at": item["changed"],
                        "details": item["details"],
                    },
                ) as response:
                    succeeded = 200 <= response.status_code < 300
            except (ValueError, OSError, httpx.HTTPError):
                pass
            with self.store.connect() as connection:
                connection.execute("BEGIN IMMEDIATE")
                current = connection.execute(
                    "SELECT details FROM monitor_state WHERE id=?", (item["id"],)
                ).fetchone()
                if current and json.loads(current["details"]).get(
                    "configuration"
                ) == item["details"].get("configuration"):
                    # A network response acknowledges only the state actually
                    # sent, even if a newer observation arrived in the meantime.
                    connection.execute(
                        "UPDATE monitor_state SET notified=?,"
                        "accepted_at=CASE WHEN ? THEN ? ELSE accepted_at END,"
                        "notified_status=CASE WHEN ? THEN ? ELSE notified_status END,"
                        "notified_fingerprint=CASE WHEN ? THEN ? ELSE notified_fingerprint END "
                        "WHERE id=?",
                        (
                            now,
                            succeeded,
                            now,
                            succeeded,
                            item["status"],
                            succeeded,
                            fingerprint,
                            item["id"],
                        ),
                    )
                self.store.audit(
                    connection,
                    "monitor",
                    "notification.accepted" if succeeded else "notification.failed",
                    item["id"],
                )

    def close(self):
        self.client.close()
