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

These defaults total **29 per service set**. Every additional process or replica
has its own pool. Core and DNS expire surplus idle connections after one minute,
checked every 30 seconds. Admin uses LIFO reuse and checks connections before use.
Excess requests wait for a connection; larger pools are not a substitute for
measuring query latency and memory use.

NanoMDM's pinned v0.9.0 PostgreSQL backend uses `database/sql` without configuring
a maximum open-connection count. Its supported storage options do not include
pool sizing. NanoMDM, migrations, backups, health probes and operator sessions
must be counted separately; 29 is not a ceiling on the whole installation.
Do not apply an undocumented `storage-options` setting to NanoMDM.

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
`vidi-core-nanomdm` and `vidi-dns`. Alert on sustained connection usage approaching
the usable limit, pool timeouts, idle transactions and container memory pressure.
Reserved superuser slots are only protected from ordinary roles; application
connections using a superuser can consume them too.

The default PostgreSQL container memory limit is 512 MiB. An idle snapshot does
not validate capacity for concurrent analytics queries: query working memory can
be allocated multiple times per query. Load-test representative dashboard and
device traffic before adding workers or raising pool budgets. Include NanoMDM
and operational headroom in that test. If connection demand keeps growing,
evaluate a pooler and its compatibility with session features before rollout.

## Deployment

The pool settings require updated Admin, Core and DNS images and process
restarts. Adding environment variables alone does not change older images with
hardcoded limits. Follow the [production release procedure](production-deployment.md)
and verify the startup pool limits and live connection names after deployment.
Normal application releases do not recreate PostgreSQL; changing its ceiling is
a separate database maintenance operation.

References: [SQLAlchemy pooling](https://docs.sqlalchemy.org/en/20/core/pooling.html),
[pgxpool configuration](https://pkg.go.dev/github.com/jackc/pgx/v5/pgxpool#Config),
[NanoMDM PostgreSQL source](https://github.com/micromdm/nanomdm/blob/54b9eaf13b03e5f5b64965469964717347660fa5/storage/pgsql/postgresql.go),
[PostgreSQL memory settings](https://www.postgresql.org/docs/16/runtime-config-resource.html).
