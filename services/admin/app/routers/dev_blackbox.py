"""Developer-only projections of durable evidence. Never selects credentials."""

import base64
import json
import uuid
from datetime import UTC, datetime, timedelta
from typing import Annotated, Any, Literal

from fastapi import APIRouter, Depends, HTTPException, Query, Request
from sqlalchemy import text
from sqlalchemy.ext.asyncio import AsyncSession

from app.core.permissions import require_dev
from app.database import get_session
from app.models.user import User


async def require_blackbox_dev(
    request: Request, user: Annotated[User, Depends(require_dev)]
) -> User:
    if "x-impersonate" in request.headers:
        raise HTTPException(403, "Device Blackbox is unavailable while impersonating")
    return user


router = APIRouter(
    prefix="/api/dev/blackbox",
    tags=["device-blackbox"],
    dependencies=[Depends(require_blackbox_dev)],
)
Session = Annotated[AsyncSession, Depends(get_session)]

DEVICE_COLUMNS = """d.id, d.student_id, d.udid, d.platform, d.name, d.model,
 d.os_version, concat_ws(' ',u.name,u.surname) AS student_name,
 d.enrolled_at,d.removed_at,d.management_ready_at,d.last_management_checkin,
 d.last_dns_at,d.last_private_relay_attempt_at,d.last_ip,d.last_asn,d.last_ip_type,
 d.protection_health,d.protection_health_reported_at,d.app_block_policy_revision,d.ios_dns_config,d.dns_credential_created_at,d.dns_credential_last_used_at"""


def window(since: datetime | None, until: datetime | None):
    end = until or datetime.now(UTC)
    start = since or end - timedelta(days=7)
    if (
        not start.tzinfo
        or not end.tzinfo
        or not timedelta(0) < end - start <= timedelta(days=30)
    ):
        raise HTTPException(422, "Choose a timezone-aware range of at most 30 days")
    if end > datetime.now(UTC) + timedelta(minutes=1):
        raise HTTPException(422, "Time range is in the future")
    return start, end


def encode_cursor(row, device_id, since, until):
    return base64.urlsafe_b64encode(
        json.dumps(
            [
                row["occurred_at"].isoformat(),
                row["key"],
                str(device_id),
                since.isoformat(),
                until.isoformat(),
            ]
        ).encode()
    ).decode()


def decode_cursor(value, device_id):
    try:
        stamp, key, owner, start, end = json.loads(
            base64.b64decode(value, altchars=b"-_", validate=True)
        )
        if owner != str(device_id) or not isinstance(key, str) or len(key) > 150:
            raise ValueError
        stamp = datetime.fromisoformat(stamp)
        start, end = window(datetime.fromisoformat(start), datetime.fromisoformat(end))
        if not stamp.tzinfo or not start <= stamp <= end:
            raise ValueError
        return stamp, key, start, end
    except (ValueError, TypeError, json.JSONDecodeError):
        raise HTTPException(422, "Invalid timeline cursor") from None


async def device_row(session, device_id):
    row = (
        (
            await session.execute(
                text(
                    f"SELECT {DEVICE_COLUMNS} FROM devices d JOIN users u ON u.id=d.student_id WHERE d.id=:id"
                ),
                {"id": device_id},
            )
        )
        .mappings()
        .first()
    )
    if row is None:
        raise HTTPException(404, "Device not found")
    return dict(row)


@router.get("/devices")
async def search_devices(
    session: Session,
    q: str = Query(default="", max_length=160),
    after: uuid.UUID | None = None,
):
    # Literal substring matching; wildcard characters never broaden a search.
    query = q.strip().replace("\\", "\\\\").replace("%", "\\%").replace("_", "\\_")
    rows = (
        (
            await session.execute(
                text(f"""SELECT {DEVICE_COLUMNS}
        FROM devices d JOIN users u ON u.id=d.student_id
        WHERE (CAST(:after AS uuid) IS NULL OR d.id > :after)
          AND (concat_ws(' ',u.name,u.surname) ILIKE :q OR d.name ILIKE :q
            OR d.id::text ILIKE :q OR d.udid ILIKE :q)
        ORDER BY d.id LIMIT 31"""),
                {"q": f"%{query}%", "after": after},
            )
        )
        .mappings()
        .all()
    )
    return {
        "data": {
            "items": [dict(row) for row in rows[:30]],
            "next": str(rows[29]["id"]) if len(rows) > 30 else None,
        }
    }


