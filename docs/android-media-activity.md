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
clears the durable outbox, and a fresh enrollment resyncs currently active
sessions so observation restarts from that new enrollment point only.

`onListenerDisconnected` and service teardown stop the collector without
touching notification suppression behavior, which remains the only other
consumer of the listener service.

## What counts as Media Time

Only `PlaybackState.STATE_PLAYING` accumulates time. Paused, buffering,
stopped, connecting, skipping, error, none and every other non-PLAYING state do
not. Observed elapsed time uses monotonic `SystemClock.elapsedRealtime()`
deltas; media position changes and playback speed never change Media Time, and
persisted start/end timestamps are normal UTC instants.

Monotonic duration is authoritative for the persisted representation: a
continuous PLAYING interval's effective wall-clock span is always
`started_at + played_ms` (with a 1 ms floor). Core normalizes incoming intervals
to the same invariant after validating client ordering and a bounded maximum
interval. A wall-clock jump forward during playback therefore cannot fabricate
Media Time, a jump backward cannot remove it, ranges still clip correctly, and
`observed_playing_ms` always agrees with the interval union. A real continuous
PLAYING interval longer than 24 hours is rejected as implausible.

## Metadata

Title uses `METADATA_KEY_DISPLAY_TITLE` then `METADATA_KEY_TITLE`. Display
subtitle uses `METADATA_KEY_DISPLAY_SUBTITLE`. Creator uses `METADATA_KEY_ARTIST`
then `METADATA_KEY_AUTHOR`. Duration comes from `METADATA_KEY_DURATION` when
present. Album and artwork are never read, persisted, or uploaded; artwork
bitmaps/URIs never cross the collector. Strings are trimmed, blank strings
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
runs only while at least one session is PLAYING, with one cadence shared by all
simultaneous sessions, and stops when the last session stops, so an idle device
never schedules a timer or periodically writes DataStore. A process death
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
intervals and then acknowledges the whole activity. Batches carry stable
client-generated activity and interval ids. Offline playback keeps original
timestamps and syncs when connectivity returns; server-side upserts ignore
duplicate ids, so retries and duplicate batches never create duplicate rows.
Media Activity upload failure never blocks or degrades device networking.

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
All view. No album, artwork, thumbnails, foreground status, or content
classification is shown.

## Privacy

Notification Access is the existing permission boundary. Its in-app string now
states that Vidi records the title and artist of media playing on the device.
Only observed device media activity is described, never account history. No
alerts, no degraded-device status, no media blocking or remote controls, and no
album/artwork collection are part of V1.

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