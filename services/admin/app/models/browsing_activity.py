import uuid
from datetime import datetime

from sqlalchemy import (
    BigInteger,
    DateTime,
    ForeignKey,
    Index,
    Integer,
    Text,
    UniqueConstraint,
    func,
)
from sqlalchemy.dialects.postgresql import UUID
from sqlalchemy.orm import Mapped, mapped_column

from app.database import Base


class BrowsingActivity(Base):
    """A high-confidence, clustered Android browser DNS observation.

    This is intentionally separate from raw DNS diagnostics. Rows exist only
    after the Android client correlated a fresh recognized browser foreground
    snapshot with a short DNS burst; unknown/background DNS never creates one.
    """

    __tablename__ = "browsing_activities"

    id: Mapped[int] = mapped_column(BigInteger, primary_key=True, autoincrement=True)
    device_id: Mapped[uuid.UUID] = mapped_column(
        UUID(as_uuid=True),
        ForeignKey("devices.id", ondelete="CASCADE"),
        nullable=False,
    )
    site: Mapped[str] = mapped_column(Text, nullable=False)
    classification: Mapped[str] = mapped_column(
        Text, nullable=False, default="browsing"
    )
    confidence: Mapped[int] = mapped_column(Integer, nullable=False)
    foreground_package: Mapped[str] = mapped_column(Text, nullable=False)
    started_at: Mapped[datetime] = mapped_column(DateTime(timezone=True), nullable=False)
    last_observed_at: Mapped[datetime] = mapped_column(
        DateTime(timezone=True), nullable=False, server_default=func.now()
    )
    dns_query_count: Mapped[int] = mapped_column(Integer, nullable=False)

    __table_args__ = (
        UniqueConstraint(
            "device_id",
            "site",
            "foreground_package",
            "started_at",
            name="uq_browsing_activities_cluster",
        ),
        Index(
            "ix_browsing_activities_device_started_at",
            "device_id",
            "started_at",
        ),
        Index("ix_browsing_activities_started_at", "started_at"),
    )
