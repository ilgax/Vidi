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
            }
            or (
                str(table.name) == "devices"
                and kind == "column"
                and name == "panel_ref"
            )
        )
    )
