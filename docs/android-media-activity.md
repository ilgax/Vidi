# Android Media Activity

Media Activity is device-observed media playback from every Android
`MediaSession` that Vidi's approved notification listener can see. It is not
YouTube history, Google account history, Chrome history, or account-level
activity: there is no third-party account integration of any kind.

## Collection

`VidiNotificationListenerService` already holds notification-listener access, so
`MediaSessionManager.getActiveSessions()` is available without
`MEDIA_CONTENT_CONTROL`, Device Owner, an additional foreground service, or a
per-app allowlist. `MediaSessionCollector` (see
`android/.../worker/MediaSessionCollector.kt`):

1. enumerates currently active sessions on listener connect;
2. attaches a `MediaController.Callback` to each;
3. inspects current playback state and metadata immediately;
4. subscribes to active-session changes;
5. registers and unregisters callbacks as controllers appear and disappear.

Every controller is keyed by an internal, collision-safe identity derived from
`MediaSession.Token` equality (`MediaSessionIdentityIndex`); hash codes are never
used, so two distinct active tokens can never be conflated. Multiple sessions
can coexist, including multiple sessions from the same package. There is no
hardcoded media package allowlist or denylist and no YouTube/Spotify special
case.

Recording is gated on enrollment. Without a device identity the collector
still observes callbacks cheaply but nothing is recorded or persisted, so media
played while unenrolled can never enter the outbox. Authoritative unenrollment
clears the durable outbox, cancels the media upload work, and stops the
checkpoint cadence. A fresh enrollment resyncs currently active sessions so
observation restarts from that new enrollment point only.

Upload batches are bound to the enrollment that created them. Core generates a
server-side `media_enrollment_generation` UUID on every Android
enrollment/reactivation (even when a reactivated device row reuses the same
signed token payload) and returns it in the enrollment response; an
authenticated heartbeat also returns it so devices enrolled before the field
existed can bind without re-enrolling. Android persists it next to the signed
token and stamps the outbox with it. The upload request carries the captured
token in `X-Device-ID` and the generation in `X-Vidi-Enrollment-Generation`;
the shared auth interceptor never overwrites an explicit `X-Device-ID`, and the
worker re-checks the exact token and generation immediately before sending.
Core authenticates the token normally and additionally requires the generation
to match the current device row, rejecting a mismatch with 409 without
persisting anything. A worker that survived unenrollment can therefore never
authenticate its captured batch under a later enrollment, even after the same
device row is reactivated.

`onListenerDisconnected` and service teardown stop the collector without
touching notification suppression behavior, which remains the only other
consumer of the listener service.

## What counts as Media Time

Only `PlaybackState.STATE_PLAYING` accumulates time. Paused, buffering,
stopped, connecting, skipping, error, none and every other non-PLAYING state do
not. Observed elapsed time uses monotonic `SystemClock.elapsedRealtime()`
deltas; media position changes and playback speed never change Media Time, and
persisted start/end timestamps are normal UTC instants.

Monotonic `elapsedRealtime` is authoritative for duration, and UTC timestamps
are derived from the authenticated Vidi server-time anchor already used by
`TrustedPolicyClock` rather than the user-controlled device wall clock. Each
interval and checkpoint records both its monotonic coordinate and an explicit
Android boot identity (`Settings.Global.BOOT_COUNT`). Coordinates and persisted
anchors may only be projected through an anchor from the same boot; a
previous-boot anchor is never valid merely because the current elapsed clock
later exceeds its old value, and elapsed-value heuristics cannot confuse the two
boots. When a trusted anchor exists, every retained interval and open session
is projected as `trusted_server_time + (interval_elapsed - anchor_elapsed)`, so
wall-clock changes forward or backward have zero effect on duration, ordering or
overlap, and genuine simultaneous sessions keep their exact overlap.

Playback that happens before any trusted anchor is retained locally as
untrusted and never uploads until the immediate post-enrollment heartbeat (or
the next one) supplies a same-boot anchor, at which point the whole local
timeline is re-projected. If the device reboots before that ever happens there
is no trustworthy UTC mapping: those unanchored previous-boot intervals are
discarded rather than uploaded with invented device-wall timestamps.
Already-trusted intervals from a previous boot keep the UTC values that were
established while a valid same-boot anchor existed. Local retention never uses
the device wall clock: trusted intervals use trusted UTC retention, same-boot
untrusted intervals age monotonically, and previous-boot untrusted data is
dropped. Each continuous PLAYING interval's effective span still matches
`played_ms`, which Core validates and normalizes to as well.

