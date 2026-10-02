"""Keep Core-owned additive DDL out of Admin autogeneration."""

from typing import Any


def include_object(
    obj: Any, name: str | None, kind: str, reflected: bool, compare_to: Any
) -> bool:
    table = obj if kind == "table" else getattr(obj, "table", None)
    return not (
        table is not None
        and (
            str(table.name).startswith(
                (
                    "ios_compliance_",
                    "ios_app_remediation",
                    "ios_profile_",
                    "ios_bootstrap_",
                )
            )
            or str(table.name)
            in {
                "vpn_recovery_requests",
                "dns_retry_requests",
                "ios_native_clients",
                "device_blackbox_events",
                "device_app_snapshots",
                "device_app_snapshot_state",
                "device_app_events",
                "device_operations",
                "device_operation_receipts",
                "device_operation_commands",
                "mdm_inventory_receipts",
                "dev_auth_policy",
                "dev_auth_transactions",
                "dev_portal_sessions",
                "dev_control_elevations",
                "dev_device_state",
                "dev_control_audit",
            }
            or (
                kind == "column"
                and (
                    str(table.name) == "mdm_commands"
                    and name in {"read_dispatch_lease_until", "read_dispatch_after", "read_dispatch_attempts", "read_dispatch_claim"}
                    or str(table.name) in {"mdm_inventory", "mdm_installed_app_inventory"}
                    and name in {"command_uuid", "generation"}
                )
            )
            or (
                str(table.name) == "devices"
                and kind == "column"
                and name == "panel_ref"
            )
        )
    )
