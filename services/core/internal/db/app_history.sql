-- App history: install and removal events derived by comparing each full app
-- snapshot with the previous one. iOS snapshots come from full
-- InstalledApplicationList results; Android snapshots list launchable apps.
-- The first snapshot for a device is a baseline and records no events.
CREATE TABLE IF NOT EXISTS device_app_snapshots (
    device_id UUID NOT NULL REFERENCES devices(id) ON DELETE CASCADE,
    app_id    TEXT NOT NULL CHECK (length(app_id) BETWEEN 1 AND 255),
    name      TEXT NOT NULL,
    PRIMARY KEY (device_id, app_id)
);
CREATE TABLE IF NOT EXISTS device_app_snapshot_state (
    device_id   UUID PRIMARY KEY REFERENCES devices(id) ON DELETE CASCADE,
    captured_at TIMESTAMPTZ NOT NULL
);
CREATE TABLE IF NOT EXISTS device_app_events (
    id           BIGSERIAL PRIMARY KEY,
    device_id    UUID NOT NULL REFERENCES devices(id) ON DELETE CASCADE,
    app_id       TEXT NOT NULL,
    name         TEXT NOT NULL,
    event        TEXT NOT NULL CHECK (event IN ('installed', 'removed')),
    -- Exact time when the platform reports one; otherwise the event happened
    -- between window_start (previous snapshot) and detected_at.
    occurred_at  TIMESTAMPTZ,
    detected_at  TIMESTAMPTZ NOT NULL,
    window_start TIMESTAMPTZ
);
CREATE INDEX IF NOT EXISTS ix_device_app_events_device ON device_app_events (device_id, detected_at DESC, id DESC);
CREATE INDEX IF NOT EXISTS ix_device_app_events_detected ON device_app_events (detected_at);
