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

Every controller is keyed by its `MediaSession.Token`, so multiple sessions can
coexist, including multiple sessions from the same package. There is no
hardcoded media package allowlist or denylist and no YouTube/Spotify special
case.

`onListenerDisconnected` and service teardown stop the collector without
touching notification suppression behavior, which remains the only other
consumer of the listener service.

## What counts as Media Time

Only `PlaybackState.STATE_PLAYING` accumulates time. Paused, buffering,
stopped, connecting, skipping, error, none and every other non-PLAYING state do
not. Observed elapsed time uses monotonic `SystemClock.elapsedRealtime()`
deltas; media position changes and playback speed never change Media Time, and
persisted start/end timestamps are normal UTC instants.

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
and an approximately 30-second checkpoint of active playback. A process death
recovers only through the last checkpoint, so the worst case is a small
undercount around the checkpoint, never fabricated hours. If the same
back-to-back package/title qualifies after restart, the new interval continues
the recovered logical activity.

Uploads run through WorkManager with a connected-network constraint, a short
debounce, and exponential backoff; callbacks never perform network I/O. Batches
carry stable client-generated activity and interval ids. Offline playback keeps
original timestamps and syncs when connectivity returns; server-side upserts
ignore duplicate ids, so retries and duplicate batches never create duplicate
rows. Media Activity upload failure never blocks or degrades device networking.
Local unsynced data is pruned with the same 30-day activity horizon.

## Server and dashboard

Core exposes `POST /api/mdm/checkin/media-activity` for authenticated devices
(the device HMAC token authorizes the request and the server derives the device,
student and teacher ownership from the device row). Admin exposes
`GET /api/teacher/media-activities` with `device_id`/`student_id`, `since`/
`until`, `limit`, and a chronological cursor. The response contains the
timeline items, union-of-interval overall Media Time, and per-app totals; items
crossing a range boundary are clipped. Retention runs in Core's existing hourly
cleanup loop at interval level.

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