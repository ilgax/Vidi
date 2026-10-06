import uuid
from datetime import datetime

from sqlalchemy import (
    BigInteger,
    Boolean,
    DateTime,
    ForeignKey,
    Integer,
    LargeBinary,
    Text,
    func,
    text,
)
from sqlalchemy.dialects.postgresql import JSONB, UUID
from sqlalchemy.orm import Mapped, mapped_column

from app.database import Base


class Device(Base):
    __tablename__ = "devices"

    # Verifiers and retry nonces never belong in public schemas or ordinary reads.
    dns_credential_hash: Mapped[bytes | None] = mapped_column(
        LargeBinary, nullable=True, deferred=True
    )
    dns_credential_created_at: Mapped[datetime | None] = mapped_column(
        DateTime(timezone=True), nullable=True
    )
    dns_credential_last_used_at: Mapped[datetime | None] = mapped_column(
        DateTime(timezone=True), nullable=True
    )

    # Retained independently of deletable enrollment tokens.
    ios_dns_config: Mapped[dict | None] = mapped_column(
        JSONB(none_as_null=True), nullable=True
    )

    id: Mapped[uuid.UUID] = mapped_column(
        UUID(as_uuid=True),
        primary_key=True,
        default=uuid.uuid4,
        server_default=text("gen_random_uuid()"),
    )
    student_id: Mapped[uuid.UUID] = mapped_column(
        UUID(as_uuid=True),
        ForeignKey("users.id", ondelete="CASCADE"),
        nullable=False,
    )
    udid: Mapped[str] = mapped_column(Text, unique=True, nullable=False)
    # 'ios' | 'android'
    platform: Mapped[str] = mapped_column(Text, nullable=False)
    ios_enrollment_generation: Mapped[uuid.UUID | None] = mapped_column(
        UUID(as_uuid=True), nullable=True
    )
    # Server-generated Media Activity enrollment instance identifier. Rotated
    # on every Android enrollment/reactivation and never treated as a
    # credential on its own.
    media_enrollment_generation: Mapped[uuid.UUID] = mapped_column(
        UUID(as_uuid=True),
        nullable=False,
        server_default=text("gen_random_uuid()"),
    )
    name: Mapped[str | None] = mapped_column(Text, nullable=True)
    model: Mapped[str | None] = mapped_column(Text, nullable=True)
    os_version: Mapped[str | None] = mapped_column(Text, nullable=True)
    last_checkin: Mapped[datetime | None] = mapped_column(
        DateTime(timezone=True), nullable=True
    )
    last_ip: Mapped[str | None] = mapped_column(Text, nullable=True)
    last_asn: Mapped[str | None] = mapped_column(Text, nullable=True)
    # 'residential' | 'datacenter' | 'vpn' | 'tor' | 'unknown'
    last_ip_type: Mapped[str | None] = mapped_column(Text, nullable=True)
    grace_period_mins: Mapped[int] = mapped_column(
        Integer,
        nullable=False,
        default=20,
        server_default=text("20"),
    )
    # Deprecated rollback-compatibility column. Production enrollment state is
    # derived from removed_at; health and risk are derived independently. The
    # database default remains only so an older binary can still insert rows;
    # new code does not provide a value for this column.
    status: Mapped[str] = mapped_column(
        Text,
        nullable=False,
        server_default=text("'active'"),
    )
    # Canonical enrollment lifecycle: NULL means enrolled, non-NULL means
    # explicitly removed. Kept separate from the legacy status column so
    # management, DNS, and network-risk dimensions cannot overwrite it.
    removed_at: Mapped[datetime | None] = mapped_column(
        DateTime(timezone=True), nullable=True
    )
    # When true, the Android dev portal (dev-mode toggle) is denied for this
    # device. Only a dev-role account can set this.
    dev_portal_blocked: Mapped[bool] = mapped_column(
        Boolean,
        nullable=False,
        default=False,
        server_default=text("false"),
    )
    push_token: Mapped[str | None] = mapped_column(Text, nullable=True)
    locked_until: Mapped[datetime | None] = mapped_column(
        DateTime(timezone=True), nullable=True
    )
    lock_message: Mapped[str | None] = mapped_column(Text, nullable=True)
    lock_image_url: Mapped[str | None] = mapped_column(Text, nullable=True)
    lock_revision: Mapped[int] = mapped_column(
        BigInteger, nullable=False, default=0, server_default=text("0")
    )
    app_block_policy_revision: Mapped[int] = mapped_column(
        BigInteger, nullable=False, default=0, server_default=text("0")
    )
    protection_health: Mapped[dict[str, object] | None] = mapped_column(
        JSONB, nullable=True
    )
    protection_health_reported_at: Mapped[datetime | None] = mapped_column(
        DateTime(timezone=True), nullable=True
    )
    # Server-derived Play Integrity trust state. Values: trusted | untrusted |
    # unavailable | unknown. NULL remains the unverified default.
    integrity_state: Mapped[str | None] = mapped_column(Text, nullable=True)
    # Normalized verdict snapshot. Never stores the opaque Google token.
    integrity_verdict_json: Mapped[dict[str, object] | None] = mapped_column(
        JSONB, nullable=True
    )
    integrity_last_attempted_at: Mapped[datetime | None] = mapped_column(
        DateTime(timezone=True), nullable=True
    )
    integrity_last_success_at: Mapped[datetime | None] = mapped_column(
        DateTime(timezone=True), nullable=True
    )
    integrity_last_error_category: Mapped[str | None] = mapped_column(
        Text, nullable=True
    )
    integrity_last_error_message: Mapped[str | None] = mapped_column(
        Text, nullable=True
    )
    enrolled_at: Mapped[datetime] = mapped_column(
        DateTime(timezone=True),
        nullable=False,
        server_default=func.now(),
    )
    # First successful iOS TokenUpdate; nullable for newly authenticated
    # devices that have not completed management readiness yet.
    management_ready_at: Mapped[datetime | None] = mapped_column(
        DateTime(timezone=True), nullable=True
    )
    # Management/control contact: successful Android heartbeat or iOS MDM
    # contact. Drives the online/offline signal. DNS traffic never writes it.
    last_management_checkin: Mapped[datetime | None] = mapped_column(
        DateTime(timezone=True), nullable=True
    )
    # Every accepted DNS query refreshes this independently. Drives the
    # DNS active/silent signal.
    last_dns_at: Mapped[datetime | None] = mapped_column(
        DateTime(timezone=True), nullable=True
    )
    # Timestamp of the most recent observed iCloud Private Relay bootstrap
    # query. It records an attempt, never a claim about the current setting.
    last_private_relay_attempt_at: Mapped[datetime | None] = mapped_column(
        DateTime(timezone=True), nullable=True
    )
    # Server-side recovery grace: stamped only when persisted Android
    # protection health transitions dns_protection degraded -> monitored.
    # Suppresses DNS silence until asynchronous DNS logs land after recovery.
    dns_monitoring_resumed_at: Mapped[datetime | None] = mapped_column(
        DateTime(timezone=True), nullable=True
    )
    # Developer-set build an Android device must reach; DNS answers only the
    # update path until then. Core clears it once the device reports it.
    update_restricted_version_code: Mapped[int | None] = mapped_column(
        BigInteger, nullable=True
    )

    @property
    def enrollment_status(self) -> str:
        return "removed" if self.removed_at is not None else "enrolled"
