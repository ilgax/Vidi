from pathlib import Path


ROOT = Path(__file__).resolve().parents[1]


def test_admin_audits_successful_teacher_mutations_at_api_boundary() -> None:
    source = (ROOT / "app" / "main.py").read_text(encoding="utf-8")

    assert 'request.url.path.startswith("/api/teacher/")' in source
    assert '{"POST", "PUT", "PATCH", "DELETE"}' in source
    assert 'response.status_code < 400' in source
    assert 'action=f"teacher.http.{request.method.lower()}"' in source
    assert 'target_type="teacher_api"' in source


def test_dev_teacher_activity_reads_immutable_audit_events() -> None:
    source = (ROOT / "app" / "routers" / "dev.py").read_text(encoding="utf-8")

    assert "select(AuditEvent)" in source
    assert 'AuditEvent.actor_id == str(teacher_id)' in source
    assert 'AuditEvent.action.like("teacher.http.%")' in source
    assert "BlockRule.created_at" not in source
    assert "EnrollmentToken.created_at, User.name" not in source


def test_activity_formatter_keeps_future_routes_visible() -> None:
    source = (ROOT / "app" / "routers" / "dev.py").read_text(encoding="utf-8")

    assert 'description = f"{method} {path}"' in source
    assert 'activity_type = "audit"' in source
