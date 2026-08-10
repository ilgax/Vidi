from app.models import (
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
        MdmInventory.__tablename__,
        MdmProfile.__tablename__,
        MdmInstalledApp.__tablename__,
        RepairToken.__tablename__,
        RepairJob.__tablename__,
    }
    assert tables == {
        "mdm_commands",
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
