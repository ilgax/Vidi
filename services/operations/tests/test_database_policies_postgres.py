"""Actual Timescale policies, data effects and concurrent-review acceptance."""

import asyncio
import copy
import json
import os
import time
import uuid
from concurrent.futures import ThreadPoolExecutor

import pytest
from vidi_ops import database_policies as policies
from vidi_ops.database import command

pytestmark = pytest.mark.skipif(
    not os.environ.get("VIDI_TEST_OPERATIONS_TIMESCALE_URL"),
    reason="Provide an isolated TimescaleDB for policy acceptance",
)


@pytest.fixture
def native(tmp_path):
    import asyncpg

    url = os.environ["VIDI_TEST_OPERATIONS_TIMESCALE_URL"]
    name = "policy_fixture_" + uuid.uuid4().hex

    async def query(sql, *, database=None, execute=False):
        connection = await asyncpg.connect(
            url,
            database=database,
            server_settings={
                "application_name": "vidi-operations",
                "statement_timeout": "5000",
                "lock_timeout": "1000",
            },
        )
        try:
            return await (
                connection.execute(sql) if execute else connection.fetchval(sql)
            )
        finally:
            await connection.close()

    asyncio.run(query(f'CREATE DATABASE "{name}"', execute=True))

    class Native:
        state = tmp_path
        last_error = None

        async def connect(self):
            return await asyncpg.connect(url, database=name)

        def sql(self, sql, *, execute=False):
            return asyncio.run(query(sql, database=name, execute=execute))

        def compose(self, *args):
            return list(args)

        def run(self, args, **kwargs):
            assert args[:-1] == command(self.compose, "")[:-1]
            self.calls.append(args[-1])
            try:
                result = self.sql(args[-1], execute=args[-1].startswith("DO "))
                return 0, "" if args[-1].startswith("DO ") else str(result)
            except asyncpg.PostgresError as error:
                self.last_error = str(error)
                return 1, "fixture database command rejected"

        def inspect(self, **kwargs):
            return policies.inspect(
                self, self.compose, self.state, "revision", **kwargs
            )

        def repair(self, data, kind, **kwargs):
            return policies.repair(
                self,
                self.compose,
                self.state,
                "revision",
                {"inspection_id": data["inspection_id"], "policy": kind},
                **kwargs,
            )

    fixture = Native()
    fixture.calls = []
    try:
        fixture.sql(
            """CREATE EXTENSION IF NOT EXISTS timescaledb;
CREATE TABLE dns_logs(device_id uuid NOT NULL, queried_at timestamptz NOT NULL, hostname text);
SELECT create_hypertable('dns_logs','queried_at',chunk_time_interval=>INTERVAL '1 day');
INSERT INTO dns_logs SELECT gen_random_uuid(),now()-make_interval(days=>days),'student-payload-'||gen_random_uuid()::text FROM unnest(ARRAY[45,10,1]) days;""",
            execute=True,
        )
        yield fixture
    finally:
        asyncio.run(query(f'DROP DATABASE "{name}" WITH (FORCE)', execute=True))


def test_missing_policies_restored_and_real_jobs_preserve_recent_data(native):
    data = native.inspect()
    assert data["available"] and data["table_supported"], native.last_error
    assert data["retention_eligible"] == 1
    assert data["compression_eligible"] == 2
    assert all(p["job_id"] is None and p["can_repair"] for p in data["policies"])
    assert "student-payload" not in json.dumps(data)
    result = native.repair(data, "compression")
    assert result["exit_code"] == 0, (result, native.last_error)
    data = result["data"]
    compression = next(p for p in data["policies"] if p["kind"] == "compression")
    assert compression["ready"] and compression["last_run"] == "Unknown"
    # The actual metadata repair does not synchronously alter stored rows/chunks.
    assert native.sql("SELECT count(*) FROM dns_logs") == 3
    assert data["compressed_chunks"] == 0
    native.sql(f"CALL run_job({compression['job_id']})", execute=True)
    assert native.inspect()["compressed_chunks"] == 2
    result = native.repair(native.inspect(), "retention")
    assert result["exit_code"] == 0, result
    retention = next(p for p in result["data"]["policies"] if p["kind"] == "retention")
    assert native.sql("SELECT count(*) FROM dns_logs") == 3
    native.sql(f"CALL run_job({retention['job_id']})", execute=True)
    assert native.sql("SELECT count(*) FROM dns_logs") == 2
    assert native.sql("SELECT min(queried_at)>now()-interval '30 days' FROM dns_logs")


def test_disabled_drifted_policy_retains_job_identity_and_observed_history(native):
    result = native.repair(native.inspect(), "compression")
    assert result["exit_code"] == 0, result
    before = next(p for p in result["data"]["policies"] if p["kind"] == "compression")
    native.sql(f"CALL run_job({before['job_id']})", execute=True)
    native.sql(
        f"SELECT alter_job({before['job_id']},scheduled=>false,config=>jsonb_set(config,'{{compress_after}}','\"14 days\"')) FROM timescaledb_information.jobs WHERE job_id={before['job_id']}"
    )
    data = native.inspect()
    drifted = next(p for p in data["policies"] if p["kind"] == "compression")
    assert not drifted["ready"] and not drifted["scheduled"]
    result = native.repair(data, "compression")
    assert result["exit_code"] == 0, result
    restored = next(p for p in result["data"]["policies"] if p["kind"] == "compression")
    assert restored["ready"] and restored["job_id"] == before["job_id"]
    assert restored["total_runs"] == drifted["total_runs"]
    assert restored["total_failures"] == drifted["total_failures"]
    assert restored["last_success_at"] == drifted["last_success_at"]


