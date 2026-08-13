from pathlib import Path

from app.models import AppBlockAttempt, AppBlockRule, Device


def _migration_text() -> str:
    path = (
        Path(__file__).resolve().parents[1]
        / "alembic"
        / "versions"
        / "6a7b8c9d0e1f_android_app_blocking.py"
    )
    return path.read_text(encoding="utf-8")


def test_app_block_models_expose_scopes_and_attempt_idempotency_contract() -> None:
    assert AppBlockRule.__tablename__ == "app_block_rules"
    assert {
        "platform",
        "package_name",
        "rule_type",
        "mode",
        "config",
        "app_label",
        "created_by",
        "student_id",
        "device_id",
    } <= set(AppBlockRule.__table__.columns.keys())
    assert "app_block_policy_revision" in Device.__table__.columns
    assert {
        "device_id",
        "client_event_id",
        "package_name",
        "reason",
        "attempted_at",
    } <= set(AppBlockAttempt.__table__.columns.keys())
    assert {
        "ck_app_block_rules_type",
        "ck_app_block_rules_mode",
        "ck_app_block_rules_scope",
        "ck_app_block_rules_platform",
    } <= {constraint.name for constraint in AppBlockRule.__table__.constraints}
    assert "uq_app_block_attempts_client_event" in {
        constraint.name for constraint in AppBlockAttempt.__table__.constraints
    }


def test_app_block_migration_is_reversible_and_revision_is_monotonic_storage() -> None:
    migration = _migration_text()
    assert "app_block_policy_revision" in migration
    assert 'server_default=sa.text("0")' in migration
    assert "app_block_rules" in migration
    assert "app_block_attempts" in migration
    assert "def downgrade()" in migration
    assert 'op.drop_table("app_block_attempts")' in migration
    assert 'op.drop_table("app_block_rules")' in migration


def test_ios_app_block_migration_separates_platform_unique_keys() -> None:
    path = (
        Path(__file__).resolve().parents[1]
        / "alembic"
        / "versions"
        / "9c0d1e2f3a4b_ios_native_app_blocking.py"
    )
    migration = path.read_text(encoding="utf-8")
    assert 'down_revision: str | None = "a1b2c3d4e5f6"' in migration
    assert "platform IN ('android', 'ios')" in migration
    assert '"platform", "package_name", "rule_type"' in migration
    assert "def downgrade()" in migration
