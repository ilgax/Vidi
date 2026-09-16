import re
from pathlib import Path

from app.core_owned_schema import include_object
from app.models import (
    IOSBootstrapProfileExpectation,
    IOSProfileIntegrity,
    IOSProfileRepairDevice,
)


def test_profile_integrity_metadata_is_safe_and_core_owned():
    ddl = (
        Path(__file__).parents[2] / "core/internal/db/ios_profile_integrity.sql"
    ).read_text()
    for table in (
        IOSBootstrapProfileExpectation,
        IOSProfileIntegrity,
        IOSProfileRepairDevice,
    ):
        assert not include_object(table, table.name, "table", False, None)
        body = ddl.split(f"CREATE TABLE {table.name} (", 1)[1].split("\n);", 1)[0]
        columns = set(
            re.findall(
                r"^ (\w+) (?:UUID|TEXT|INTEGER|BOOLEAN|TIMESTAMPTZ|JSONB)\b",
                body,
                re.MULTILINE,
            )
        )
        assert set(table.c.keys()) == columns
        assert (
            not {
                "plist",
                "profile_body",
                "identity_p12",
                "private_key",
                "dns_credential",
            }
            & columns
        )
