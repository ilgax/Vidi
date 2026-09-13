"""Real signal/locking acceptance against an explicitly provided test PostgreSQL."""

import asyncio
import json
import os
import uuid

import pytest
from vidi_ops import database
from vidi_ops.contracts import canonical

pytestmark = pytest.mark.skipif(
    not os.environ.get("VIDI_TEST_OPERATIONS_POSTGRES_URL"),
    reason="Provide an isolated test PostgreSQL for database recovery acceptance",
)


def test_real_blocker_cancellation_termination_identity_recheck_and_privacy(tmp_path):
    import asyncpg

    async def acceptance():
        url = os.environ["VIDI_TEST_OPERATIONS_POSTGRES_URL"]
        db_name = "operations_fixture_" + uuid.uuid4().hex
        admin = await asyncpg.connect(url)
        connections, tasks = [], []
        await admin.execute(f'CREATE DATABASE "{db_name}"')

        async def connect(app):
            conn = await asyncpg.connect(
                url,
                database=db_name,
                server_settings={"application_name": app, "statement_timeout": "15000"},
            )
            connections.append(conn)
            return conn

        class LiveRunner:
            def run(self, command, **kwargs):
                assert (
                    command[:-1] == database.command(lambda *args: list(args), "")[:-1]
                )

                async def query():
                    conn = await asyncpg.connect(
                        url,
                        database=db_name,
                        server_settings={
                            "application_name": "vidi-operations",
                            "statement_timeout": "5000",
                        },
                    )
                    try:
                        rows = await conn.fetch(command[-1])
                        return 0, "\n".join(
                            "t"
                            if row[0] is True
                            else "f"
                            if row[0] is False
                            else row[0]
                            for row in rows
                        )
                    finally:
                        await conn.close()

                return asyncio.run(query())

        runner = LiveRunner()
        compose = lambda *args: list(args)

        async def inspect():
            return await asyncio.to_thread(
                database.inspect, runner, compose, tmp_path, "revision"
            )

        async def signal(data, session, action="cancel_database_query"):
            return await asyncio.to_thread(
                database.recover,
                runner,
                compose,
                tmp_path,
                "revision",
                action,
                {"inspection_id": data["inspection_id"], "target": session["target"]},
            )

        async def wait_blocked(pid):
            for _ in range(100):
                if await admin.fetchval(
                    "SELECT cardinality(pg_blocking_pids($1))>0", pid
                ):
                    return
                await asyncio.sleep(0.02)
            pytest.fail("Fixture never acquired its blocking lock")

        try:
            core, waiter = await connect("vidi-core"), await connect("vidi-dns")
            protected = await connect("private-application-name-canary")
            await core.execute(
                "CREATE TABLE users(id int, note text); INSERT INTO users VALUES (1,'private-student-payload-canary')"
            )
            lock_id = 718230
            # This active application query holds a transaction lock and blocks a
            # second session. Neither its text nor application rows may be exposed.
            await core.execute("BEGIN; SELECT pg_advisory_xact_lock(718230)")
            sleeping = asyncio.create_task(
                core.execute("SELECT pg_sleep(12) /* private-query-text-canary */")
            )
            waiting = asyncio.create_task(
                waiter.execute("SELECT pg_advisory_xact_lock(718230)")
            )
            tasks += [sleeping, waiting]
            await wait_blocked(waiter.get_server_pid())
            data = await inspect()
            serialized = canonical(data)
            assert all(
                canary not in serialized
                for canary in (
                    "private-application-name-canary",
                    "private-student-payload-canary",
                    "private-query-text-canary",
                    db_name,
                )
            )
            session = next(
                item
                for item in data["sessions"]
                if item["pid"] == core.get_server_pid()
            )
            assert (
                session["blocking_count"] == 1
                and session["can_cancel"]
                and session["can_terminate"]
            )
            assert any(table["name"] == "users" for table in data["tables"])
            assert (await signal(data, session))["data"]["outcome"] == "signal_sent"
            with pytest.raises(asyncpg.QueryCanceledError):
                await sleeping
            await waiting
            await core.execute("ROLLBACK")
            assert (await inspect())["summary"]["blocked"] == 0

            # A new query/state after inspection invalidates the old target even
            # if the PID and backend are still the same and still hold a lock.
            await core.execute(f"BEGIN; SELECT pg_advisory_xact_lock({lock_id})")
            waiting = asyncio.create_task(
                waiter.execute(f"SELECT pg_advisory_xact_lock({lock_id})")
            )
            tasks.append(waiting)
            await wait_blocked(waiter.get_server_pid())
            data = await inspect()
            session = next(
                item
                for item in data["sessions"]
                if item["pid"] == core.get_server_pid()
            )
            assert not session["can_cancel"] and session["can_terminate"]
            with pytest.raises(ValueError):
                await signal(data, session)
            await core.execute("SELECT 1")
            assert (await signal(data, session, "terminate_database_session"))["data"][
                "outcome"
            ] == "not_sent"
            assert not core.is_closed()
            # Tampering with cached backend-start identity also cannot signal it.
            data = await inspect()
            session = next(
                item
                for item in data["sessions"]
                if item["pid"] == core.get_server_pid()
            )
            cache = json.loads((tmp_path / "database-inspection.json").read_text())
            target = next(
                item
                for item in cache["sessions"]
                if item["pid"] == core.get_server_pid()
            )
            target["backend_start_us"] = "1"
            (tmp_path / "database-inspection.json").write_text(canonical(cache))
            assert (await signal(data, session, "terminate_database_session"))["data"][
                "outcome"
            ] == "not_sent"
            data = await inspect()
            session = next(
                item
                for item in data["sessions"]
                if item["pid"] == core.get_server_pid()
            )
            assert (await signal(data, session, "terminate_database_session"))["data"][
                "outcome"
            ] == "signal_sent"
            await waiting
            for _ in range(100):
                if core.is_closed():
                    break
                await asyncio.sleep(0.01)
            assert core.is_closed()

            # Unknown/backup/maintenance clients remain visible as protected even
            # when they are positively identified as a lock blocker.
            await protected.execute("BEGIN; SELECT pg_advisory_xact_lock(718231)")
            waiting = asyncio.create_task(
                waiter.execute("SELECT pg_advisory_xact_lock(718231)")
            )
            tasks.append(waiting)
            await wait_blocked(waiter.get_server_pid())
            data = await inspect()
            session = next(
                item
                for item in data["sessions"]
                if item["pid"] == protected.get_server_pid()
            )
            assert (
                session["application"] == "other"
                and not session["can_cancel"]
                and not session["can_terminate"]
            )
            with pytest.raises(ValueError):
                await signal(data, session, "terminate_database_session")
            await protected.execute("ROLLBACK")
            await waiting
        finally:
            for conn in connections:
                await conn.close()
            await asyncio.gather(*tasks, return_exceptions=True)
            await admin.execute(f'DROP DATABASE "{db_name}"')
            await admin.close()

    asyncio.run(acceptance())
