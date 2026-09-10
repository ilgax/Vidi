import uuid
from datetime import datetime

from sqlalchemy import (
    BigInteger,
    CheckConstraint,
    DateTime,
    ForeignKey,
    Index,
    Integer,
    Text,
    func,
    text,
)
from sqlalchemy.dialects.postgresql import UUID
from sqlalchemy.orm import Mapped, mapped_column

from app.database import Base


class ScreenTimeRequest(Base):
    __tablename__ = "screen_time_requests"

    id: Mapped[uuid.UUID] = mapped_column(
        UUID(as_uuid=True),
        primary_key=True,
        default=uuid.uuid4,
        server_default=text("gen_random_uuid()"),
    )
    device_id: Mapped[uuid.UUID] = mapped_column(
        UUID(as_uuid=True),
        ForeignKey("devices.id", ondelete="CASCADE"),
        nullable=False,
    )
    requested_by: Mapped[uuid.UUID] = mapped_column(
        UUID(as_uuid=True),
        ForeignKey("users.id", ondelete="CASCADE"),
        nullable=False,
    )
    status: Mapped[str] = mapped_column(
        Text,
        nullable=False,
        default="pending",
        server_default=text("'pending'"),
    )
    requested_at: Mapped[datetime] = mapped_column(
        DateTime(timezone=True), nullable=False, server_default=func.now()
    )
    expires_at: Mapped[datetime] = mapped_column(
        DateTime(timezone=True), nullable=False
    )
    range_start: Mapped[datetime] = mapped_column(
        DateTime(timezone=True), nullable=False
    )
    range_end: Mapped[datetime] = mapped_column(DateTime(timezone=True), nullable=False)
    completed_at: Mapped[datetime | None] = mapped_column(
        DateTime(timezone=True), nullable=True
    )
    failure_code: Mapped[str | None] = mapped_column(Text, nullable=True)
    captured_at: Mapped[datetime | None] = mapped_column(
        DateTime(timezone=True), nullable=True
    )
    device_timezone: Mapped[str | None] = mapped_column(Text, nullable=True)
    total_foreground_ms: Mapped[int | None] = mapped_column(BigInteger, nullable=True)

    __table_args__ = (
        CheckConstraint(
            "status IN ('pending', 'completed', 'permission_denied', 'failed', 'expired')",
            name="ck_screen_time_requests_status",
        ),
        CheckConstraint(
            "range_end >= range_start", name="ck_screen_time_requests_range_order"
        ),
        CheckConstraint(
            "total_foreground_ms IS NULL OR total_foreground_ms >= 0",
            name="ck_screen_time_requests_total_foreground_ms",
        ),
        CheckConstraint(
            "status <> 'completed' OR (completed_at IS NOT NULL AND total_foreground_ms IS NOT NULL)",
            name="ck_screen_time_requests_completed_fields",
        ),
        Index(
            "ix_screen_time_requests_device_status_expires",
            "device_id",
            "status",
            "expires_at",
        ),
        Index(
            "uq_screen_time_requests_pending_device",
            "device_id",
            unique=True,
            postgresql_where=text("status = 'pending'"),
        ),
    )


class ScreenTimeEntry(Base):
    __tablename__ = "screen_time_entries"

    request_id: Mapped[uuid.UUID] = mapped_column(
        UUID(as_uuid=True),
        ForeignKey("screen_time_requests.id", ondelete="CASCADE"),
        primary_key=True,
    )
    package_name: Mapped[str] = mapped_column(Text, primary_key=True)
    app_label: Mapped[str | None] = mapped_column(Text, nullable=True)
    foreground_ms: Mapped[int] = mapped_column(BigInteger, nullable=False)
    app_category: Mapped[int | None] = mapped_column(Integer, nullable=True)

    __table_args__ = (
        CheckConstraint(
            "app_category IS NULL OR app_category BETWEEN 0 AND 255",
            name="ck_screen_time_entries_app_category",
        ),
        CheckConstraint(
            "foreground_ms > 0",
            name="ck_screen_time_entries_foreground_ms",
        ),
    )
