"""Core-owned remediation history; excluded from Alembic autogeneration."""

from sqlalchemy import (
    Boolean,
    CheckConstraint,
    Column,
    DateTime,
    ForeignKey,
    ForeignKeyConstraint,
    Index,
    Integer,
    Table,
    Text,
    text,
)
from sqlalchemy.dialects.postgresql import UUID

from app.database import Base

IOSAppRemediationDevice = Table(
    "ios_app_remediation_devices",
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

IOSAppRemediation = Table(
    "ios_app_remediations",
    Base.metadata,
    Column("id", UUID, primary_key=True),
    Column("device_id", UUID, nullable=False),
    Column("generation", UUID, nullable=False),
    Column("bundle_id", Text, nullable=False),
    Column("state", Text, nullable=False, server_default="confirming"),
    Column("rejection_count", Integer, nullable=False, server_default=text("0")),
    Column(
        "automatic_attempts_exhausted",
        Boolean,
        nullable=False,
        server_default=text("false"),
    ),
    Column("manual_attempt", Boolean, nullable=False, server_default=text("false")),
    Column("next_retry_at", DateTime(timezone=True)),
    Column("confirmation_at", DateTime(timezone=True)),
    Column("confirmation_command_uuid", UUID),
    Column("takeover_command_uuid", UUID),
    Column("removal_command_uuid", UUID),
    Column("current_command_uuid", UUID),
    Column("last_managed_state", Text, nullable=False, server_default=""),
    Column("reason", Text, nullable=False, server_default=""),
    Column(
        "started_at",
        DateTime(timezone=True),
        nullable=False,
        server_default=text("clock_timestamp()"),
    ),
    Column(
        "updated_at",
        DateTime(timezone=True),
        nullable=False,
        server_default=text("clock_timestamp()"),
    ),
    Column(
        "reconcile_at",
        DateTime(timezone=True),
        nullable=False,
        server_default=text("now()"),
    ),
    Column("completed_at", DateTime(timezone=True)),
    Column("canceled_at", DateTime(timezone=True)),
    Column("notified_at", DateTime(timezone=True)),
    ForeignKeyConstraint(
        ["device_id", "generation"],
        [
            "ios_compliance_enrollments.device_id",
            "ios_compliance_enrollments.generation",
        ],
        ondelete="CASCADE",
    ),
    CheckConstraint("rejection_count>=0"),
    CheckConstraint(
        "state IN ('confirming','confirmed','management_requested','awaiting_user','managed','removal_ready','removal_requested','verifying_removal','removed','rejected','exhausted','canceled','failed')"
    ),
    Index(
        "ios_app_remediation_authority",
        "device_id",
        "generation",
        "bundle_id",
        unique=True,
        postgresql_where=text("completed_at IS NULL"),
    ),
    Index(
        "ios_app_remediation_due",
        "reconcile_at",
        postgresql_where=text("completed_at IS NULL"),
    ),
)

Index(
    "ios_app_remediation_history",
    IOSAppRemediation.c.device_id,
    IOSAppRemediation.c.generation,
    IOSAppRemediation.c.bundle_id,
    IOSAppRemediation.c.started_at.desc(),
)

IOSAppRemediationCommand = Table(
    "ios_app_remediation_commands",
    Base.metadata,
    Column("command_uuid", UUID, primary_key=True),
    Column(
        "episode_id",
        UUID,
        ForeignKey("ios_app_remediations.id", ondelete="CASCADE"),
        nullable=False,
    ),
    Column("kind", Text, nullable=False),
    Column(
        "prepared_at",
        DateTime(timezone=True),
        nullable=False,
        server_default=text("clock_timestamp()"),
    ),
    Column("dispatched_at", DateTime(timezone=True)),
    Column("delivered_at", DateTime(timezone=True)),
    Column("processed_at", DateTime(timezone=True)),
    Column("retired_at", DateTime(timezone=True)),
    CheckConstraint(
        "kind IN ('confirm','takeover','status','removal_confirm','remove','verify')"
    ),
)

Index("ios_app_remediation_command_episode", IOSAppRemediationCommand.c.episode_id)
