# NanoMDM PostgreSQL fixture

`nanomdm-v0.9.0-schema.sql` is the unmodified
[PostgreSQL schema](https://github.com/micromdm/nanomdm/blob/54b9eaf13b03e5f5b64965469964717347660fa5/storage/pgsql/schema.sql)
from the deployment-pinned NanoMDM v0.9.0 commit
`54b9eaf13b03e5f5b64965469964717347660fa5`.
SHA-256: `33480889eb1154d1213ebba7d99b39fe1f02533266a23733a9b0b2500aceed6b`.
Its upstream MIT license is included as `nanomdm-LICENSE`.

The integration fixture applies this schema, including its real TEXT results,
timezone-less TIMESTAMP columns, constraints, queue view and update triggers.
It then executes the marked compliance clock/view SQL directly from
`services/mdm/init-db.sh`, testing both fresh creation and upgrade of the
previous five-column view. The Core connection assumes a restricted role and
uses a non-UTC session timezone. No raw-table read grant is added for Core.

[StoreCommandReport](https://github.com/micromdm/nanomdm/blob/54b9eaf13b03e5f5b64965469964717347660fa5/storage/pgsql/queue.go)
inserts or updates `command_results`; its default/trigger stamps receipt using
the writer session's timezone. Compose now explicitly sets that session to UTC.
