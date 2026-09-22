import uuid
from datetime import datetime

from sqlalchemy import (
    BigInteger,
    CheckConstraint,
    DateTime,
    ForeignKey,
    Index,
    Integer,
    LargeBinary,
    Text,
    UniqueConstraint,
    func,
    text,
)
from sqlalchemy.dialects.postgresql import UUID
from sqlalchemy.orm import Mapped, mapped_column

from app.database import Base


class MediaActivity(Base):
    """A logical device-observed media item built from PLAYING intervals.

    Package name plus the trimmed title are the merge identity. The row is
    created by Core ingestion only from Android MediaSession observations and
    stores only normalized artwork references, never album names or account history.
    """

    __tablename__ = "media_activities"

    id: Mapped[uuid.UUID] = mapped_column(
        UUID(as_uuid=True),
        primary_key=True,
        default=uuid.uuid4,
        server_default=text("gen_random_uuid()"),
    )
    client_activity_id: Mapped[uuid.UUID] = mapped_column(
        UUID(as_uuid=True), nullable=False
    )
    device_id: Mapped[uuid.UUID] = mapped_column(
        UUID(as_uuid=True),
        ForeignKey("devices.id", ondelete="CASCADE"),
        nullable=False,
    )
    package_name: Mapped[str] = mapped_column(Text, nullable=False)
    app_name: Mapped[str] = mapped_column(Text, nullable=False)
    title: Mapped[str | None] = mapped_column(Text, nullable=True)
    creator: Mapped[str | None] = mapped_column(Text, nullable=True)
    subtitle: Mapped[str | None] = mapped_column(Text, nullable=True)
    artwork_sha256: Mapped[str | None] = mapped_column(Text, nullable=True)
    app_icon_sha256: Mapped[str | None] = mapped_column(Text, nullable=True)
    media_duration_ms: Mapped[int | None] = mapped_column(BigInteger, nullable=True)
    first_started_at: Mapped[datetime] = mapped_column(
        DateTime(timezone=True), nullable=False
    )
    last_ended_at: Mapped[datetime] = mapped_column(
        DateTime(timezone=True), nullable=False
    )
    observed_playing_ms: Mapped[int] = mapped_column(BigInteger, nullable=False)
    created_at: Mapped[datetime] = mapped_column(
        DateTime(timezone=True), nullable=False, server_default=func.now()
    )
    updated_at: Mapped[datetime] = mapped_column(
        DateTime(timezone=True), nullable=False, server_default=func.now()
    )

    __table_args__ = (
        CheckConstraint(
            "artwork_sha256 IS NULL OR artwork_sha256 ~ '^[0-9a-f]{64}$'",
            name="ck_media_activities_artwork_sha256",
        ),
        CheckConstraint(
            "app_icon_sha256 IS NULL OR app_icon_sha256 ~ '^[0-9a-f]{64}$'",
            name="ck_media_activities_app_icon_sha256",
        ),
        Index(
            "ix_media_activities_device_artwork_sha256", "device_id", "artwork_sha256"
        ),
        Index(
            "ix_media_activities_device_app_icon_sha256", "device_id", "app_icon_sha256"
        ),
        CheckConstraint(
            "observed_playing_ms >= 0",
            name="ck_media_activities_observed_playing_ms",
        ),
        CheckConstraint(
            "media_duration_ms IS NULL OR media_duration_ms >= 0",
            name="ck_media_activities_media_duration_ms",
        ),
        CheckConstraint(
            "last_ended_at >= first_started_at",
            name="ck_media_activities_bounds",
        ),
        UniqueConstraint(
            "device_id",
            "client_activity_id",
            name="uq_media_activities_client_activity",
        ),
        Index(
            "ix_media_activities_device_first_started_at",
            "device_id",
            "first_started_at",
        ),
        Index("ix_media_activities_last_ended_at", "last_ended_at"),
    )


class MediaActivityInterval(Base):
    """One observed continuous STATE_PLAYING stretch of a media activity."""

    __tablename__ = "media_activity_intervals"

    id: Mapped[uuid.UUID] = mapped_column(
        UUID(as_uuid=True),
        primary_key=True,
        default=uuid.uuid4,
        server_default=text("gen_random_uuid()"),
    )
    client_interval_id: Mapped[uuid.UUID] = mapped_column(
        UUID(as_uuid=True), nullable=False
    )
    media_activity_id: Mapped[uuid.UUID] = mapped_column(
        UUID(as_uuid=True),
        ForeignKey("media_activities.id", ondelete="CASCADE"),
        nullable=False,
    )
    device_id: Mapped[uuid.UUID] = mapped_column(
        UUID(as_uuid=True),
        ForeignKey("devices.id", ondelete="CASCADE"),
        nullable=False,
    )
    started_at: Mapped[datetime] = mapped_column(
        DateTime(timezone=True), nullable=False
    )
    ended_at: Mapped[datetime] = mapped_column(DateTime(timezone=True), nullable=False)
    played_ms: Mapped[int] = mapped_column(BigInteger, nullable=False)
    end_reason: Mapped[str] = mapped_column(Text, nullable=False)
    created_at: Mapped[datetime] = mapped_column(
        DateTime(timezone=True), nullable=False, server_default=func.now()
    )

    __table_args__ = (
        CheckConstraint("played_ms >= 0", name="ck_media_activity_intervals_played_ms"),
        CheckConstraint(
            "ended_at > started_at", name="ck_media_activity_intervals_ordering"
        ),
        CheckConstraint(
            "char_length(end_reason) BETWEEN 1 AND 32",
            name="ck_media_activity_intervals_end_reason",
        ),
        UniqueConstraint(
            "media_activity_id",
            "client_interval_id",
            name="uq_media_activity_intervals_client",
        ),
        Index(
            "ix_media_activity_intervals_media_activity_id",
            "media_activity_id",
            "started_at",
        ),
        Index(
            "ix_media_activity_intervals_device_started_at",
            "device_id",
            "started_at",
        ),
        Index("ix_media_activity_intervals_ended_at", "ended_at"),
    )


class MediaActivityAsset(Base):
    """Immutable normalized bytes, deduplicated within their originating device."""

    __tablename__ = "media_activity_assets"

    device_id: Mapped[uuid.UUID] = mapped_column(
        UUID(as_uuid=True),
        ForeignKey("devices.id", ondelete="CASCADE"),
        primary_key=True,
    )
    sha256: Mapped[str] = mapped_column(Text, primary_key=True)
    mime_type: Mapped[str] = mapped_column(Text, nullable=False)
    width: Mapped[int] = mapped_column(Integer, nullable=False)
    height: Mapped[int] = mapped_column(Integer, nullable=False)
    byte_size: Mapped[int] = mapped_column(Integer, nullable=False)
    body: Mapped[bytes] = mapped_column(LargeBinary, nullable=False)
    created_at: Mapped[datetime] = mapped_column(
        DateTime(timezone=True), nullable=False, server_default=func.now()
    )

    __table_args__ = (
        CheckConstraint("sha256 ~ '^[0-9a-f]{64}$'", name="ck_media_assets_sha256"),
        CheckConstraint(
            "mime_type IN ('image/jpeg', 'image/png')", name="ck_media_assets_mime"
        ),
        CheckConstraint(
            "width BETWEEN 1 AND 160 AND height BETWEEN 1 AND 160",
            name="ck_media_assets_dimensions",
        ),
        CheckConstraint(
            "byte_size BETWEEN 1 AND 262144 AND octet_length(body) = byte_size",
            name="ck_media_assets_size",
        ),
    )
