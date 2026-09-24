# Teacher Device Details and Activity migration

The teacher boundary is device state and management versus historical activity.
Technical investigation stays in developer tools. Existing collection and policy
semantics remain authoritative.

## Audit of the existing DeviceDetailView

| Existing feature | Destination | Preservation |
| --- | --- | --- |
| Identity, owner, platform, model, OS, management contact | Overview | Compact device summary |
| Enrollment/removal state | Overview and Settings | Existing management actions |
| Android protection checklist | Protection | Server-derived teacher vocabulary |
| VPN recovery and DNS retry | Protection | Existing endpoints and capability gates |
| Remote lock/unlock, message, image and duration | Settings | Existing secure-lock handling |
| Play Integrity verdicts/errors | Internal device tools | Full technical details retained |
| Android screen-time snapshot, chart, refresh and polling | Activity / Screen Time | Existing component logic and collection APIs |
| Android browser-aware activity | Activity / Network | Existing browser classification and query |
| Android profile switching | Activity / Overview | Bounded chronological events and original detail panel |
| iOS inventory, battery and storage | Overview / Apps | Existing inventory and refresh APIs |
| iOS installed apps and automatic/manual refresh | Apps | Existing refresh state machine retained |
| iOS banned-app compliance and remediation | Apps | Existing compliance actions |
| iOS profile integrity and repair | Protection | Teacher-readable summary; detailed state internal |
| Relay state, authentication, certificate configuration | Internal device tools | Original developer UI retained |
| Per-device Relay override | Internal Settings | Existing developer-only permission retained |
| DNS statistics and top domains | Activity / Network | Scoped server query |
| DNS historical rows | Activity / Network and Blocks | Bounded server pagination |
| Media timeline (previously on student Activity) | Activity / Media | Existing interval/merge and totals semantics |
| App block attempts | Activity / Blocks | Existing rows, separate from access requests |
| Device app policy overrides | Settings | Existing app-policy editor |
| Incident summary | Protection | Alerts remain a separate area |
| Dev portal toggle, purge, identifiers and Blackbox links | Internal device tools | Developer role gate, never impersonated teacher |

## API design

The activity read model unions bounded, authorized reads of the existing tables;
it does not introduce event storage or change collectors. Each source applies
teacher ownership, device/student/group and time predicates before its LIMIT.
The recent endpoint always returns at most five mixed events. Global pages use
stable cursors and a date range. Technical reasons are projected to a fixed
teacher vocabulary, while the stored source records remain unchanged.

Navigation context lives in paths and query parameters. Opaque panel device
references continue through the existing privacy middleware. The old device URL
remains Overview; activity hashes redirect to the corresponding filtered page.

## Routes and API changes

- `/devices/:id` remains Overview. `/apps`, `/protection`, and `/settings` are
  durable device subroutes. Legacy activity hashes and activity subpaths redirect.
- `/activity/{overview,screen-time,media,network,blocks}` shares URL-backed
  `group_id`, `student_id`, `device_id`, and date filters. The old student Activity
  tab enters the same surface with its student selected.
- Admin adds `GET /api/teacher/activity/recent` (required device; five events),
  `GET /api/teacher/activity` (cursor pages; 100 maximum; 30-day default and
  90-day maximum range), and `GET /api/teacher/activity/network-summary`.
  Existing Media and Browsing/DNS queries gain the same authorized group scope.
- Core adds device `/protection` and `/apps-summary` read projections. Existing
  screen-time aggregate/history queries accept scope/date filters, and
  `screen-time?summary=true` returns refresh metadata without app-usage entries.
  `app-blocking?include_attempts=false` avoids loading history in device settings.
- Protection maps existing health evidence to `healthy`, `device`, `vidi`, or
  `offline`, and explicitly advertises applicable recovery capabilities. Stale
  Android health is uncertain. Intentionally disabled optional protection is
  unavailable without being attributed to an outage. Neither telemetry nor
  enforcement state is rewritten by this projection.
- Teacher HTTP/WebSocket responses remove diagnostic reasons and identifiers;
  raw Relay status and network-activity endpoints require a real developer and
  reject impersonated sessions. `/protection` is a separate teacher-safe contract.
  Raw records and the developer-only `/operations/devices/:id` remain.
- Migration `e6f7a8b9c0d1` (after the artwork/operations merge `9a5b2c3d4e60`) adds concurrent time indexes for Relay, app blocks, and
  profile-switch histories. Media and Timescale DNS retain their existing time
  indexes. No new event table or collector is introduced.

## Validation and compatibility

Regression coverage includes bounded mixed ordering and cursor ties, scoped SQL
joins with cross-tenant fixtures, HTTP ownership rejection, category/reason
redaction, the four protection classifications and recovery gates, URL navigation,
existing iOS inventory refresh and compact operation observation, and the relocated screen-time charts and
Media interval summaries. The local preview uses synthetic data for these routes.
Android app counts continue to mean apps observed in retained usage reports;
the UI does not claim those reports are a complete installed-app inventory.


## Rebase integration

Current master includes Media artwork (#56) and durable operations (#55). Global
Media preserves authenticated device-scoped artwork/icon caching, summary icon
metadata, asset authorization, and all interval merge semantics. Moved inventory,
screen-time, lock, and protection actions retain durable operation receipts.

Relay destination-minute buckets are authoritative for matching ordinary iOS DNS
activity. A device/domain/minute correlated SQL predicate suppresses the supporting
DNS event before per-source limits and pagination. DNS blocks, uncovered periods,
and Android DNS remain visible; stored DNS telemetry and health are untouched.
Correlation deliberately ignores the pagination cursor so DNS cannot reappear on
later pages after its matching Relay event has been returned.

The original proposed Activity revision `d5e6f7a8b9c0` collided with #55's landed
operation-metadata revision. Activity now uses `e6f7a8b9c0d1` after master’s merge
head `9a5b2c3d4e60`, which already includes artwork revision `7f2a9c1e6b84`.
