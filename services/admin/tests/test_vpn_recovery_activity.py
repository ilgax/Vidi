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
