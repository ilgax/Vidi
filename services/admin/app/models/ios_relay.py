"""Secret-free Relay state; the Relay service writes aggregate activity only."""

from sqlalchemy import (
    BigInteger,
    Column,
    DateTime,
    ForeignKey,
    Index,
    LargeBinary,
    Text,
    func,
)
from sqlalchemy.dialects.postgresql import UUID

from app.database import Base


class IOSRelayDevice(Base):
    __tablename__ = "ios_relay_devices"
    device_id = Column(
        UUID(as_uuid=True),
        ForeignKey("devices.id", ondelete="CASCADE"),
        primary_key=True,
    )
    runtime_override = Column(Text, nullable=False, server_default="inherit")
    desired_hash = Column(Text, nullable=False, server_default="")
    desired_uuid = Column(Text, nullable=False, server_default="")
    mode = Column(Text, nullable=False, server_default="awaiting_device_information")
    profile_state = Column(Text, nullable=False, server_default="unknown")
    resolved_at = Column(DateTime(timezone=True))
    last_authenticated_at = Column(DateTime(timezone=True))
    policy_state = Column(Text, nullable=False, server_default="unknown")


class RelayActivityReceipt(Base):
    __tablename__ = "relay_activity_receipts"
    __table_args__ = (Index("relay_receipts_retention", "created_at"),)
    batch_id = Column(UUID(as_uuid=True), primary_key=True)
    payload_hash = Column(LargeBinary, nullable=False)
    created_at = Column(
        DateTime(timezone=True), nullable=False, server_default=func.now()
    )


class RelayActivity(Base):
    __tablename__ = "relay_activity"
    __table_args__ = (Index("relay_activity_retention", "bucket_start"),)
    device_id = Column(
        UUID(as_uuid=True),
        ForeignKey("devices.id", ondelete="CASCADE"),
        primary_key=True,
    )
    bucket_start = Column(DateTime(timezone=True), primary_key=True)
    hostname = Column(Text, primary_key=True, server_default="")
    destination_ip = Column(Text, primary_key=True, server_default="")
    transport = Column(Text, primary_key=True)
    decision = Column(Text, primary_key=True)
    reason = Column(Text, primary_key=True)
    first_seen = Column(DateTime(timezone=True), nullable=False)
    last_seen = Column(DateTime(timezone=True), nullable=False)
    connections = Column(BigInteger, nullable=False)
    blocked = Column(BigInteger, nullable=False)
    uploaded = Column(BigInteger, nullable=False)
    downloaded = Column(BigInteger, nullable=False)
    flow_milliseconds = Column(BigInteger, nullable=False)


class IOSRelayIdentity(Base):
    """Core-only encrypted identity material; never expose via ORM serialization."""

    __tablename__ = "ios_relay_identities"
    device_id = Column(
        UUID(as_uuid=True),
        ForeignKey("devices.id", ondelete="CASCADE"),
        primary_key=True,
    )
    generation = Column(UUID(as_uuid=True), nullable=False)
    identity_id = Column(UUID(as_uuid=True), nullable=False, unique=True)
    fingerprint = Column(Text, nullable=False, unique=True)
    certificate = Column(LargeBinary, nullable=False)
    authorized_identity_id = Column(UUID(as_uuid=True), nullable=False)
    authorized_fingerprint = Column(Text, nullable=False)
    authorized_generation = Column(UUID(as_uuid=True), nullable=False)
    authorized_not_after = Column(DateTime(timezone=True), nullable=False)
    material_ciphertext = Column(LargeBinary, nullable=False)
    material_key_version = Column(Text, nullable=False)
    not_after = Column(DateTime(timezone=True), nullable=False)
    created_at = Column(
        DateTime(timezone=True), nullable=False, server_default=func.now()
    )
