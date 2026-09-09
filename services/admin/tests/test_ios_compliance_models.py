from pathlib import Path

from app.core_owned_schema import include_object
from app.models import (
    Device,
    IOSComplianceApp,
    IOSComplianceEnrollment,
    IOSComplianceScan,
)


def test_core_owned_compliance_metadata_and_indexes() -> None:
    assert "ios_enrollment_generation" in Device.__table__.columns
    assert {
        "seed_ciphertext",
        "seed_key_version",
        "generation",
        "due_since",
        "required_at",
    } <= set(IOSComplianceEnrollment.columns.keys())
    assert {index.name for index in IOSComplianceScan.indexes} == {
        "ios_compliance_hour",
        "ios_compliance_outstanding",
        "ios_compliance_dispatch",
        "ios_compliance_project",
        "ios_compliance_retention",
    }
    assert {"source_sequence", "applicable_since", "resolution_reason"} <= set(
        IOSComplianceApp.columns.keys()
    )
    for table in (IOSComplianceEnrollment, IOSComplianceScan, IOSComplianceApp):
        assert not include_object(table, table.name, "table", False, None)
    assert include_object(Device.__table__, "devices", "table", False, None)
    ddl = (Path(__file__).parents[2] / "core/internal/db/ios_compliance.sql").read_text(
        encoding="utf-8"
    )
    assert "incident_id UUID REFERENCES incidents(id) ON DELETE SET NULL" in ddl
    assert IOSComplianceScan.c.observed_at.nullable
    assert IOSComplianceScan.c.observed_at.type.timezone
    assert IOSComplianceEnrollment.c.required_at.nullable
    assert IOSComplianceEnrollment.c.required_at.type.timezone


def test_retired_native_table_is_not_dropped_by_autogeneration() -> None:
    from sqlalchemy import Column, MetaData, Table, Text

    historical = Table(
        "ios_native_clients", MetaData(), Column("credential_hash", Text)
    )
    assert not include_object(historical, historical.name, "table", True, None)
    assert not include_object(
        historical.c.credential_hash, "credential_hash", "column", True, None
    )
