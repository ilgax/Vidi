"""Read-only release gate; consumes resolved Compose JSON without logging secrets."""

import asyncio
import json
import re
import sys
from typing import Any

import asyncpg

# Additional to PostgreSQL's protected slots: probes, migrations, backups,
# and emergency operator sessions must not compete with full app pools.
OPERATIONAL_HEADROOM = 20
POOL_SETTINGS = {
    "admin": {"ADMIN_DB_POOL_SIZE": 5, "ADMIN_DB_MAX_OVERFLOW": 5},
    "core": {"CORE_DB_MAX_CONNS": 12, "CORE_NANOMDM_DB_MAX_CONNS": 2},
    "dns": {"DNS_DB_MAX_CONNS": 5},
    "mdm": {"NANOMDM_DB_MAX_CONNS": 8},
}
# The always-running Relay service owns a separate least-privilege connection:
# three policy/telemetry workers plus one authorization refresh connection.
RELAY_CONNECTION_BUDGET = 4


class CapacityError(Exception):
    """An operator-facing error containing only safe capacity metadata."""


def positive_integer(value: Any, name: str, *, allow_zero: bool = False) -> int:
    if not re.fullmatch(r"[0-9]+", str(value)):
        raise CapacityError(f"{name} must be a decimal integer")
    result = int(value)
    if result < (0 if allow_zero else 1) or result > 2147483647:
        raise CapacityError(f"{name} is outside the supported range")
    return result


def connection_budget(config: dict[str, Any]) -> int:
    total = 0
    for name, settings in POOL_SETTINGS.items():
        service = config["services"][name]
        env = service.get("environment", {})
        # Arbitrary commands/entrypoints can fork workers or bypass pool setup.
        if service.get("entrypoint") or (name != "mdm" and service.get("command")):
            raise CapacityError(
                f"{name}: custom commands need a reviewed capacity policy"
            )
        if str(env.get("WEB_CONCURRENCY", "1")) != "1":
            raise CapacityError(
                f"{name}: multiple workers need a reviewed capacity policy"
            )
        replicas = positive_integer(
            service.get("deploy", {}).get("replicas", 1), f"{name} replicas"
        )
        for setting, default in settings.items():
            total += replicas * positive_integer(
                env.get(setting, default),
                setting,
                allow_zero=setting == "ADMIN_DB_MAX_OVERFLOW",
            )
    return total + RELAY_CONNECTION_BUDGET


def verify_capacity(budget: int, maximum: int, reserved: int, used: int) -> None:
    usable = maximum - reserved
    if budget + OPERATIONAL_HEADROOM > usable:
        raise CapacityError(
            f"database capacity unsafe: app budget {budget} + operational headroom "
            f"{OPERATIONAL_HEADROOM} exceeds {usable} usable slots (live limit {maximum})"
        )
    if used >= usable - 10:
        raise CapacityError(
            f"database already under connection pressure: {used}/{usable} slots used"
        )


async def check(config: dict[str, Any]) -> None:
    budget = connection_budget(config)
    from app.config import settings

    # One short-lived connection, not another service-sized pool.
    dsn = settings.DATABASE_URL.replace("postgresql+asyncpg://", "postgresql://", 1)
    conn = await asyncpg.connect(
        dsn,
        timeout=5,
        command_timeout=5,
        server_settings={"application_name": "vidi-capacity-preflight"},
    )
    try:
        row = await conn.fetchrow("""
            SELECT current_setting('max_connections')::int AS maximum,
                   current_setting('superuser_reserved_connections')::int
                     + COALESCE(current_setting('reserved_connections', true), '0')::int AS reserved,
                   (SELECT count(*) FROM pg_stat_activity
                    WHERE backend_type = 'client backend') AS used
        """)
        assert row is not None
        verify_capacity(budget, row["maximum"], row["reserved"], row["used"])
        print(
            f"Database capacity passed: app budget={budget}, operational headroom="
            f"{OPERATIONAL_HEADROOM}, usable={row['maximum'] - row['reserved']}, used={row['used']}"
        )
    finally:
        await conn.close(timeout=5)


def main() -> int:
    try:
        config = json.load(sys.stdin)
        asyncio.run(check(config))
    except CapacityError as exc:
        print(f"Database capacity preflight failed: {exc}", file=sys.stderr)
        return 1
    except Exception as exc:  # noqa: BLE001 -- CLI boundary must never expose secret-bearing tracebacks.
        # Driver/configuration exception text can include credentials.
        print(
            f"Database capacity preflight failed ({type(exc).__name__}); check database reachability and configuration",
            file=sys.stderr,
        )
        return 1
    return 0


if __name__ == "__main__":
    sys.exit(main())
