"""Production migration chain consumed by Core's overview screen-time read.

This test applies the real Alembic upgrade path to a fresh database, verifies
that the Media Activity chain and enrollment-generation column coexist with the
screen-time tables, seeds the shared parity fixture, and then runs the compiled
Core integration probe so the aggregate is exercised against the migrated
schema rather than a reconstructed fixture.
"""

import asyncio
import datetime
import json
import os
import subprocess
import sys
import uuid
from pathlib import Path
from urllib.parse import urlsplit, urlunsplit

import asyncpg
import pytest
from alembic.script import ScriptDirectory

ROOT = Path(__file__).resolve().parents[2]
REPO = ROOT.parent
VERSIONS = ROOT / "admin" / "alembic" / "versions"
FIXTURE = ROOT / "core" / "internal" / "api" / "testdata" / "overview_screen_time_parity.json"
FIXTURE_CASE = "istanbul_production_representable"


def alembic_head(script_path: Path = VERSIONS.parent) -> str:
    # Alembic supports tuple-valued down_revision for merge revisions. A regex
    # for only scalar parents incorrectly counts both merged parents as heads.
    heads = ScriptDirectory(str(script_path)).get_heads()
    assert len(heads) == 1, f"expected one migration head, got {sorted(heads)}"
    return heads[0]


def test_head_detection_supports_merges_but_rejects_unmerged_branches(tmp_path):
    versions = tmp_path / "versions"
    versions.mkdir()
    revisions = {"root": None, "left": "root", "right": "root", "joined": ("left", "right")}
    for revision, parent in revisions.items():
        (versions / f"{revision}.py").write_text(
            f"revision = {revision!r}\ndown_revision = {parent!r}\n", encoding="utf-8"
        )
    assert alembic_head(tmp_path) == "joined"
    (versions / "unmerged.py").write_text(
        "revision = 'unmerged'\ndown_revision = 'root'\n", encoding="utf-8"
    )
    with pytest.raises(AssertionError, match="expected one migration head"):
        alembic_head(tmp_path)


def with_database(dsn: str, name: str) -> str:
    parts = urlsplit(dsn)
    return urlunsplit((parts.scheme, parts.netloc, f"/{name}", parts.query, parts.fragment))


def fixture_case() -> dict:
    document = json.loads(FIXTURE.read_text(encoding="utf-8"))
    for case in document["cases"]:
        if case["name"] == FIXTURE_CASE:
            return case
    raise AssertionError(f"missing fixture case {FIXTURE_CASE}")


