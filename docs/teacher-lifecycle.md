# Teacher lifecycle

`PUT /api/dev/teachers/{id}` with `is_active=false` disables an owned teacher.
It keeps `created_by`, students, devices, policies and history; increments
`auth_version`, clears the legacy FCM token, deletes browser FCM registrations,
and expires unused enrollment tokens. Enabling still checks active login-name
uniqueness. Previously revoked sessions and enrollment tokens are not restored.
The deprecated `DELETE /api/dev/teachers/{id}` remains a reversible Disable alias;
it no longer creates orphan accounts. Neither operation hard-deletes anything.

`DELETE /api/dev/teachers/{id}/purge` permanently removes a disabled teacher.
Only devs can call it. The teacher must belong to that dev, or be an inactive
legacy teacher with `created_by IS NULL`. Active orphans, another dev's teachers,
students and dev accounts are excluded. Active owned teachers return 400 and
must be disabled first. Missing or disallowed teachers return 404.

Owned students cause 409 with `detail.code=teacher_owns_students` and
`detail.student_count` unless `cascade_students=true` is explicitly supplied.
The successful DataResponse contains `purged` and `students_deleted`.
Both pages display the owned count; a cascade requires a second dialog and the
exact displayed teacher name. A stale-count 409 asks for fresh consent.
`GET /api/dev/users` adds `student_count` and `can_purge` for this flow.

The teacher row is locked against enable/disable and new FK-backed student
inserts. Student advisory locks match Core's lifecycle locks, then student and
device rows are locked. Deletions and `teacher.purged` commit together; any
cleanup, FK or audit error rolls back and is never reported as success. Audit
events use text identifiers without FKs and contain IDs/counts/explicit cascade
choice, not credentials or names. Disable and Enable write `teacher.disabled`
and `teacher.enabled` in their account transaction.

## FK and data audit

The audit covered Admin models and Alembic, including the initial schema,
`b9e4d3c2a1f0` cascade changes and `d1a2b3c4e5f6` ownership SET NULL change;
Core's `migrate.go`, `vpn_resilience.go`, `incidents.sql`, `incidents_review.sql`
and `ios_compliance.sql`; authentication, DNS cache, device removal, passkeys,
NanoMDM schema and its separate database connection.

| Data | Purge behavior |
| --- | --- |
| `users.created_by` | SET NULL is **not** a student cascade. Owned students are explicitly deleted only after consent, before the teacher. Other account types are never selected for deletion. |
| `devices`, inline device push credentials | Student FK cascade. Core identity/dev-mode caches are invalidated first; unavailable Core cleanup fails with 503 before commit. |
| `enrollment_tokens`, `schedules`, `block_rules`, `category_policies`, `app_block_rules` | Audited user/device FK cascades delete owned capabilities and policy rows. |
| `student_groups`, `student_group_members` | Teacher/student/group FK cascades. |
| `teacher_branding` | Teacher FK cascade. The uploaded images remain in shared storage like lock images. |
| `screen_time_requests`, `screen_time_entries`, `vpn_recovery_requests`, `dns_retry_requests` | Requester/device/request FK cascades. Pending DNS retries are expired on student transfer. |
| `user_fcm_tokens`, `passkey_credentials` | User FK cascades. JWT sessions require an existing active user and matching auth version. |
| `passkey_challenges` | Explicit deletion of `reg:{user_id}` entries; anonymous authentication challenges have no account owner and expire after five minutes. |
| `dns_logs`, `browsing_activities`, `app_block_attempts`, `alerts`, `android_user_switch_events` | Device FK cascades. |
| `dns_log_receipts` | No device FK: explicitly deleted before deleting users/devices. |
| `incidents`, `incident_observation_receipts` | Explicitly remove student/device incidents and their receipts before SET NULL FKs lose their identifiers. Unrelated system incidents remain. |
| `incident_events`, `incident_affected`, `incident_acknowledgements`, `incident_mutes`, `incident_preferences`, `incident_user_locales`, `incident_deliveries`, `incident_delivery_tokens`, `incident_delivery_rejections`, `incident_recovery_receipts`, `incident_switch_projection` | Audited incident/user/device/repair-job/switch-event cascades. Shared incident root references intentionally SET NULL. |
| Vidi `mdm_commands`, inventories, profiles, installed apps, repair tokens/jobs, `ios_native_clients`, `ios_compliance_enrollments/scans/apps` | Audited device/generation FK cascades; iOS offboarding boundary below applies. |
| `audit_events` | Retained; actor/target IDs are text, so audit history survives deletion. |
| `system_settings`, shared uploaded lock images, DNS plugin cache | Not teacher-owned records. DNS cache stores answers by domain, not user identity. Existing retention applies to shared assets and logs. |

## iOS offboarding boundary

NanoMDM enrollment certificates, push credentials, queues and command results
live in a **separate database**, with no FK to Vidi's users/devices. Its Core
connection is read-only. A Vidi transaction cannot atomically delete that state
or remove a management profile from a physical device.

Purge therefore returns 409 `ios_offboarding_required` while any owned iOS
device record remains, including removed records. Complete iOS offboarding
before removing those records and purging the account. This endpoint does not
claim to erase NanoMDM history or uninstall profiles. A coordinated NanoMDM
deletion workflow is separate work; simply marking an iOS device removed does
not satisfy this guard.

No migration or automatic legacy cleanup is added. Existing disabled orphan
teachers remain until a dev explicitly purges them.

## Validation

Backend route/predicate tests cover ownership and role exclusions, explicit
cascade consent, legacy accounts, active-state rejection and fail-closed cleanup.
PostgreSQL tests use isolated schemas, Admin model FK definitions, actual
unmapped Alembic table definitions, and Core DDL to exercise real cascades and
audit-failure rollback. Set `VIDI_TEST_POSTGRES_URL` to an expendable PostgreSQL
database and run `pytest tests/test_teacher_lifecycle_postgres.py`; the existing
Admin CI job provisions this database. Dashboard interaction tests exercise both
pages, typed confirmation, cancellation, duplicate prevention and ownership 409s.