def test_expiry_review_drift_and_replay_do_not_repair_a_different_state(native):
    data = native.inspect(clock=lambda: 1000)
    for now in (999, 1061):
        with pytest.raises(ValueError, match="inspect again"):
            native.repair(data, "retention", clock=lambda now=now: now)
    # A concurrent schema change invalidates review inside the database transaction.
    native.sql("ALTER TABLE dns_logs ADD COLUMN changed boolean", execute=True)
    result = native.repair(data, "retention", clock=lambda: 1001)
    assert result["exit_code"] == 1 and result["outcome_unknown"]
    assert (
        native.sql(
            "SELECT count(*) FROM timescaledb_information.jobs WHERE proc_name='policy_retention'"
        )
        == 0
    )
    with pytest.raises(ValueError, match="inspect again"):
        native.repair(data, "retention", clock=lambda: 1002)
    fresh = native.inspect()
    assert native.repair(fresh, "retention")["exit_code"] == 0
    with pytest.raises(ValueError, match="inspect again"):
        native.repair(fresh, "retention")


def test_review_compares_concurrent_policy_changes_and_protects_custom_jobs(native):
    result = native.repair(native.inspect(), "retention")
    assert result["exit_code"] == 0, result
    data = native.inspect()
    job = next(p for p in data["policies"] if p["kind"] == "retention")
    native.sql(f"SELECT alter_job({job['job_id']},scheduled=>false)")
    assert native.repair(data, "retention")["exit_code"] == 1
    assert (
        native.sql(
            f"SELECT scheduled FROM timescaledb_information.jobs WHERE job_id={job['job_id']}"
        )
        is False
    )
    native.sql(
        "CREATE FUNCTION public.custom_check(jsonb) RETURNS void LANGUAGE plpgsql AS $$ BEGIN NULL; END $$",
        execute=True,
    )
    native.sql(
        f"SELECT alter_job({job['job_id']},check_config=>'public.custom_check'::regproc)"
    )
    data = native.inspect()
    protected = next(p for p in data["policies"] if p["kind"] == "retention")
    assert not protected["job_supported"] and not protected["can_repair"]
    with pytest.raises(ValueError, match="inspect again"):
        native.repair(data, "retention")
    assert "custom_check" not in json.dumps(data)
    # A failed refresh cannot leave a usable older review behind.
    valid = copy.deepcopy(data)
    native.run = lambda *args, **kwargs: (1, "private diagnostic")
    assert not native.inspect()["available"]
    with pytest.raises(ValueError, match="inspect again"):
        native.repair(valid, "compression")


def test_running_job_guard_and_actual_failed_history_survive_repair(native):
    result = native.repair(native.inspect(), "compression")
    assert result["exit_code"] == 0, (result, native.last_error)
    job_id = next(
        p["job_id"] for p in result["data"]["policies"] if p["kind"] == "compression"
    )

    async def fail_scheduled_job():
        blocker = await native.connect()
        try:
            await blocker.execute("BEGIN; LOCK TABLE dns_logs IN ACCESS EXCLUSIVE MODE")
            await asyncio.to_thread(
                native.sql,
                f"SELECT alter_job({job_id},next_start=>now(),max_runtime=>interval '2 seconds')",
            )
            deadline = time.monotonic() + 90
            saw_running = False
            while time.monotonic() < deadline:
                data = await asyncio.to_thread(native.inspect)
                job = next(p for p in data["policies"] if p["kind"] == "compression")
                if job["job_state"] == "Running":
                    saw_running = True
                    assert not job["can_repair"]
                    with pytest.raises(ValueError, match="inspect again"):
                        await asyncio.to_thread(native.repair, data, "compression")
                if job["total_failures"] > 0 and job["job_state"] != "Running":
                    assert saw_running
                    return job
                await asyncio.sleep(0.1)
            pytest.fail(f"Scheduled job did not report its forced timeout: {job}")
        finally:
            await blocker.execute("ROLLBACK")
            await blocker.close()

    failed = asyncio.run(fail_scheduled_job())
    assert failed["last_run"] == "Failed"
    result = native.repair(native.inspect(), "compression")
    assert result["exit_code"] == 0, (result, native.last_error)
    after = next(p for p in result["data"]["policies"] if p["kind"] == "compression")
    assert after["job_id"] == job_id and after["ready"]
    assert after["last_run"] == "Failed"
    assert after["total_failures"] == failed["total_failures"] > 0
    assert native.sql("SELECT count(*) FROM dns_logs") == 3


def test_competing_reviewed_repairs_commit_only_once(native, tmp_path):
    data = native.inspect()
    paths = [tmp_path / "first", tmp_path / "second"]
    for path in paths:
        path.mkdir()
        (path / "database-policies.json").write_text(json.dumps(data))
    args = {"inspection_id": data["inspection_id"], "policy": "retention"}
    with ThreadPoolExecutor(max_workers=2) as threads:
        results = list(
            threads.map(
                lambda path: policies.repair(
                    native, native.compose, path, "revision", args
                ),
                paths,
            )
        )
    assert sorted(r["exit_code"] for r in results) == [0, 1]
    assert (
        native.sql(
            "SELECT count(*) FROM timescaledb_information.jobs WHERE hypertable_name='dns_logs' AND proc_name='policy_retention'"
        )
        == 1
    )
    assert native.sql("SELECT count(*) FROM dns_logs") == 3
