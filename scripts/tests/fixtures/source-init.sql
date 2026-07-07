CREATE TABLE alembic_version (version_num varchar(32) PRIMARY KEY);
INSERT INTO alembic_version VALUES ('integration_head');

CREATE TABLE users (
    id uuid PRIMARY KEY,
    name text NOT NULL
);
CREATE TABLE devices (
    id uuid PRIMARY KEY,
    student_id uuid REFERENCES users(id)
);
CREATE TABLE enrollment_tokens (
    id uuid PRIMARY KEY,
    student_id uuid REFERENCES users(id)
);
CREATE TABLE dns_logs (
    id uuid PRIMARY KEY,
    device_id uuid REFERENCES devices(id),
    domain text NOT NULL
);

INSERT INTO users VALUES ('00000000-0000-0000-0000-000000000001', 'backup-test');
INSERT INTO devices VALUES ('00000000-0000-0000-0000-000000000002', '00000000-0000-0000-0000-000000000001');
INSERT INTO enrollment_tokens VALUES ('00000000-0000-0000-0000-000000000003', '00000000-0000-0000-0000-000000000001');
INSERT INTO dns_logs VALUES ('00000000-0000-0000-0000-000000000004', '00000000-0000-0000-0000-000000000002', 'example.test');

CREATE DATABASE nanomdm OWNER vidi;
\connect nanomdm
CREATE TABLE nanomdm_schema_meta (
    version text PRIMARY KEY,
    installed_at timestamptz NOT NULL DEFAULT now()
);
CREATE TABLE enrollment (
    id text PRIMARY KEY,
    topic text NOT NULL
);
INSERT INTO nanomdm_schema_meta(version) VALUES ('v0.9.0');
INSERT INTO enrollment VALUES ('device-1', 'com.example.mdm');