@router.get("/devices/{device_id}")
async def summary(device_id: uuid.UUID, session: Session):
    row = await device_row(session, device_id)
    issues = (
        (
            await session.execute(
                text("""SELECT id,type,state,teacher_severity,dev_severity,
        requires_attention,first_seen_at,last_seen_at,resolved_at,
        (SELECT min(e.occurred_at) FROM incident_events e WHERE e.incident_id=incidents.id AND e.kind='detected') AS detected_at FROM incidents
        WHERE device_id=:id ORDER BY resolved_at NULLS FIRST,last_seen_at DESC,id LIMIT 50"""),
                {"id": device_id},
            )
        )
        .mappings()
        .all()
    )
    return {
        "data": {
            "device": row,
            "incidents": [dict(issue) for issue in issues],
            "observed_at": datetime.now(UTC),
        }
    }


# Every source is independently bounded before the merge. DNS remains solely in
# dns_logs. Composite keys break timestamp ties without offset scans.
SOURCES = {
    "blackbox": """SELECT occurred_at,'blackbox:'||id AS key,service,category,event_type,
        severity,source_record_type,source_record_id,metadata AS evidence
        FROM device_blackbox_events WHERE device_id=:id""",
    "dns": """SELECT queried_at AS occurred_at,'dns:'||id AS key,'core' AS service,'dns' AS category,
        CASE WHEN blocked THEN 'dns.blocked' ELSE 'dns.persisted' END AS event_type,'info' AS severity,
        'dns_logs' AS source_record_type,id::text AS source_record_id,
        jsonb_build_object('domain',domain,'blocked',blocked,'block_reason',block_reason) AS evidence
        FROM dns_logs WHERE device_id=:id""",
    "incidents": """SELECT e.occurred_at,'incident:'||e.id AS key,'core' AS service,'incidents' AS category,
        e.kind AS event_type,COALESCE(e.details->>'teacher_severity','info') AS severity,
        'incident_events' AS source_record_type,e.id::text AS source_record_id,
        e.details||jsonb_build_object('incident_id',i.id,'type',i.type) AS evidence
        FROM incident_events e JOIN incidents i ON i.id=e.incident_id WHERE i.device_id=:id""",
    "enrollment": """SELECT stage.occurred_at,'enrollment:'||t.id||':'||stage.event_type AS key,
        'core' AS service,'enrollment' AS category,stage.event_type,'info' AS severity,
        'enrollment_tokens' AS source_record_type,t.id::text AS source_record_id,
        jsonb_build_object('enrollment_token_id',t.id) AS evidence
        FROM enrollment_tokens t CROSS JOIN LATERAL (VALUES
          (t.created_at,'token.created'),(t.reserved_at,'token.reserved'),(t.used_at,'token.consumed')
        ) stage(occurred_at,event_type) WHERE (t.device_id=:id OR t.pre_device_id=:id) AND stage.occurred_at IS NOT NULL""",
    "mdm": """SELECT stage.occurred_at,'mdm:'||m.id||':'||stage.event_type AS key,
        'mdm' AS service,'management' AS category,stage.event_type,'info' AS severity,
        'mdm_commands' AS source_record_type,m.id::text AS source_record_id,
        jsonb_build_object('command_uuid',m.command_uuid,'request_type',m.request_type,
          'state',CASE WHEN stage.event_type='command.queued' THEN 'queued' ELSE m.state END) AS evidence
        FROM mdm_commands m CROSS JOIN LATERAL (VALUES
          (m.created_at,'command.queued'),(m.acknowledged_at,'command.acknowledged'),
          (m.completed_at,'command.completed')) stage(occurred_at,event_type)
        WHERE m.device_id=:id AND stage.occurred_at IS NOT NULL""",
    "audit": """SELECT a.created_at AS occurred_at,'audit:'||a.id AS key,
        'admin' AS service,'policy' AS category,a.action AS event_type,'info' AS severity,
        'audit_events' AS source_record_type,a.id::text AS source_record_id,
        jsonb_build_object('actor_id',a.actor_id,'actor_role',a.actor_role,'target_type',a.target_type) AS evidence
        FROM audit_events a WHERE (a.target_type='device' AND a.target_id=CAST(:id AS text))
        OR (a.target_type IN ('student','user') AND a.target_id=(SELECT student_id::text FROM devices WHERE id=:id))""",
    "vpn_recovery": """SELECT stage.occurred_at,'vpn:'||v.id||':'||stage.event_type AS key,
        'core' AS service,'enforcement' AS category,stage.event_type,'info' AS severity,
        'vpn_recovery_requests' AS source_record_type,v.id::text AS source_record_id,
        jsonb_build_object('request_id',v.id,'status',CASE WHEN stage.event_type='vpn.recovery_requested' THEN 'requested' ELSE v.status END) AS evidence
        FROM vpn_recovery_requests v CROSS JOIN LATERAL (VALUES
          (v.requested_at,'vpn.recovery_requested'),(v.received_at,'vpn.recovery_received'),
          (v.completed_at,'vpn.recovery_completed')) stage(occurred_at,event_type)
        WHERE v.device_id=:id AND stage.occurred_at IS NOT NULL""",
    "access": """SELECT stage.occurred_at,'access:'||a.id||':'||stage.event_type AS key,
        'core' AS service,'policy' AS category,stage.event_type,'info' AS severity,
        'app_access_requests' AS source_record_type,a.id::text AS source_record_id,
        jsonb_build_object('request_id',a.id,'package_name',a.package_name,'status',CASE WHEN stage.event_type='access.requested' THEN 'pending' ELSE a.status END) AS evidence
        FROM app_access_requests a CROSS JOIN LATERAL (VALUES
          (a.created_at,'access.requested'),(a.resolved_at,'access.resolved')) stage(occurred_at,event_type)
        WHERE a.device_id=:id AND stage.occurred_at IS NOT NULL""",
}