## Metadata

Title uses `METADATA_KEY_DISPLAY_TITLE` then `METADATA_KEY_TITLE`. Display
subtitle uses `METADATA_KEY_DISPLAY_SUBTITLE`. Creator uses `METADATA_KEY_ARTIST`
then `METADATA_KEY_AUTHOR`. Duration comes from `METADATA_KEY_DURATION` when
present. Album **names** are never collected. MediaSession artwork is processed
separately as described below. Strings are trimmed, blank strings
become null, and length is bounded without splitting Unicode. The app display
name comes from `PackageManager` with the package name as fallback.

## Merge semantics

Separate PLAYING intervals merge into the same logical Media Activity only when
the package name matches, the exact trimmed non-empty title matches, and the
items are back-to-back in device-wide Media Activity order. There is no time
limit: a pause of three minutes, or overnight, still merges when nothing else
played in between. Both Spotify entries in
`Spotify / "Usseewa"` -> `YouTube / "Video A"` -> `Spotify / "Usseewa"` are
separate activities, and the same title in two different apps never merges.
Null-title lifecycles never merge. Creator/subtitle/duration differences and
metadata enrichment do not split or break a merge.

While PLAYING, a real title change ends the current interval at the
metadata-change instant and starts the new item at the same instant. A session
that starts with no title and later receives its first real title enriches the
existing activity instead of splitting. A blank update after a known title
neither erases the title nor splits.

## Ten-second filter

A logical Media Activity with less than 10,000 ms cumulative observed PLAYING
time is never uploaded. The threshold applies to the merged activity, so two
six-second same-package/same-title intervals separated by a pause merge to
twelve seconds and are retained. A sub-threshold merge-tail item stays pending
so a matching resume can cross the threshold, including across process death.
When a different item becomes the merge tail, the earlier sub-threshold item is
discarded and can never merge again.

## Overlapping sessions

Simultaneous sessions are retained independently. Spotify playing for ten
minutes while YouTube plays for four of those same minutes yields Spotify 10m,
YouTube 4m, and overall Media Time 10m: the overall total is the union of
PLAYING intervals, never the sum. Per-app totals use each app's clipped
intervals, so the sum of app totals may exceed overall Media Time.

## Durability, offline behavior, and idempotency

The collector writes a durable outbox stored in a dedicated DataStore snapshot.
The machine persists the merge tail, finalized activities with their intervals,
and a checkpoint of active playback. The checkpoint cadence is event-driven: it
runs only while the device is enrolled and at least one session is PLAYING, with
one cadence shared by all simultaneous sessions, and stops when the last session
stops or when enrollment ends, so an idle or unenrolled device never schedules
a timer or periodically writes DataStore. A process death
recovers only through the last checkpoint, so the worst case is a small
undercount around the checkpoint, never fabricated hours. If the same
back-to-back package/title qualifies after restart, the new interval continues
the recovered logical activity.

Unsynced valid telemetry is never discarded by a count limit. The local store
has no activity-count cap: records leave only when they are sub-threshold,
fully acknowledged and unable to merge again (non-tail), or past the normal
30-day activity retention. An offline device therefore keeps every uploadable
activity across process restarts and long offline periods.

Uploads run through WorkManager with a connected-network constraint, a short
debounce, and exponential backoff; callbacks never perform network I/O. A single
activity may hold any number of intervals; each request carries at most the
shared per-activity limit of 400 intervals (matching Core's
`mediaActivityMaxIntervals`) and a subset that fits the 256 KiB telemetry body
budget. Remaining intervals stay queued and are sent in later requests. Batches
are acknowledged per interval id, so an activity is only treated as uploaded
once every interval has been acknowledged; the client never truncates unsent
intervals and then acknowledges the whole activity.

Core returns explicit per-interval rejections: a bad interval never poisons
valid siblings, unparseable ids are reported back when safe, duplicates are
handled deterministically by the database unique constraint, and every interval
ends up either committed or rejected. Rejected intervals are removed locally
only after that explicit server rejection.

