from sqlalchemy import Column, MetaData, String, Table

from app.core_owned_schema import include_object


def test_operation_metadata_and_correlation_columns_are_core_owned():
    metadata = MetaData()
    for name in ("device_operations", "device_operation_receipts", "device_operation_commands", "mdm_inventory_receipts"):
        table = Table(name, metadata)
        assert not include_object(table, name, "table", True, None)
    for name, columns in {
        "mdm_commands": ["read_dispatch_lease_until", "read_dispatch_after", "read_dispatch_attempts", "read_dispatch_claim"],
        "mdm_inventory": ["command_uuid", "generation"],
        "mdm_installed_app_inventory": ["command_uuid", "generation"],
    }.items():
        table = Table(name, metadata, *(Column(column, String) for column in columns))
        for column in table.columns:
            assert not include_object(column, column.name, "column", True, None)
