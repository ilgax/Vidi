# Multiple passkeys per account

Vidi already stored independent WebAuthn credentials in `passkey_credentials`;
there were no single-passkey columns on `users` to migrate. The apparent
one-passkey limitation came from the account UI hiding registration once any
credential existed. The previous UI also displayed credential IDs, lacked
renaming/usage dates, and could fall back to deleting every credential.

## Data and migration

`User 1 -> N PasskeyCredential` remains the source of truth. Each row has its own
globally unique binary credential ID, CBOR public key, counter, UUID, owner,
AAGUID, and creation time. The existing owner index and `ON DELETE CASCADE`
foreign key remain in place: permanent account purge removes its credentials;
disabling an account retains them and prevents login.

Alembic revision `e3f4a5b6c7d8` (after `d2e3f4a5b6c7`) adds:

- `name`: non-null text, default `Passkey`.
- `transports`: non-null PostgreSQL text array, default empty.
- `last_used_at`: nullable timestamp with time zone.
- `device_type` and `backed_up`: nullable verified WebAuthn backup metadata.

Existing rows keep their IDs, owners, public keys, counters, AAGUIDs and creation
times exactly. Unknown historical metadata stays null/empty; successful login
fills verified state and usage time for only the credential used. No credentials
are copied, overwritten or deleted. Existing accounts above the new 10-key limit
retain every key and can still authenticate, rename and remove them.

## Ceremonies and security

Registration continues to require the existing active teacher/dev JWT session.
The account UI always operates on the signed-in account, even when a dev has an
impersonation session elsewhere. The API rejects management of an impersonated
account, and derives ownership from authentication, never a client `user_id`.

Registration includes all existing credential IDs in `excludeCredentials` and
inserts a new row. The database uniqueness constraint rejects duplicate IDs,
including simultaneous registration across accounts, without reassignment.
The 10-key limit is checked at begin and again at completion while holding the
owner row lock. Registration, rename and removal serialize on that owner lock.
Active role and session version are rechecked after obtaining it.

Discoverable login still accepts any credential by its raw credential ID and
checks `userHandle` against its owner. Newly created credentials require resident
key support because this login flow is usernameless. Both ceremonies now require
user verification server-side as well as in browser options. Authentication uses
the selected row's public key and locked counter, preserving zero-counter
authenticators while rejecting non-increasing positive counters. Backup
eligibility cannot change once known; backup state can. Only successful login
updates that key's counter/state and `last_used_at`. JWT claims, expiry, refresh,
auth-version invalidation, teacher/dev access and password recovery are unchanged.

Challenges retain the existing five-minute DB-backed, atomic single-use design.
Registration keys bind the ceremony to the owner and session; login keys use a
separate namespace. A failed verification still consumes its challenge.

Deletion requires the current password on every request, with the same password
verification used by account updates and a five-attempts-per-minute rate limit.
Vidi's remaining methods are password login and admin-assisted password reset;
there are no separate email-login/recovery-code methods. The last key can be
removed only with a verified password and a nonblank login name on an active
teacher/dev account. A hash alone is not treated as proof of a usable password.
An unavailable/incorrect password blocks deletion; existing account recovery must
be used first. Renaming/deleting another owner's UUID returns 404. Deletion does
not revoke already-issued sessions, consistent with the previous session policy.

## Management API and dashboard

All paths below are under `/api/auth/passkey` and require authentication:

| Action | Contract |
| --- | --- |
| List | `GET /credentials`: `data` array of `id`, `name`, `created_at`, `last_used_at`, `transports`, `device_type` |
| Add | Existing `POST /register/begin` and `/register/complete`; complete accepts optional `name` (up to 100 characters) |
| Rename | `PATCH /credentials/{id}` with `{ "name": "My laptop" }`; returns management metadata |
| Remove | `DELETE /credentials/{id}` with `{ "current_password": "..." }`; returns `data: null` |

Management IDs are database UUIDs. Public keys, raw credential IDs, counters and
AAGUIDs are not returned in management responses. Registration options still
contain the credential IDs needed by WebAuthn itself. Names are trimmed,
user-authoritative text; no physical device name is inferred from the browser.

The account settings card uses the existing dialog/menu/button components and
English/Turkish translations. Every key has its own name and last-used date,
falling back to its added date. Add remains available below the limit; rename
and password-confirmed removal target one UUID. Failed loading, cancellation,
duplicates, the limit, invalid passwords and unsafe final removal have explicit
error states. Successful changes refresh the list and passkey status.

## Canonical domain migration and domain-bound passkeys

