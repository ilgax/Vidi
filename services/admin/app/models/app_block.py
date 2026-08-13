import uuid
from datetime import datetime

from sqlalchemy import (
    CheckConstraint,
    DateTime,
    ForeignKey,
    Index,
    Text,
    UniqueConstraint,
    func,
    text,
)
from sqlalchemy.dialects.postgresql import JSONB, UUID
from sqlalchemy.orm import Mapped, mapped_column

from app.database import Base


class AppBlockRule(Base):
    __tablename__ = "app_block_rules"

    id: Mapped[uuid.UUID] = mapped_column(
        UUID(as_uuid=True),
        primary_key=True,
        default=uuid.uuid4,
        server_default=text("gen_random_uuid()"),
    )
    # Existing Android rows retain package_name. For iOS rows this stores the
    # MDM-reported bundle identifier; platform makes the interpretation explicit.
    platform: Mapped[str] = mapped_column(
        Text, nullable=False, default="android", server_default=text("'android'")
    )
    package_name: Mapped[str] = mapped_column(Text, nullable=False)
    rule_type: Mapped[str] = mapped_column(Text, nullable=False)
    mode: Mapped[str] = mapped_column(Text, nullable=False, default="configured")
    config: Mapped[dict[str, object] | None] = mapped_column(JSONB, nullable=True)
    app_label: Mapped[str | None] = mapped_column(Text, nullable=True)
    created_by: Mapped[uuid.UUID] = mapped_column(
        UUID(as_uuid=True), ForeignKey("users.id", ondelete="CASCADE"), nullable=False
    )
    student_id: Mapped[uuid.UUID | None] = mapped_column(
        UUID(as_uuid=True), ForeignKey("users.id", ondelete="CASCADE"), nullable=True
    )
    device_id: Mapped[uuid.UUID | None] = mapped_column(
        UUID(as_uuid=True), ForeignKey("devices.id", ondelete="CASCADE"), nullable=True
    )
    created_at: Mapped[datetime] = mapped_column(
        DateTime(timezone=True), nullable=False, server_default=func.now()
    )
    updated_at: Mapped[datetime] = mapped_column(
        DateTime(timezone=True), nullable=False, server_default=func.now()
    )

    __table_args__ = (
        CheckConstraint(
            "rule_type IN ('always_block', 'temporary_block', 'daily_allowance', "
            "'weekly_allowance', 'curfew')",
            name="ck_app_block_rules_type",
        ),
        CheckConstraint(
            "platform IN ('android', 'ios')", name="ck_app_block_rules_platform"
        ),
        CheckConstraint(
            "mode IN ('inherit', 'disabled', 'configured')",
            name="ck_app_block_rules_mode",
        ),
        CheckConstraint(
            "(student_id IS NULL AND device_id IS NULL) OR "
            "(student_id IS NOT NULL AND device_id IS NULL) OR "
            "(student_id IS NOT NULL AND device_id IS NOT NULL)",
            name="ck_app_block_rules_scope",
        ),
        Index(
            "uq_app_block_rules_teacher",
            "created_by",
            "platform",
            "package_name",
            "rule_type",
            unique=True,
            postgresql_where=text("student_id IS NULL AND device_id IS NULL"),
        ),
        Index(
            "uq_app_block_rules_student",
            "created_by",
            "student_id",
            "platform",
            "package_name",
            "rule_type",
            unique=True,
            postgresql_where=text("student_id IS NOT NULL AND device_id IS NULL"),
        ),
        Index(
            "uq_app_block_rules_device",
            "created_by",
            "device_id",
            "platform",
            "package_name",
            "rule_type",
            unique=True,
            postgresql_where=text("device_id IS NOT NULL"),
        ),
        Index("ix_app_block_rules_student", "student_id"),
        Index("ix_app_block_rules_device", "device_id"),
    )


class AppBlockAttempt(Base):
    __tablename__ = "app_block_attempts"

    id: Mapped[uuid.UUID] = mapped_column(
        UUID(as_uuid=True),
        primary_key=True,
        default=uuid.uuid4,
        server_default=text("gen_random_uuid()"),
    )
    client_event_id: Mapped[uuid.UUID] = mapped_column(
        UUID(as_uuid=True), nullable=False
    )
    device_id: Mapped[uuid.UUID] = mapped_column(
        UUID(as_uuid=True), ForeignKey("devices.id", ondelete="CASCADE"), nullable=False
    )
    package_name: Mapped[str] = mapped_column(Text, nullable=False)
    app_label: Mapped[str | None] = mapped_column(Text, nullable=True)
    reason: Mapped[str] = mapped_column(Text, nullable=False)
    attempted_at: Mapped[datetime] = mapped_column(
        DateTime(timezone=True), nullable=False
    )
    created_at: Mapped[datetime] = mapped_column(
        DateTime(timezone=True), nullable=False, server_default=func.now()
    )

    __table_args__ = (
        UniqueConstraint(
            "device_id", "client_event_id", name="uq_app_block_attempts_client_event"
        ),
        Index("ix_app_block_attempts_device_attempted", "device_id", "attempted_at"),
    )
