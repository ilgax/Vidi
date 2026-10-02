# App history

The device **Apps** tab lists apps installed on and removed from a student's
device. Version updates are not recorded.

## How events are produced

Core keeps the latest full app list for each device (`device_app_snapshots`)
and compares every new full list with it. An app in the new list but not the
previous one is **installed**; an app missing from the new list is
**removed**. Events are stored in `device_app_events`.

The first list a device sends is only a baseline and records no events.
Otherwise every app would appear as installed on enrollment day. History
therefore starts after the second list. A list older than the stored one
(a delayed result) is ignored.

### iOS

- Full `InstalledApplicationList` results feed history: the teacher's
  **Refresh apps** action and a daily background request.
- The daily request uses the `ios:AppHistory` command purpose. Core asks each
  managed iOS device about once every 23–24 hours (jittered per device), and a
  teacher refresh in that window counts. Its result updates history only; the
  teacher-visible inventory and its operation receipts are unchanged.
- `ios:AppHistory` commands do not raise MDM-failure incidents or change the
  device's app-inventory status.
- Filtered compliance queries (`ios:AppCompliance`) are partial lists and are
  never compared.
- iOS reports no install times, so an event shows the period between the
  previous list and the one that revealed the change.

### Android

- After each successful heartbeat the app lists the apps that have a launcher
  entry and posts them to `POST /api/mdm/checkin/apps`. It uploads only when
  the list (package names and labels) changes, plus once a day, so a lost
  server state heals itself.
- Only launchable apps are visible through the manifest's `LAUNCHER` query, so
  no `QUERY_ALL_PACKAGES` declaration is needed. Background-only packages and
  apps whose launcher entry is disabled are not tracked; hiding or restoring a
  launcher entry looks like a removal or installation.
- An installed event uses the device-reported `firstInstallTime` when it falls
  inside the detection window (10 minutes of clock skew allowed); otherwise it
  shows the window. Removals have no device timestamp and show the window.
- Snapshots are ordered by server receipt time, not the device clock.

## API

`GET /api/teacher/devices/{id}/apps/history?limit=50&before=<id>` returns
owned-device events newest first. `meta.next_before` is the cursor for the next
page and `meta.last_snapshot_at` is the time of the latest list (`null` until
the baseline exists).

## Retention

Events are kept for 90 days. Core's hourly maintenance loop deletes expired
rows in batches. Snapshots and events are deleted with their device.
