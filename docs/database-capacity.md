# Database connection capacity

PostgreSQL runs with a 100-connection ceiling in production Compose. This is a
server resource limit, not a limit on enrolled students or dashboard sessions.
Service pools reuse connections between requests.

## Default budgets

| Process | Maximum connections | Idle behavior | Environment setting |
| --- | ---: | --- | --- |
| Admin | 10 | Retains at most 5; 5 overflow connections close on return | `ADMIN_DB_POOL_SIZE=5`, `ADMIN_DB_MAX_OVERFLOW=5` |
| Core, application database | 12 | Keeps a minimum of 1; surplus idle connections expire | `CORE_DB_MAX_CONNS=12` |
| Core, NanoMDM reader | 2 | Keeps a minimum of 1; surplus idle connections expire | `CORE_NANOMDM_DB_MAX_CONNS=2` |
| DNS | 5 | Keeps a minimum of 1; surplus idle connections expire | `DNS_DB_MAX_CONNS=5` |
| NanoMDM | 8 | Retains at most 2; surplus idle connections expire after one minute | `NANOMDM_DB_MAX_CONNS=8` |
| Relay | 4 | 3 policy/telemetry workers; 1 authorization refresh; separate least-privilege role | fixed contract (no pool-size variable) |

These defaults total **41 per service set** (37 application pools plus Relay's
fixed 4-connection contract). Every additional process or replica
has its own pool. Core and DNS expire surplus idle connections after one minute,
checked every 30 seconds. Admin uses LIFO reuse and checks connections before use.
Excess requests wait for a connection; larger pools are not a substitute for
measuring query latency and memory use.

NanoMDM's pinned v0.9.0 backend has no upstream pool-sizing option. The Vidi image
applies a checked source patch and runs pool tests during its build. A source
upgrade that no longer accepts the patch fails the image build. Older images do
not enforce this cap. Migrations, backups, health probes and operator sessions
still consume additional connections.

## Check live usage

From `/opt/vidi`, run a single read-only snapshot without printing SQL text or
credentials. `-X -P pager=off` avoids leaving an interactive pager connected.

```bash
docker exec -i postgres sh -c 'exec psql -X -P pager=off -v ON_ERROR_STOP=1 -U "$POSTGRES_USER" -d "$POSTGRES_DB"' <<'SQL'
SHOW max_connections;
SHOW superuser_reserved_connections;
SELECT application_name, client_addr, state, count(*) AS connections
FROM pg_stat_activity
WHERE backend_type = 'client backend'
GROUP BY 1, 2, 3 ORDER BY connections DESC;
SQL
docker stats --no-stream postgres
```

Connections from updated services are named `vidi-admin`, `vidi-core`,
`vidi-core-nanomdm`, `vidi-dns` and `vidi-mdm`.

Core samples capacity every 30 seconds using its existing pool, with a five-second
deadline. At 80% of usable connections, or when a transaction has remained idle
for over one minute, it opens a developer-only `database_degraded` System Alert.
Five minutes of healthy samples resolve the warning. This does not claim proven
student impact and does not send teacher push notifications. Pressure and probe
failures also produce structured logs. A failed probe never counts as recovery.

The incident store shares PostgreSQL: it cannot guarantee alert delivery during
a complete database outage. Independently monitor `/api/health`, container memory,
pool timeouts and the `database capacity monitor failed` log signal outside this
stack. External monitoring/notification delivery is not provisioned by this change.
Core's health probe has a three-second database deadline.

Reserved superuser slots are only protected from ordinary roles; application
connections using a superuser can consume them too.

The default PostgreSQL container memory limit is 512 MiB. An idle snapshot does
not validate capacity for concurrent analytics queries: query working memory can
be allocated multiple times per query. Load-test representative dashboard and
device traffic before adding workers or raising pool budgets. Include NanoMDM
and operational headroom in that test. If connection demand keeps growing,
evaluate a pooler and its compatibility with session features before rollout.

## Deployment

The pool settings require updated Admin, Core, DNS and NanoMDM images and process
restarts. Adding environment variables alone does not change older images with
hardcoded limits. Follow the [production release procedure](production-deployment.md)
and verify the startup pool limits and live connection names after deployment.
Normal application releases do not recreate PostgreSQL; changing its ceiling is
a separate database maintenance operation.

Before stopping writers, the release script streams resolved Compose settings to
a read-only capacity gate in the target Admin image. It counts pool overrides and
replicas, rejects custom worker commands and unsupported worker counts, and checks
the **live** PostgreSQL ceiling. The full application budget plus 20 operational
slots must fit after subtracting PostgreSQL's reserved slots. The gate also stops
a release when fewer than 11 usable slots remain free. It never raises the server
limit automatically. The 20-slot allowance is a deployment policy, not a database
reservation; unrelated clients can still consume it. Manual deployments that skip
the release script also skip this guard.

Temporary server/network failures during dashboard session restoration retain
the saved token and show a retry screen. Only a rejected session (401) clears it;
student/developer access checks still apply after restoration.

References: [SQLAlchemy pooling](https://docs.sqlalchemy.org/en/20/core/pooling.html),
[pgxpool configuration](https://pkg.go.dev/github.com/jackc/pgx/v5/pgxpool#Config),
[NanoMDM PostgreSQL source](https://github.com/micromdm/nanomdm/blob/54b9eaf13b03e5f5b64965469964717347660fa5/storage/pgsql/postgresql.go),
[PostgreSQL memory settings](https://www.postgresql.org/docs/16/runtime-config-resource.html).
