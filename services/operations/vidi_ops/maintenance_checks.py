"""Independent return-to-service evidence for host maintenance."""

import json

from .contracts import SERVICES, digest
from .monitor import validate_probes
from .observations import MaintenanceCurrent

PUBLIC_WAIT = 600


def admission(host, action, arguments, probes):
    observed = json.loads(host["observation"] or "{}").get("host_maintenance") or {}
    current = observed.get("current") or {}
    if observed.get("receipt_unavailable"):
        raise ValueError(
            "Maintenance receipt is unavailable; host recovery needs review"
        )
    if action in {"reboot_host", "apply_security_updates", "restart_database"}:
        if current.get("package_cleanup") == "unavailable":
            raise ValueError(
                "Retry maintenance recovery to finish package cleanup first"
            )
        if current and current.get("stage") != "ready":
            raise ValueError(
                "Recover the current maintenance before requesting another interruption"
            )
        if action == "apply_security_updates" and not observed.get("supported"):
            raise ValueError("Ubuntu maintenance is unavailable")
    elif current.get("id") != arguments["maintenance_id"]:
        raise ValueError("No matching host maintenance to recover")
    if observed.get("update_coordination") != "ready":
        raise ValueError("Ubuntu update coordination is not ready for maintenance")
    checks = validate_probes(probes or [])
    if not checks:
        raise ValueError(
            "Configure independent public health checks under Monitoring before host maintenance"
        )
    return [
        {"key": f"probe:{index}", "configuration": digest(probe)}
        for index, probe in enumerate(checks)
    ]


def complete(connection, row, result, now):
    """Use server receive times so an old green probe cannot prove recovery."""
    check = connection.execute(
        "SELECT * FROM maintenance_checks WHERE operation=?", (row["id"],)
    ).fetchone()
    if not isinstance(result.get("data"), dict) or not isinstance(
        result["data"].get("maintenance"), dict
    ):
        raise ValueError("Maintenance completion requires a local receipt")  # noqa: TRY004 - public validation contract
    data = result["data"]["maintenance"]
    # Reuse the positive public receipt schema; host-only identities stay local.
    parsed = MaintenanceCurrent.model_validate({"created": row["created"], **data})
    if (
        parsed.id != json.loads(row["arguments"])["maintenance_id"]
        or parsed.stage != "ready"
        or parsed.local_completed_at is None
        or check is None
        or (
            row["action"] in {"reboot_host", "apply_security_updates"}
            and not parsed.reboot_confirmed
        )
        or (
            row["action"] == "restart_database"
            and (
                parsed.kind != "database_restart"
                or not parsed.database_restart_confirmed
            )
        )
        or (
            row["action"] == "apply_security_updates"
            and (
                parsed.kind != "security_updates"
                or parsed.package_stage != "installed"
                or not parsed.package_count
            )
        )
    ):
        raise ValueError(
            "Maintenance completion lacks matching local recovery evidence"
        )
    if check["received"] is None:
        connection.execute(
            "UPDATE maintenance_checks SET received=?,local_completed=? WHERE operation=?",
            (now, parsed.local_completed_at, row["id"]),
        )
        received = now
    else:
        received = check["received"]
        if parsed.local_completed_at != check["local_completed"]:
            raise ValueError("Maintenance completion changed after local recovery")
    host = connection.execute(
        "SELECT * FROM hosts WHERE id=?", (row["host"],)
    ).fetchone()
    observation = json.loads(host["observation"] or "{}")
    current = (observation.get("host_maintenance") or {}).get("current") or {}
    local_healthy = bool(
        host["active"]
        and host["seen"] is not None
        and host["seen"] > received
        and 0 <= now - host["seen"] <= 90
        and parsed.local_completed_at <= observation.get("observed_at", 0) <= now + 30
        and current.get("id") == parsed.id
        and current.get("stage") == "ready"
        and current.get("local_completed_at") == parsed.local_completed_at
        and current.get("kind", "reboot") == parsed.kind
        and current.get("database_restart_confirmed", False)
        == parsed.database_restart_confirmed
        and current.get("package_stage") == parsed.package_stage
        and current.get("package_count") == parsed.package_count
        and observation.get("service_probe") == "ok"
        and observation.get("release") == parsed.release
        and (observation.get("releases") or {}).get("state") == "idle"
        and not observation.get("recovery_required")
        and {service.get("Service") for service in observation.get("services", [])}
        == set(SERVICES)
        and all(
            service.get("State") == "running" and service.get("Health") == "healthy"
            for service in observation.get("services", [])
        )
    )
    probes = json.loads(check["probes"])
    public_healthy = bool(probes)
    for probe in probes:
        evidence = connection.execute(
            "SELECT * FROM monitor_state WHERE id=?", (probe["key"],)
        ).fetchone()
        public_healthy &= bool(
            evidence
            and evidence["status"] == "healthy"
            and received < evidence["observed"] <= now
            and now - evidence["observed"] <= 120
            and json.loads(evidence["details"]).get("configuration")
            == probe["configuration"]
        )
    passed = local_healthy and public_healthy
    expired = now - received > PUBLIC_WAIT
    status = "succeeded" if passed else "failed" if expired else "running"
    return status, {
        **result,
        "public_checks": {
            "status": "passed" if passed else "unverified" if expired else "waiting",
            "local_services_healthy": local_healthy,
            "public_endpoints_healthy": public_healthy,
            "started_at": received,
            "observed_at": now,
        },
        "message": "Host recovery and independent public checks passed"
        if passed
        else "Local recovery completed; return to service remains unverified"
        if expired
        else "Local recovery completed; waiting for fresh host and independent public checks",
    }