@router.get("/devices/{device_id}/timeline")
async def timeline(
    device_id: uuid.UUID,
    session: Session,
    since: datetime | None = None,
    until: datetime | None = None,
    cursor: str | None = Query(default=None, max_length=1024),
    limit: int = Query(default=50, ge=1, le=100),
):
    await device_row(session, device_id)
    start, end = window(since, until)
    stamp, key = end, "\uffff"
    if cursor:
        stamp, key, start, end = decode_cursor(cursor, device_id)
    branches = [
        f"""(SELECT * FROM ({sql}) source WHERE occurred_at >= :since AND occurred_at <= :until
        AND (occurred_at,key) < (:stamp,:key) ORDER BY occurred_at DESC,key DESC LIMIT :count)"""
        for sql in SOURCES.values()
    ]
    rows = (
        (
            await session.execute(
                text(
                    "SELECT * FROM ("
                    + " UNION ALL ".join(branches)
                    + ") timeline ORDER BY occurred_at DESC,key DESC LIMIT :count"
                ),
                {
                    "id": device_id,
                    "since": start,
                    "until": end,
                    "stamp": stamp,
                    "key": key,
                    "count": limit + 1,
                },
            )
        )
        .mappings()
        .all()
    )
    return {
        "data": {
            "items": [dict(row) for row in rows[:limit]],
            "since": start,
            "until": end,
            "next": encode_cursor(rows[limit - 1], device_id, start, end)
            if len(rows) > limit
            else None,
        }
    }


@router.get("/devices/{device_id}/incidents/{incident_id}")
async def incident_evidence(
    device_id: uuid.UUID,
    incident_id: uuid.UUID,
    session: Session,
    before: int | None = Query(default=None, ge=1),
):
    rows = (
        (
            await session.execute(
                text("""SELECT e.id,e.occurred_at,e.kind,e.details
        FROM incident_events e JOIN incidents i ON i.id=e.incident_id
        WHERE i.device_id=:device AND i.id=:incident AND e.kind='decision_snapshot'
        AND (CAST(:before AS bigint) IS NULL OR e.id < :before)
        ORDER BY e.id DESC LIMIT 101"""),
                {"device": device_id, "incident": incident_id, "before": before},
            )
        )
        .mappings()
        .all()
    )
    return {
        "data": {
            "snapshots": [dict(row) for row in rows[:100]],
            "next": rows[99]["id"] if len(rows) > 100 else None,
        }
    }