Batch-level failures never delete valid telemetry. HTTP 413 halves the batch and
per-request interval limits and retries without losing data (and is logged as a
contract mismatch, since the client already enforces 256 KiB). HTTP 400/422
bisect the batch the same way so a single problematic item is isolated; only at
the minimum unit, after retries, are the failing **intervals** quarantined.
Quarantine is interval-scoped: the problematic material is retained locally for
diagnostics but the package + exact title merge identity is never poisoned, so
later playback on the same item uploads normally, and one failing batch can
never suppress unrelated activities. The 10-second threshold is measured over
only the time that is represented or representable server-side: already
acknowledged intervals plus trusted, non-quarantined intervals. Quarantined,
untrusted and removed time never satisfies the threshold, while already
uploaded time does because the server already holds it. Only item-level
`rejected_activity_ids`/`rejected_interval_ids` from an HTTP 200 response remove
exact items. A 409 means Core rotated the enrollment generation; the batch is
abandoned without retry or deletion. Batches carry stable client-generated
activity and interval ids. Offline playback keeps original timestamps and syncs
when connectivity returns; server-side upserts ignore duplicate ids, so retries
and duplicate batches never create duplicate rows. Media Activity upload failure
never blocks or degrades device networking.

A continuously PLAYING session is rolled into a new internal interval at each
one-hour boundary during the existing checkpoint cadence. The logical activity,
package and title do not change, segments are contiguous with no gap, STATE_PLAYING continues uninterrupted,
and total duration is exact. This keeps
uploads flowing while playback continues and keeps every interval far below
Core's defensive 30-day bound.

Retention is enforced on every record, including the merge tail, and runs both
on checkpoint and whenever pending upload state is inspected or reconnected, so
stale offline data is pruned without waiting for a new MediaSession event or the
hourly server pass. Expired intervals are removed and the retained aggregate is
recomputed; the package + exact title merge identity survives indefinitely with
zero intervals so the no-time-limit merge rule still works, while expired
playback can never satisfy the 10-second threshold. Core also rejects
already-expired intervals at ingest instead of briefly storing data outside the
retention window.

## Server and dashboard

Core exposes `POST /api/mdm/checkin/media-activity` for authenticated devices
(the device HMAC token authorizes the request and the server derives the device,
student and teacher ownership from the device row). Admin exposes
`GET /api/teacher/media-activities` with `device_id`/`student_id`, `since`/
`until`, `limit`, and a chronological cursor. The response contains the
timeline items, union-of-interval overall Media Time, and per-app totals; both
timeline items and summary intervals are clipped to the selected range, so an
interval that crosses a boundary contributes only its intersection. Per-app
totals group by the stable package name, using the most recent non-package
display label, so one package produces exactly one total even if its label
changes. Retention runs in Core's existing hourly cleanup loop at interval
level.

The student Activity tab gains an `All | Web | Media` category control and a
`Today | 7 Days | 30 Days` range control. The Media view shows the compact total
and per-app breakdown plus timeline entries of the form
`23:04-23:08 · Spotify / Usseewa / Ado / 4m 12s played`, with `Media playback`
as the neutral fallback when no title is available. Media participates in the
All view. Timeline rows use a fixed 48×48 decorative thumbnail area: media
artwork, then the application icon, then the existing generic music icon. The
summary shows small application icons only, never track/video artwork. No hero
image, foreground-app inference, or content classification is added.

## Privacy

Notification Access is the existing permission boundary. Its in-app string now
states that Vidi records the title and artist of media playing on the device.
Only observed device media activity is described, never account history. No
alerts, no degraded-device status, no media blocking or remote controls, and no
album-name collection are included. Only the normalized thumbnails described
below may leave the device.

## Limitations imposed by Android

- MediaSession metadata is provider-controlled. Some apps publish no title, no
  artist, or only partial display metadata, so entries can legitimately appear
  as `Media playback`.
- Some apps never publish a MediaSession at all, or stop publishing while
  backgrounded; that playback cannot be observed. Android does not guarantee a
  session for every media app.
- `getActiveSessions()` requires an approved notification listener. If access is
  revoked, collection pauses until access returns, with no backfill for the gap.
- MediaSession reports PLAYING as the app describes it; Android does not expose
  an independent verification of actual audio output.

## Artwork and application icons

