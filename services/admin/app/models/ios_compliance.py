"""Core-owned app compliance metadata. No secret columns enter API schemas.

Core owns DDL, including the cross-service incident_id foreign key. Admin has
no incident mapper; its autogenerate excludes these Core-owned tables.
"""

from sqlalchemy import (
    BigInteger,
    Boolean,
    CheckConstraint,
    Column,
    DateTime,
    ForeignKey,
    ForeignKeyConstraint,
    Index,
    Integer,
    LargeBinary,
    Table,
    Text,
    text,
)
from sqlalchemy.dialects.postgresql import JSONB, UUID

from app.database import Base

IOSComplianceEnrollment = Table(
    "ios_compliance_enrollments",
    Base.metadata,
    Column(
        "device_id",
        UUID,
        ForeignKey("devices.id", ondelete="CASCADE"),
        primary_key=True,
    ),
    Column("generation", UUID, primary_key=True),
    Column("seed_ciphertext", LargeBinary, nullable=False),
    Column("seed_key_version", Text, nullable=False),
    Column("seed_fingerprint", Text, nullable=False),
    Column("visibility", Text, nullable=False, server_default="device"),
    Column("policy_fingerprint", Text, nullable=False, server_default=""),
    Column("requested_apps", JSONB, nullable=False, server_default=text("'{}'")),
    Column(
        "reconcile_at",
        DateTime(timezone=True),
        nullable=False,
        server_default=text("now()"),
    ),
    Column("last_hour", BigInteger, nullable=False, server_default=text("-1")),
    Column("slot_at", DateTime(timezone=True)),
    Column("slot_handled", Boolean, nullable=False, server_default=text("false")),
    Column("was_monitored", Boolean, nullable=False, server_default=text("false")),
    Column("follow_up", Boolean, nullable=False, server_default=text("true")),
    Column("due_since", DateTime(timezone=True)),
    Column("required_at", DateTime(timezone=True)),
    Column("last_success_at", DateTime(timezone=True)),
    Column("last_sequence", BigInteger, nullable=False, server_default=text("0")),
    Column("freshness", Text, nullable=False, server_default="never_checked"),
    Column("ended_at", DateTime(timezone=True)),
    CheckConstraint("visibility IN ('device','limited','unknown')"),
    Index(
        "ios_compliance_due", "reconcile_at", postgresql_where=text("ended_at IS NULL")
    ),
)

IOSComplianceScan = Table(
    "ios_compliance_scans",
    Base.metadata,
    Column("sequence", BigInteger, primary_key=True, autoincrement=True),
    Column("id", UUID, nullable=False, unique=True),
    Column("device_id", UUID, nullable=False),
    Column("generation", UUID, nullable=False),
    Column("command_uuid", UUID, nullable=False, unique=True),
    Column("requested_apps", JSONB, nullable=False),
    Column("policy_fingerprint", Text, nullable=False),
    Column("trigger", Text, nullable=False),
    Column("hourly_slot", BigInteger),
    Column("scheduled_at", DateTime(timezone=True), nullable=False),
    Column(
        "prepared_at",
        DateTime(timezone=True),
        nullable=False,
        server_default=text("clock_timestamp()"),
    ),
    Column("dispatched_at", DateTime(timezone=True)),
    Column("response_at", DateTime(timezone=True)),
    Column("observed_at", DateTime(timezone=True)),
    Column("processed_at", DateTime(timezone=True)),
    Column("result", JSONB),
    Column("state", Text, nullable=False, server_default="prepared"),
    Column("technical_failure", Boolean, nullable=False, server_default=text("false")),
    Column(
        "retry_at",
        DateTime(timezone=True),
        nullable=False,
        server_default=text("now()"),
    ),
    Column("lease_until", DateTime(timezone=True)),
    Column("attempts", Integer, nullable=False, server_default=text("0")),
    ForeignKeyConstraint(
        ["device_id", "generation"],
        [
            "ios_compliance_enrollments.device_id",
            "ios_compliance_enrollments.generation",
        ],
        ondelete="CASCADE",
    ),
    CheckConstraint(
        "state IN ('prepared','pending','not_now','accepted','failed','retired')"
    ),
    Index(
        "ios_compliance_hour",
        "device_id",
        "generation",
        "hourly_slot",
        unique=True,
        postgresql_where=text("hourly_slot IS NOT NULL"),
    ),
    Index(
        "ios_compliance_outstanding",
        "device_id",
        unique=True,
        postgresql_where=text("state IN ('prepared','pending','not_now','accepted')"),
    ),
    Index(
        "ios_compliance_dispatch",
        "retry_at",
        postgresql_where=text("state IN ('prepared','pending','not_now')"),
    ),
    Index(
        "ios_compliance_project",
        "sequence",
        postgresql_where=text("response_at IS NOT NULL AND processed_at IS NULL"),
    ),
    Index("ios_compliance_retention", "processed_at"),
)

IOSComplianceApp = Table(
    "ios_compliance_apps",
    Base.metadata,
    Column("device_id", UUID, primary_key=True),
    Column("generation", UUID, primary_key=True),
    Column("bundle_id", Text, primary_key=True),
    Column("display_name", Text, nullable=False),
    Column("observation", Text, nullable=False, server_default="unknown"),
    Column("first_detected_at", DateTime(timezone=True)),
    Column("last_detected_at", DateTime(timezone=True)),
    Column("observed_at", DateTime(timezone=True)),
    Column("source_sequence", BigInteger, nullable=False, server_default=text("0")),
    Column(
        "applicable_since",
        DateTime(timezone=True),
        nullable=False,
        server_default=text("now()"),
    ),
    Column("applies", Boolean, nullable=False, server_default=text("true")),
    Column("resolution_reason", Text, nullable=False, server_default=""),
    Column("incident_id", UUID),
    ForeignKeyConstraint(
        ["device_id", "generation"],
        [
            "ios_compliance_enrollments.device_id",
            "ios_compliance_enrollments.generation",
        ],
        ondelete="CASCADE",
    ),
    CheckConstraint("observation IN ('unknown','present','absent','installing')"),
    Index(
        "ios_compliance_active_apps",
        "device_id",
        "generation",
        postgresql_where=text("applies"),
    ),
)
