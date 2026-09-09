from pathlib import Path

import pytest


def _root() -> Path:
    for parent in Path(__file__).resolve().parents:
        if (parent / "docker-compose.yml").is_file() and (parent / "services").is_dir():
            return parent
    pytest.skip(
        "Day 3 checks require the full repository checkout", allow_module_level=True
    )


def test_device_admin_revocation_preserves_enrollment_and_reports_health():
    receiver = (
        _root()
        / "android"
        / "app"
        / "src"
        / "main"
        / "java"
        / "com"
        / "vidi"
        / "android"
        / "worker"
        / "VidiAdminReceiver.kt"
    ).read_text(encoding="utf-8")

    assert "HeartbeatWorker.triggerNow(context)" in receiver
    assert "DeviceStore(context).clear()" not in receiver


def test_day3_migration_is_reversible_and_keeps_alert_types_independent():
    migration = (
        _root()
        / "services"
        / "admin"
        / "alembic"
        / "versions"
        / "1b2c3d4e5f6a_android_protection_health.py"
    ).read_text(encoding="utf-8")

    for field in (
        "protection_health",
        "protection_health_reported_at",
        "lock_message",
        "lock_image_url",
        "lock_revision",
    ):
        assert f'"{field}"' in migration
        assert f'drop_column("devices", "{field}")' in migration
    assert "uq_alerts_open_protection_per_device" in migration
    assert "protection_degraded" in migration
    assert "def downgrade()" in migration


def test_day3_operations_are_hermetic_and_wired_into_ci():
    root = _root()
    rehearsal = (root / "scripts" / "tests" / "deploy-rollback-rehearsal.sh").read_text(
        encoding="utf-8"
    )
    release = (root / ".github" / "workflows" / "release.yml").read_text(
        encoding="utf-8"
    )
    ci_workflow = (root / ".github" / "workflows" / "ci.yml").read_text(
        encoding="utf-8"
    )
    runbook = (root / "docs" / "android-protection-health.md").read_text(encoding="utf-8")

    assert "mktemp -d" in rehearsal
    # Check isolation, not the human-readable completion message: adding
    # rollout scenarios must not break an unrelated Admin contract test.
    assert 'cat >"$fake_bin/docker"' in rehearsal
    assert 'PATH="$fake_bin:$PATH"' in rehearsal
    assert ': >"$repo_dir/.env"' in rehearsal
    assert 'bash "$repo_dir/deploy/production/deploy.sh"' in rehearsal
    assert "bash scripts/tests/deploy-rollback-rehearsal.sh" in release
    assert "bash scripts/tests/deploy-rollback-rehearsal.sh" in ci_workflow
    assert "Chrome Secure DNS" in runbook
    assert "does not contact production" in runbook
