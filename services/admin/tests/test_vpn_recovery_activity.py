from datetime import UTC, datetime

from app.models.audit_event import AuditEvent
from app.routers.dev import _activity_from_http


def test_vpn_recovery_activity_distinguishes_receipt_and_final_result():
    for status, expected in {
        "requested": "Teacher requested VPN restart",
        "received": "Device received VPN restart request",
        "succeeded": "VPN protection recovered",
        "already_running": "VPN was already running",
        "consent_required": "VPN approval required on device",
        "expired": "VPN restart request expired while waiting for device",
    }.items():
        event = AuditEvent(
            actor_id="teacher",
            actor_role="teacher",
            action=f"teacher.vpn_restart.{status}",
            target_type="device",
            target_id="device",
            created_at=datetime.now(UTC),
        )
        item = _activity_from_http(event)
        assert item.type == f"vpn_restart_{status}"
        assert item.description == expected


def test_dns_retry_activity_distinguishes_progress_and_result():
    for status, expected in {
        "requested": "Teacher requested DNS retry",
        "received": "Device received DNS retry request",
        "checking": "Device checking DNS protection",
        "recovered": "DNS protection recovered",
        "still_degraded": "DNS protection still degraded",
        "expired": "DNS retry request expired while waiting for device",
    }.items():
        event = AuditEvent(
            actor_id="teacher",
            actor_role="teacher",
            action=f"teacher.dns_retry.{status}",
            target_type="device",
            target_id="device",
            created_at=datetime.now(UTC),
        )
        item = _activity_from_http(event)
        assert item.type == f"dns_retry_{status}"
        assert item.description == expected


def test_vpn_recovery_table_remains_core_owned():
    from types import SimpleNamespace

    from app.core_owned_schema import include_object

    for name in ("vpn_recovery_requests", "dns_retry_requests"):
        table = SimpleNamespace(name=name)
        assert not include_object(table, table.name, "table", True, None)
        assert not include_object(
            SimpleNamespace(table=table), "status", "column", True, None
        )
    assert include_object(
        SimpleNamespace(name="devices"), "devices", "table", True, None
    )