@router.get("/devices/{device_id}/diagnostics/{section}")
async def diagnostics(
    device_id: uuid.UUID,
    section: Literal[
        "enrollment",
        "management",
        "profiles",
        "dns",
        "network",
        "policies",
        "enforcement",
    ],
    session: Session,
):
    row = await device_row(session, device_id)
    evidence: dict[str, Any] | list[dict[str, Any]]
    if section == "profiles":
        rows = (
            (
                await session.execute(
                    text(
                        "SELECT identifier,display_name,installed,installed_at,removed_at FROM mdm_profiles WHERE device_id=:id ORDER BY identifier LIMIT 100"
                    ),
                    {"id": device_id},
                )
            )
            .mappings()
            .all()
        )
        evidence = [dict(item) for item in rows]
    elif section == "policies":
        schedules = (
            (
                await session.execute(
                    text(
                        "SELECT id,days_of_week,start_time,end_time,timezone FROM schedules WHERE student_id=:id ORDER BY id LIMIT 100"
                    ),
                    {"id": row["student_id"]},
                )
            )
            .mappings()
            .all()
        )
        blocks = (
            (
                await session.execute(
                    text("""SELECT b.id,b.domain,b.action,b.active FROM block_rules b JOIN users s ON s.id=:id
            WHERE b.student_id=s.id OR (b.student_id IS NULL AND b.created_by=s.created_by) ORDER BY b.id LIMIT 100"""),
                    {"id": row["student_id"]},
                )
            )
            .mappings()
            .all()
        )
        evidence = {
            "app_block_policy_revision": row["app_block_policy_revision"],
            "schedules": [dict(item) for item in schedules],
            "dns_rules": [dict(item) for item in blocks],
        }
    else:
        fields = {
            "enrollment": ["enrolled_at", "removed_at", "management_ready_at"],
            "management": ["last_management_checkin", "management_ready_at"],
            "dns": [
                "last_dns_at",
                "last_private_relay_attempt_at",
                "ios_dns_config",
                "dns_credential_created_at",
                "dns_credential_last_used_at",
            ],
            "network": ["last_ip", "last_asn", "last_ip_type"],
            "policies": ["app_block_policy_revision"],
            "enforcement": ["protection_health", "protection_health_reported_at"],
        }[section]
        evidence = {key: row[key] for key in fields}
        if section == "dns":
            evidence["last_authenticated_doh_request"] = (
                "unknown; inspect DNS service logs"
            )
    return {
        "data": {
            "section": section,
            "source": "mdm_profiles" if section == "profiles" else "devices",
            "evidence": evidence,
        }
    }


