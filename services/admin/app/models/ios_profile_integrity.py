"""Safe metadata and runtime controls owned by Core migrations."""

from sqlalchemy import (
    CheckConstraint,
    Column,
    DateTime,
    ForeignKey,
    Integer,
    Table,
    Text,
    text,
)
from sqlalchemy.dialects.postgresql import JSONB, UUID

from app.database import Base

IOSBootstrapProfileExpectation = Table(
    "ios_bootstrap_profile_expectations",
    Base.metadata,
    Column(
        "device_id",
        UUID,
        ForeignKey("devices.id", ondelete="CASCADE"),
        primary_key=True,
    ),
    Column("enrollment_generation", UUID, primary_key=True),
    Column("manifest", JSONB, nullable=False),
    Column("format_version", Integer, nullable=False, server_default=text("1")),
    CheckConstraint("format_version=1"),
    Column(
        "created_at",
        DateTime(timezone=True),
        nullable=False,
        server_default=text("now()"),
    ),
)
IOSProfileIntegrity = Table(
    "ios_profile_integrity",
    Base.metadata,
    Column(
        "device_id",
        UUID,
        ForeignKey("devices.id", ondelete="CASCADE"),
        primary_key=True,
    ),
    Column("generation", UUID, primary_key=True),
    Column("identifier", Text, primary_key=True),
    Column("ownership", Text, nullable=False),
    CheckConstraint("ownership IN ('managed','bootstrap')"),
    Column("state", Text, nullable=False),
    CheckConstraint(
        "state IN ('current','missing','outdated','drifted','intentionally_absent','unknown')"
    ),
    Column("observed_at", DateTime(timezone=True), nullable=False),
    Column("first_drift_at", DateTime(timezone=True)),
    Column("last_drift_at", DateTime(timezone=True)),
    Column("dimensions", JSONB, nullable=False, server_default=text("'{}'")),
    Column("repair_command_uuid", UUID),
)
IOSProfileRepairDevice = Table(
    "ios_profile_repair_devices",
    Base.metadata,
    Column(
        "device_id",
        UUID,
        ForeignKey("devices.id", ondelete="CASCADE"),
        primary_key=True,
    ),
    Column("runtime_override", Text, nullable=False, server_default="inherit"),
    CheckConstraint("runtime_override IN ('inherit','enabled','disabled')"),
)
