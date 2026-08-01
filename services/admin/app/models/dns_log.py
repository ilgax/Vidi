import uuid
from datetime import datetime

from sqlalchemy import (
    BigInteger,
    Boolean,
    DateTime,
    ForeignKey,
    Index,
    Text,
    func,
    text,
)
from sqlalchemy.dialects.postgresql import JSONB, UUID
from sqlalchemy.orm import Mapped, mapped_column

from app.database import Base


class DnsLog(Base):
    __tablename__ = "dns_logs"
    # bigserial for write performance at ~60k–80k inserts/day
    id: Mapped[int] = mapped_column(BigInteger, primary_key=True, autoincrement=True)
    device_id: Mapped[uuid.UUID] = mapped_column(
        UUID(as_uuid=True),
        ForeignKey("devices.id", ondelete="CASCADE"),
        nullable=False,
    )
    # Root domain only — e.g. instagram.com, not cdn-0.instagram.com
    # Normalisation is done by the CoreDNS plugin before this is written
    domain: Mapped[str] = mapped_column(Text, nullable=False)
    queried_at: Mapped[datetime] = mapped_column(
        DateTime(timezone=True),
        nullable=False,
        server_default=func.now(),
    )
    # True if a block_rule matched this domain at query time
    blocked: Mapped[bool] = mapped_column(
        Boolean,
        nullable=False,
        default=False,
        server_default=text("false"),
    )
    block_reason: Mapped[str | None] = mapped_column(Text, nullable=True)
    block_categories: Mapped[list[str] | None] = mapped_column(JSONB, nullable=True)

    __table_args__ = (
        # Optimises per-device time-range queries used by the dashboard and alert service
        # DESC on queried_at because all dashboard/alert queries scan newest-first
        Index("ix_dns_logs_device_id_queried_at", "device_id", text("queried_at DESC")),
    )