@router.get("/devices/{device_id}/chain")
async def diagnostic_chain(device_id: uuid.UUID, session: Session):
    device = await device_row(session, device_id)
    now = datetime.now(UTC)
    events = (
        (
            await session.execute(
                text("""SELECT DISTINCT ON (event_type) id,event_type,occurred_at,service,metadata,severity
        FROM device_blackbox_events WHERE device_id=:id AND occurred_at >= :since
        ORDER BY event_type,occurred_at DESC,id DESC"""),
                {"id": device_id, "since": now - timedelta(days=30)},
            )
        )
        .mappings()
        .all()
    )
    by_type = {event["event_type"]: dict(event) for event in events}
    stages = []

    def stage(key, label, service, evidence=None, failed=False):
        stages.append(
            {
                "key": key,
                "label": label,
                "service": service,
                "status": "failed"
                if evidence and failed
                else "confirmed"
                if evidence
                else "unknown",
                "evidence": evidence,
            }
        )

    if device["platform"] == "ios":
        stage(
            "identity",
            "Identity certificate available",
            "core",
            by_type.get("identity.available"),
        )
        stage(
            "profile",
            "Enrollment profile generated",
            "core",
            by_type.get("profile.generated"),
        )
        generated = by_type.get("profile.generated")
        v2 = (device.get("ios_dns_config") or {}).get(
            "auth_mode"
        ) == "url_credential_v2"
        if v2:
            issued = device.get("dns_credential_created_at")
            stage(
                "credential",
                "DNS credential issued",
                "core",
                {"occurred_at": issued, "source": "devices.dns_credential_created_at"}
                if issued
                else by_type.get("dns.credential_issued"),
            )
        else:
            stage(
                "identity_link",
                "PayloadCertificateUUID linked (legacy)",
                "core",
                generated
                if generated and generated["metadata"].get("identity_linked") is True
                else None,
            )
        signed = by_type.get("profile.signed")
        failed = by_type.get("profile.signing_failed")
        if failed and (not signed or failed["occurred_at"] > signed["occurred_at"]):
            signed = failed
        stage(
            "signing",
            "Profile signing",
            "core",
            signed,
            signed is not None and signed["severity"] == "error",
        )
        ready = device["management_ready_at"]
        stage(
            "enrollment",
            "MDM enrollment completed",
            "mdm",
            {"occurred_at": ready, "source": "devices.management_ready_at"}
            if ready
            else None,
        )
    else:
        report = device["protection_health_reported_at"]
        fresh = report and timedelta(0) <= now - report < timedelta(minutes=5)
        health = device["protection_health"] or {}
        for key, label, good, bad in [
            ("vpn", "VPN service status", "active", "inactive"),
            ("dns_protection", "Vidi DNS monitoring", "monitored", "degraded"),
            ("device_admin", "Device admin permission", "active", "inactive"),
        ]:
            value = health.get(key)
            evidence = (
                {
                    "occurred_at": report,
                    "source": "devices.protection_health",
                    "value": value,
                }
                if fresh and value in {good, bad}
                else None
            )
            stage(key, label, "core", evidence, value == bad)
        recovery = health.get("vpn_recovery") or {}
        for key, label, good, bad in [
            ("consent", "VPN permission", "granted", "required"),
            ("always_on_state", "Always-on VPN", "enabled", "disabled"),
        ]:
            value = recovery.get(key)
            evidence = (
                {
                    "occurred_at": report,
                    "source": "devices.protection_health.vpn_recovery",
                    "value": value,
                }
                if fresh and value in {good, bad}
                else None
            )
            stage(key, label, "core", evidence, value == bad)
    contact = device["last_management_checkin"]
    stage(
        "contact",
        "Recent management contact"
        if device["platform"] == "ios"
        else "Recent app heartbeat",
        "core",
        {"occurred_at": contact, "source": "devices.last_management_checkin"}
        if contact and timedelta(0) <= now - contact < timedelta(minutes=5)
        else None,
    )
    v2 = (device.get("ios_dns_config") or {}).get("auth_mode") == "url_credential_v2"
    stage("proxy", "DoH request reached DNS proxy", "proxy")
    if v2:
        used = device.get("dns_credential_last_used_at")
        proof = (
            {"occurred_at": used, "source": "devices.dns_credential_last_used_at"}
            if used
            else None
        )
        stage("identified", "Device ID recognized", "dns", proof)
        stage("auth", "DNS credential authenticated", "dns", proof)
        stage("active", "Device active at authentication", "dns", proof)
        stage("processed", "DNS request processed", "dns")
    else:
        stage(
            "auth",
            "DNS client certificate authenticated (legacy)"
            if device["platform"] == "ios"
            else "DNS request authenticated",
            "dns",
        )
    stage("delivery", "Observation delivered to Core", "dns")
    dns = (
        (
            await session.execute(
                text(
                    "SELECT id,queried_at FROM dns_logs WHERE device_id=:id AND queried_at >= :since ORDER BY queried_at DESC,id DESC LIMIT 1"
                ),
                {"id": device_id, "since": now - timedelta(days=30)},
            )
        )
        .mappings()
        .first()
    )
    stage(
        "persistence",
        "DNS observation persisted",
        "core",
        {
            "occurred_at": dns["queried_at"],
            "source": "dns_logs",
            "source_record_id": str(dns["id"]),
        }
        if dns
        else None,
    )
    return {
        "data": {
            "stages": stages,
            "observed_at": now,
            "dns_auth_mode": "url_credential_v2"
            if v2
            else "mtls_legacy"
            if device["platform"] == "ios"
            else "signed_device_token",
        }
    }