Artwork comes exclusively from the existing MediaSession metadata, trying usable
bitmaps in order: `DISPLAY_ICON`, `ART`, then `ALBUM_ART`. Album artwork is an
image fallback; album names are still not collected. Only if all bitmap candidates
fail, equivalent `DISPLAY_ICON_URI`, `ART_URI`, and `ALBUM_ART_URI` candidates
are tried in that order. Only locally accessible `content://`,
`android.resource://`, and `file://` sources are read. HTTP/HTTPS artwork is
**never fetched**, on Android or the server. There is no URL proxy, account
integration, YouTube/Google/Spotify API, or source URI storage/transmission.
Each session also obtains its PackageManager application icon, with processing
cached for the lifetime of the process.

A separate background dispatcher decodes and re-encodes each image, strips
metadata, preserves aspect ratio, never upscales, and limits both dimensions to
160 px. Useful transparency produces PNG; otherwise JPEG is preferred. Only
JPEG/PNG bytes of at most 256 KiB are retained; compression quality/dimensions
are reduced if needed. Local URI dimensions are inspected before decoding:
invalid dimensions, sides above 8192 px, or more than 16 megapixels are rejected;
accepted images are sampled before allocation. Unusable candidates fall through
silently. Original/full-resolution images never leave Android.

SHA-256 of the final normalized bytes, represented as 64 lowercase hexadecimal
characters, is the identity. Activity/checkpoint JSON contains nullable
`artwork_sha256` and `app_icon_sha256` references, never image bytes. Late artwork
and new non-null artwork enrich/replace the existing logical activity; blank or
missing updates do not erase known images. Application icons follow the same
non-destructive rule. Neither image affects package/title merge identity, the
10-second threshold, STATE_PLAYING timing, trusted time, or summary union timing.

Android keeps at most 128 pending images in an app-private, enrollment-generation
scoped `media_activity_assets` directory. Successful activity commits durably mark
their images eligible **before** local interval acknowledgement. A separate
WorkManager worker uploads eligible bytes only after ordinary telemetry drains,
using `PUT /api/mdm/checkin/media-assets/{sha256}` with the captured device token
and enrollment generation. The existing JSON request/body budget stays separate.
Temporary image failures leave an independent durable retry queue; permanent
image rejection drops only the image. 201/204 removes pending bytes and marks the
hash uploaded in-process. Restart/recreation may PUT an identical hash again;
the server returns 204. Unenrollment clears files, eligibility, and scheduled
asset work; stale-generation processing and uploads cannot enter a new enrollment.

Core verifies the exact MIME (`image/jpeg` or `image/png`), 256 KiB limit, hash,
image decoding, and 1..160 px dimensions. It accepts a blob only when that device
has a retained activity referencing it; otherwise 425 asks Android to retry.
Invalid images return 400, oversized bodies 413, stale generations 409, new
assets 201, and existing device/hash pairs 204. PostgreSQL stores normalized
bytes in `media_activity_assets`, keyed by `(device_id, sha256)` with device-delete
cascade. Deduplication and lookup are per device, never global. Activity ingest
allows references before their bytes arrive and null updates never erase hashes.

The existing hourly 30-day cleanup removes assets after their last retained
activity reference disappears, preserving assets shared by retained activities.
There is no separate archive and **no backfill**: migrated old rows have null
hashes and continue to use the available fallback.

`GET /api/teacher/media-activities` exposes both hashes. Each package summary
adds `icon_device_id` and `app_icon_sha256` from its most recently observed valid
app icon across the selected devices. Timing/pagination/range clipping are
unchanged. `GET /api/teacher/media-assets/{device_id}/{sha256}` requires teacher
authentication and device ownership, with normal dev/impersonation rules,
`Cache-Control: private, no-store` and `X-Content-Type-Options: nosniff`. Artwork
responses are never stored in the browser HTTP cache; there is no persistent
browser image cache or public artwork URL.
Dashboard images use authenticated blob requests, JPEG/PNG and size validation,
context/device/hash-scoped request deduplication, reference-counted object URLs,
and revocation on release or context change. Load/decode failures fall through
to app icons or the generic placeholder without affecting the timeline.

Deploy migration `7f2a9c1e6b84` before the updated Core/Admin services, then deploy
the dashboard and Android client. Existing clients and null-hash records remain
compatible; no artwork inference or data migration job is required.
