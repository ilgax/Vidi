from pathlib import Path

from app.models import CategoryPolicy, ScreenTimeEntry, ScreenTimeRequest
from app.models.block_rule import BlockRule
from app.models.dns_log import DnsLog
from app.schemas.dns_log import DNSLogRead


def _migration_text() -> str:
    path = (
        Path(__file__).resolve().parents[1]
        / "alembic"
        / "versions"
        / "2c3d4e5f6a7b_t63_screen_time_and_policies.py"
    )
    return path.read_text(encoding="utf-8")


def test_t63_models_expose_persistence_contract() -> None:
    assert ScreenTimeRequest.__tablename__ == "screen_time_requests"
    assert {
        "id",
        "device_id",
        "requested_by",
        "status",
        "requested_at",
        "expires_at",
        "range_start",
        "range_end",
        "completed_at",
        "failure_code",
        "captured_at",
        "device_timezone",
        "total_foreground_ms",
    } <= set(ScreenTimeRequest.__table__.columns.keys())
    assert {"request_id", "package_name", "app_label", "foreground_ms"} <= set(
        ScreenTimeEntry.__table__.columns.keys()
    )
    assert {
        "category",
        "created_by",
        "student_id",
        "enabled",
        "created_at",
        "updated_at",
    } <= set(CategoryPolicy.__table__.columns.keys())
    assert "action" in BlockRule.__table__.columns
    assert {"block_reason", "block_categories"} <= set(DnsLog.__table__.columns.keys())
    assert {"block_reason", "block_categories"} <= set(DNSLogRead.model_fields)


def test_t63_model_metadata_matches_migration_constraints_and_indexes() -> None:
    request_constraints = {
        constraint.name for constraint in ScreenTimeRequest.__table__.constraints
    }
    request_indexes = {index.name for index in ScreenTimeRequest.__table__.indexes}
    entry_constraints = {
        constraint.name for constraint in ScreenTimeEntry.__table__.constraints
    }
    block_constraints = {
        constraint.name for constraint in BlockRule.__table__.constraints
    }
    block_indexes = {index.name for index in BlockRule.__table__.indexes}

    assert {
        "ck_screen_time_requests_status",
        "ck_screen_time_requests_range_order",
        "ck_screen_time_requests_total_foreground_ms",
        "ck_screen_time_requests_completed_fields",
    } <= request_constraints
    assert {
        "ix_screen_time_requests_device_status_expires",
        "uq_screen_time_requests_pending_device",
    } <= request_indexes
    assert "ck_screen_time_entries_foreground_ms" in entry_constraints
    assert "ck_block_rules_action" in block_constraints
    assert {
        "uq_block_rules_teacher_global_domain",
        "uq_block_rules_teacher_student_domain",
    } <= block_indexes


def test_t63_migration_normalizes_before_deduplication_and_downgrades() -> None:
    migration = _migration_text()
    normalize = migration.index("UPDATE block_rules")
    dedupe = migration.index("DELETE FROM block_rules")
    indexes = migration.index("uq_block_rules_teacher_global_domain")
    assert normalize < dedupe < indexes
    assert "lower(regexp_replace(btrim(domain)" in migration
    assert "student_id IS NOT DISTINCT FROM newer.student_id" in migration
    assert "ck_screen_time_requests_total_foreground_ms" in migration
    assert "ck_screen_time_requests_completed_fields" in migration
    assert "ck_screen_time_requests_range_order" in migration
    assert '"range_start"' in migration
    assert '"range_end"' in migration
    assert "ck_category_policies_category" in migration
    assert "def downgrade()" in migration
    for table in ("screen_time_requests", "screen_time_entries", "category_policies"):
        assert f'op.drop_table("{table}")' in migration


def test_t63_scope_indexes_are_null_safe() -> None:
    migration = _migration_text()
    assert "uq_category_policies_teacher_global_category" in migration
    assert "uq_category_policies_teacher_student_category" in migration
    assert "student_id IS NULL" in migration
    assert "student_id IS NOT NULL" in migration
