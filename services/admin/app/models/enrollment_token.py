import uuid
from datetime import datetime
from typing import Optional

from sqlalchemy import DateTime, ForeignKey, LargeBinary, Text, text
from sqlalchemy.dialects.postgresql import UUID
from sqlalchemy.orm import Mapped, mapped_column

from app.database import Base


class EnrollmentToken(Base):
    __tablename__ = "enrollment_tokens"

    id: Mapped[uuid.UUID] = mapped_column(
        UUID(as_uuid=True),
        primary_key=True,
        default=uuid.uuid4,
        server_default=text("gen_random_uuid()"),
    )
    # Cryptographically random UUID — never sequential
    token: Mapped[str] = mapped_column(Text, unique=True, nullable=False)
    student_id: Mapped[uuid.UUID] = mapped_column(
        UUID(as_uuid=True),
        ForeignKey("users.id", ondelete="CASCADE"),
        nullable=False,
        index=True,
    )
    created_by: Mapped[uuid.UUID] = mapped_column(
        UUID(as_uuid=True),
        ForeignKey("users.id", ondelete="CASCADE"),
        nullable=False,
    )
    # now() — set by the application when the token is generated
    created_at: Mapped[datetime] = mapped_column(
        DateTime(timezone=True), nullable=False
    )
    # now() + 15 minutes — set by the application, not a server_default
    expires_at: Mapped[datetime] = mapped_column(
        DateTime(timezone=True), nullable=False
    )
    # NULL until the token is consumed at enrollment
    used_at: Mapped[Optional[datetime]] = mapped_column(
        DateTime(timezone=True), nullable=True
    )
    # Set when an iOS profile first claims a stable device identity. The token
    # remains retryable until NanoMDM Authenticate atomically consumes it.
    reserved_at: Mapped[Optional[datetime]] = mapped_column(
        DateTime(timezone=True), nullable=True
    )
    # NULL until a device is created from this token
    device_id: Mapped[Optional[uuid.UUID]] = mapped_column(
        UUID(as_uuid=True),
        ForeignKey("devices.id", ondelete="CASCADE"),
        nullable=True,
        index=True,
    )
    # Pre-assigned device UUID written into the .mobileconfig profile when it is
    # first downloaded.  Used as the device primary key at MDM enrollment so that
    # DNS logs (which carry this UUID) are linkable to the device from day one.
    pre_device_id: Mapped[Optional[uuid.UUID]] = mapped_column(
        UUID(as_uuid=True),
        nullable=True,
    )
    # Per-device PKCS#12 identity certificate bundle (DER bytes).
    # Generated on first profile download, reused on subsequent downloads.
    # The certificate CN is str(pre_device_id) — NanoMDM stores the cert PEM in
    # its devices.identity_cert column after Authenticate. Core reads that value
    # through the dedicated read-only NanoMDM database role to link the device
    # UDID back to this enrollment token.
    identity_p12: Mapped[Optional[bytes]] = mapped_column(LargeBinary, nullable=True)
