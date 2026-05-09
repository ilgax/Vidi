import uuid
from datetime import datetime

from sqlalchemy import DateTime, ForeignKey, Text, text
from sqlalchemy.dialects.postgresql import UUID
from sqlalchemy.orm import Mapped, mapped_column

from app.database import Base


class AuditEvent(Base):
    """Immutable audit log for security-critical actions.

    Records who did what to whom and when. Uses simple TEXT columns so
    no FK cascade issues — the log survives even if the user/device rows
    are deleted.
    """

    __tablename__ = "audit_events"

    id: Mapped[uuid.UUID] = mapped_column(
        UUID(as_uuid=True),
        primary_key=True,
        default=uuid.uuid4,
        server_default=text("gen_random_uuid()"),
    )
    actor_id: Mapped[str] = mapped_column(
        Text, nullable=False, comment="User ID who performed the action"
    )
    actor_role: Mapped[str] = mapped_column(
        Text, nullable=False, comment="Role at time of action (dev/teacher/student)"
    )
    action: Mapped[str] = mapped_column(
        Text, nullable=False, comment="e.g. token.created, device.removed, student.created"
    )
    target_type: Mapped[str] = mapped_column(
        Text, nullable=True, comment="e.g. user, device, enrollment_token"
    )
    target_id: Mapped[str] = mapped_column(
        Text, nullable=True, comment="ID of the affected resource"
    )
    details: Mapped[str | None] = mapped_column(
        Text, nullable=True, comment="JSON blob with extra context"
    )
    created_at: Mapped[datetime] = mapped_column(
        DateTime(timezone=True),
        nullable=False,
        server_default=text("now()"),
    )