Passkeys are intentionally the one domain-bound dashboard surface. The
canonical Vidi origin (`VIDI_DOMAIN`, for example `vidi.example.com`) and the
alternate personalized frontend origin (`PANEL_DOMAIN`, for example
`panel.example.com`) serve the same dashboard build, but WebAuthn requires an
exact relying-party identity. Vidi keeps the existing teacher RP:

- `RP_ID` and `RP_ORIGIN` remain on the personalized panel hostname where
  existing credentials were registered. Existing teacher passkeys stay valid
  there; no credential migration, additional RP ID, or Host-derived RP
  selection is introduced.
- On the canonical Vidi origin, password login and the full dashboard/API work
  normally. The frontend receives the configured passkey origin
  (`VITE_PASSKEY_ORIGIN`) at build time and deliberately does not start a panel
  RP ceremony from that origin.
- The login page replaces the passkey action with a link to the equivalent
  login page on the configured passkey origin. Account settings show a
  “Passkey domain” row naming that host, state that the listed passkeys belong
  to it, and disable adding while still allowing listing, renaming, and
  password-confirmed removal of existing credentials.
- Sessions, cookies, and local storage remain separate per browser origin: no
  cross-domain token handoff, SSO bridge, or automatic session transfer exists.

The RP identity continues to come only from trusted deployment configuration in
`services/admin/app/routers/passkey.py`; request `Host`/`Origin` headers never
select it.

## Android developer portal

The hidden Android developer portal can use the same discoverable WebAuthn
credentials as the dashboard. The app uses Android Credential Manager with
`preferImmediatelyAvailableCredentials=false`, so an explicit user action may
select a local passkey, a synced passkey, a roaming USB/NFC security key, or a
hybrid credential provider. Developers can explicitly configure the legacy ring
pattern alone or alongside the passkey factor in either order.

Android developer authentication uses Core-owned ordered factor transactions,
with passkeys required by default. Admin verifies the existing credential against
the configured production app origin; Core issues a scoped, opaque portal
capability only after every required factor completes. Remote controls use a
separate short browser passkey elevation. See [Developer controls](developer-controls.md)
for factor policies, desired/actual state, app association and migration behavior.

## Deployment and rollback

1. Run the normal production database backup and migration process.
2. Run `alembic upgrade head` in the Admin environment before starting the new
   Admin image. The additive migration takes a PostgreSQL table DDL lock; deploy
   within the normal migration window. It uses constant defaults and performs
   no credential rewrite/backfill.
3. Deploy the matching Admin and dashboard/proxy builds together. The old
   management list internals and bulk-delete endpoint are intentionally retired;
   old raw-ID deletion requests fail safely. Refresh open account settings tabs.
   Login and registration endpoint shapes remain compatible.
4. Confirm existing credential counts and login, then check two physical
   authenticators against the configured production RP ID/origin. RP identity
   must not change during deployment.

For application rollback, keep the additive columns: the old application can
read the same original credentials. If a schema downgrade is necessary, first
stop all new application instances. Downgrade only removes the new management
metadata; it retains every credential and current counter. Names, transports and
usage history would be lost, so prefer retaining the additive schema.

## Verification

- Full Admin suite, including auth/security and PostgreSQL lifecycle/migration
  checks: **313 passed**. Run from a clean source copy because an unrelated
  existing test recursively scans ignored local tool caches for service-account
  filenames. The working-checkout run had 312 passes and that one cache-related
  failure; the clean copy passed all tests.
- Passkey tests include real ES256 attestations/assertions and PostgreSQL
  transactions, with migration preservation/rollback, independent A/B login and
  deletion in both orders, counters/timestamps, duplicate races, the 10-key race,
  cross-account ownership, impersonation, challenge expiry/replay/mixups,
  required UV, backup state, zero counters, session revocation and account purge.
  Set `VIDI_TEST_POSTGRES_URL` to run the PostgreSQL cases; the existing Admin CI
  job already supplies it.
- Dashboard production build, Vue/TypeScript checks, localization contracts,
  service-worker syntax and all **229 frontend tests** passed. Added UI and store
  tests cover list/add/rename/remove, fresh-password confirmation, cancellation,
  errors, the limit and surviving-key status.
- Admin Ruff lint, formatting of changed Python files, mypy (54 source files),
  and `git diff --check` passed.
- Local Chromium browser smoke test used two separate CTAP2 virtual
  authenticators, the built dashboard, real Admin auth/passkey routes and an
  isolated PostgreSQL schema. Both registered through the UI and independently
  logged in; rename and password-confirmed deletion succeeded; the surviving
  credential logged in again. Desktop/mobile and confirmation-dialog screenshots
  were visually inspected.
- Physical Windows Hello, iCloud/Android synchronization and hardware security
  key ceremonies, and production deployment, were **not performed** locally.
