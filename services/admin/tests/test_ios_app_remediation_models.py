import re
from pathlib import Path

from sqlalchemy import CheckConstraint

from app.core_owned_schema import include_object
from app.models import (
    IOSAppRemediation,
    IOSAppRemediationCommand,
    IOSAppRemediationDevice,
)


def test_remediation_models_match_core_migration_and_remain_core_owned():
    ddl = (
        Path(__file__).parents[2] / "core/internal/db/ios_app_remediation.sql"
    ).read_text()
    for table in (IOSAppRemediation, IOSAppRemediationCommand, IOSAppRemediationDevice):
        assert not include_object(table, table.name, "table", False, None)
        body = ddl.split(f"CREATE TABLE {table.name} (", 1)[1].split("\n);", 1)[0]
        columns = set(
            re.findall(
                r"^ (\w+) (?:UUID|TEXT|INTEGER|BOOLEAN|TIMESTAMPTZ)\b",
                body,
                re.MULTILINE,
            )
        )
        assert set(table.c.keys()) == columns
        for constraint in table.constraints:
            if isinstance(constraint, CheckConstraint):
                assert str(constraint.sqltext) in body
        for column in table.c:
            if column.name.endswith("_at"):
                assert column.type.timezone
    indexes = {index.name: index for index in IOSAppRemediation.indexes}
    assert indexes["ios_app_remediation_authority"].unique
    assert (
        str(
            indexes["ios_app_remediation_authority"].dialect_options["postgresql"][
                "where"
            ]
        )
        == "completed_at IS NULL"
    )
