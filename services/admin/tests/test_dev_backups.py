from datetime import UTC, datetime, timedelta

from app.models.audit_event import AuditEvent
from app.routers.dev_backups import _event_state, _next_scheduled_at


def event(action: str, target_id: str, at: datetime) -> AuditEvent:
    return AuditEvent(
        actor_id="system",
        actor_role="system",
        action=action,
        target_type="backup",
        target_id=target_id,
        created_at=at,
    )


def test_next_scheduled_backup_uses_twelve_hour_utc_contract():
    assert _next_scheduled_at(datetime(2026, 8, 25, 0, 14, tzinfo=UTC)) == datetime(
        2026, 8, 25, 0, 15, tzinfo=UTC
    )
    assert _next_scheduled_at(datetime(2026, 8, 25, 0, 16, tzinfo=UTC)) == datetime(
        2026, 8, 25, 12, 15, tzinfo=UTC
    )
    assert _next_scheduled_at(datetime(2026, 8, 25, 12, 16, tzinfo=UTC)) == datetime(
        2026, 8, 26, 0, 15, tzinfo=UTC
    )


def test_event_state_counts_only_unstarted_manual_requests():
    now = datetime(2026, 8, 25, 21, 0, tzinfo=UTC)
    events = [
        event("backup.requested", "queued", now - timedelta(minutes=2)),
        event("backup.requested", "started", now - timedelta(minutes=3)),
        event("backup.started", "started", now - timedelta(minutes=1)),
    ]

    queued, running = _event_state(events, now)

    assert queued == 1
    assert running is True


def test_event_state_does_not_leave_stale_run_permanently_running():
    now = datetime(2026, 8, 25, 21, 0, tzinfo=UTC)
    events = [event("backup.started", "stale", now - timedelta(hours=3))]

    queued, running = _event_state(events, now)

    assert queued == 0
    assert running is False


def test_terminal_event_clears_running_state():
    now = datetime(2026, 8, 25, 21, 0, tzinfo=UTC)
    events = [
        event("backup.succeeded", "done", now - timedelta(seconds=10)),
        event("backup.started", "done", now - timedelta(minutes=1)),
    ]

    queued, running = _event_state(events, now)

    assert queued == 0
    assert running is False
