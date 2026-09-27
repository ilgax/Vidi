CREATE TABLE IF NOT EXISTS runner_health_expectations (
    host_name TEXT PRIMARY KEY,
    expected_since TIMESTAMPTZ NOT NULL,
    last_received_at TIMESTAMPTZ,
    expected BOOLEAN NOT NULL DEFAULT false
);