async def migrate_and_seed(dsn: str, probe: str) -> None:
    database = "overview_screen_time_" + uuid.uuid4().hex
    admin = await asyncpg.connect(dsn)
    try:
        await admin.execute(f'CREATE DATABASE "{database}"')
        migrated = with_database(dsn, database)
        environment = {**os.environ, "DATABASE_URL": migrated.replace("postgres://", "postgresql+asyncpg://")}
        upgrade = await asyncio.to_thread(
            subprocess.run,
            [sys.executable, "-m", "alembic", "upgrade", "head"],
            cwd=ROOT / "admin",
            env=environment,
            capture_output=True,
            text=True,
            timeout=900,
            check=False,
        )
        assert upgrade.returncode == 0, upgrade.stdout + upgrade.stderr

        connection = await asyncpg.connect(migrated)
        try:
            head = alembic_head()
            recorded = await connection.fetchval("SELECT version_num FROM alembic_version")
            assert recorded == head, (recorded, head)
            columns = await connection.fetch(
                "SELECT table_name, column_name FROM information_schema.columns WHERE table_schema='public'"
            )
            present = {(row["table_name"], row["column_name"]) for row in columns}
            required = {
                "screen_time_requests": {"id", "range_start", "captured_at", "total_foreground_ms"},
                "screen_time_entries": {"request_id", "foreground_ms", "app_category"},
                "media_activities": {"id", "observed_playing_ms", "title"},
                "media_activity_intervals": {"id", "played_ms"},
            }
            for table, names in required.items():
                for column in names:
                    assert (table, column) in present, f"{table}.{column}"
            assert ("devices", "media_enrollment_generation") in present

            case = fixture_case()
            teacher = uuid.uuid4()
            now = datetime.datetime.fromisoformat(case["now"])
            await connection.execute(
                "INSERT INTO users(id, password_hash, role, is_active) VALUES($1, 'fixture', 'teacher', true)",
                teacher,
            )
            for student in case["students"]:
                await connection.execute(
                    "INSERT INTO users(id, password_hash, role, is_active, created_by) VALUES($1, 'fixture', 'student', true, $2)",
                    uuid.UUID(student),
                    teacher,
                )
            for device in case["devices"]:
                await connection.execute(
                    "INSERT INTO devices(id, student_id, udid, platform) VALUES($1, $2, $3, 'android')",
                    uuid.UUID(device["id"]),
                    uuid.UUID(device["student_id"]),
                    "fixture-" + device["id"],
                )
            for report in case["reports"]:
                snapshot = report["snapshot"]
                if snapshot["total_foreground_ms"] is None or snapshot["total_foreground_ms"] < 0:
                    continue
                captured = datetime.datetime.fromisoformat(
                    snapshot["captured_at"]
                )
                if snapshot.get("day_start"):
                    range_start = datetime.datetime.fromisoformat(
                        snapshot["day_start"]
                    )
                else:
                    range_start = captured.replace(hour=0, minute=0, second=0, microsecond=0)
                request_id = uuid.uuid4()
                await connection.execute(
                    """INSERT INTO screen_time_requests
   (id, device_id, requested_by, status, requested_at, expires_at, range_start, range_end,
    captured_at, completed_at, device_timezone, total_foreground_ms)
   VALUES($1,$2,$3,'completed',$4,$4,$5,$6,$4,$4,$7,$8)""",
                    request_id,
                    uuid.UUID(report["device_id"]),
                    teacher,
                    captured,
                    range_start,
                    range_start + datetime.timedelta(days=1),
                    case["timezone"],
                    snapshot["total_foreground_ms"],
                )
                for entry in snapshot["entries"]:
                    if entry["foreground_ms"] is None or entry["foreground_ms"] <= 0:
                        continue
                    await connection.execute(
                        """INSERT INTO screen_time_entries
   (request_id, package_name, app_label, foreground_ms, app_category) VALUES($1,$2,'Fixture',$3,$4)""",
                        request_id,
                        entry["package_name"],
                        entry["foreground_ms"],
                        entry.get("app_category"),
                    )
            for index in range(case["scope"]["pending_requests"]):
                await connection.execute(
                    """INSERT INTO screen_time_requests
   (id, device_id, requested_by, status, requested_at, expires_at, range_start, range_end)
   VALUES($1,$2,$3,'pending',$4,$5,$4,$5)""",
                    uuid.uuid4(),
                    uuid.UUID(case["devices"][index]["id"]),
                    teacher,
                    now - datetime.timedelta(minutes=1),
                    now + datetime.timedelta(minutes=9),
                )
            # An expired pending row must neither count nor be mutated.
            await connection.execute(
                """INSERT INTO screen_time_requests
   (id, device_id, requested_by, status, requested_at, expires_at, range_start, range_end)
   VALUES($1,$2,$3,'pending',$4,$5,$4,$5)""",
                uuid.uuid4(),
                uuid.UUID(case["devices"][-1]["id"]),
                teacher,
                now - datetime.timedelta(minutes=20),
                now - datetime.timedelta(minutes=10),
            )
            # Media rows coexist on the migrated schema and must not affect the
            # screen-time aggregate or add media-table reads.
            activity = uuid.uuid4()
            await connection.execute(
                """INSERT INTO media_activities
   (id, client_activity_id, device_id, package_name, app_name, title, first_started_at, last_ended_at, observed_playing_ms)
   VALUES($1,$2,$3,'com.media.app','Media','Title',$4,$5,$6)""",
                activity,
                uuid.uuid4(),
                uuid.UUID(case["devices"][0]["id"]),
                now - datetime.timedelta(hours=2),
                now - datetime.timedelta(hours=1),
                60000,
            )
            await connection.execute(
                """INSERT INTO media_activity_intervals
   (id, client_interval_id, media_activity_id, device_id, started_at, ended_at, played_ms, end_reason)
   VALUES($1,$2,$3,$4,$5,$6,$7,'paused')""",
                uuid.uuid4(),
                uuid.uuid4(),
                activity,
                uuid.UUID(case["devices"][0]["id"]),
                now - datetime.timedelta(hours=2),
                now - datetime.timedelta(hours=1),
                60000,
            )
        finally:
            await connection.close()

        env = {
            **os.environ,
            "VIDI_OVERVIEW_SCREEN_TIME_PROBE": json.dumps(
                {
                    "dsn": migrated,
                    "fixture": str(FIXTURE),
                    "case": FIXTURE_CASE,
                    "teacher": str(teacher),
                }
            ),
        }
        result = await asyncio.to_thread(
            subprocess.run,
            [probe, "-test.run=^TestOverviewScreenTimeMigratedSchemaProbe$", "-test.v"],
            env=env,
            capture_output=True,
            text=True,
            timeout=180,
            check=False,
        )
        assert result.returncode == 0, result.stdout + result.stderr
        assert "PASS" in result.stdout
        # Surface the executed probe so the run log proves the migrated-schema
        # assertion ran instead of being skipped.
        print(result.stdout)
        print(result.stderr)
    finally:
        await admin.execute(f'DROP DATABASE IF EXISTS "{database}" WITH (FORCE)')
        await admin.close()


def test_overview_screen_time_uses_production_migration_chain() -> None:
    dsn = os.getenv("VIDI_TEST_POSTGRES_URL")
    if not dsn:
        pytest.skip("VIDI_TEST_POSTGRES_URL is required for the migration chain test")
    probe = os.getenv("VIDI_TRANSFER_CORE_PROBE")
    if not probe:
        pytest.skip("Build the Core integration test binary and set VIDI_TRANSFER_CORE_PROBE")
    asyncio.run(migrate_and_seed(dsn, probe))
