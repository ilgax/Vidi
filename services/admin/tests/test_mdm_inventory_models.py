from pathlib import Path

from app.models import (
    Device,
    IOSNativeClient,
    MdmCommand,
    MdmInstalledApp,
    MdmInventory,
    MdmProfile,
    RepairJob,
    RepairToken,
)


def test_mdm_models_import_and_declare_tables() -> None:
    tables = {
        MdmCommand.__tablename__,
        IOSNativeClient.__tablename__,
        MdmInventory.__tablename__,
        MdmProfile.__tablename__,
        MdmInstalledApp.__tablename__,
        RepairToken.__tablename__,
        RepairJob.__tablename__,
    }
    assert tables == {
        "mdm_commands",
        "ios_native_clients",
        "mdm_inventory",
        "mdm_profiles",
        "mdm_installed_apps",
        "repair_tokens",
        "repair_jobs",
    }


def test_mdm_command_model_columns() -> None:
    columns = set(MdmCommand.__table__.columns.keys())
    expected = {
        "id",
        "device_id",
        "enrollment_id",
        "command_uuid",
        "request_type",
        "purpose",
        "profile_identifier",
        "desired_revision",
        "plist",
        "state",
        "created_at",
        "completed_at",
        "error_message",
        "acknowledged_at",
    }
    assert expected <= columns


def test_mdm_profile_tracks_desired_and_observed_payload_state() -> None:
    columns = set(MdmProfile.__table__.columns.keys())
    expected = {
        "device_id",
        "identifier",
        "display_name",
        "desired_revision",
        "observed_payload_identifier",
        "observed_payload_uuid",
        "observed_payload_version",
        "installed",
        "installed_at",
        "removed_at",
        "last_profile_list_at",
    }
    assert expected <= columns
    assert "version" not in columns


def test_mdm_command_cascades_from_device() -> None:
    fk = next(
        fk for fk in MdmCommand.__table__.foreign_keys if fk.parent.name == "device_id"
    )
    assert fk.ondelete == "CASCADE"


def test_device_tracks_management_readiness_separately_from_enrollment() -> None:
    column = Device.__table__.columns["management_ready_at"]
    assert column.nullable is True
    assert column.type.timezone is True


def test_ios_native_client_model_keeps_only_device_scoped_state() -> None:
    columns = set(IOSNativeClient.__table__.columns.keys())
    expected = {
        "device_id",
        "credential_hash",
        "pending_credential_hash",
        "pending_credential_rotated_at",
        "pending_credential_command_uuid",
        "previous_credential_hash",
        "previous_credential_expires_at",
        "credential_rotated_at",
        "credential_revoked_at",
        "apns_token",
        "client_version",
        "family_controls_status",
        "enforcement_status",
        "desired_policy_revision",
        "applied_policy_revision",
        "last_native_contact",
        "last_policy_sync",
        "last_apply_result",
        "last_error_code",
    }
    assert expected <= columns
    assert "credential" not in columns
    assert IOSNativeClient.__table__.columns["credential_hash"].nullable is True


def test_management_readiness_migration_backfills_legacy_ios_rows() -> None:
    migration = (
        Path(__file__).parents[1]
        / "alembic"
        / "versions"
        / "7b8c9d0e1f2a_ios_management_ready.py"
    ).read_text(encoding="utf-8")
    assert '"management_ready_at"' in migration
    assert "SET management_ready_at = enrolled_at" in migration
    assert "WHERE platform = 'ios'" in migration
    assert "def downgrade()" in migration
