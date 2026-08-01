import uuid
from datetime import datetime

from sqlalchemy import (
    Boolean,
    CheckConstraint,
    DateTime,
    ForeignKey,
    Index,
    Text,
    func,
    text,
)
from sqlalchemy.dialects.postgresql import UUID
from sqlalchemy.orm import Mapped, mapped_column

from app.database import Base


class BlockRule(Base):
    __tablename__ = "block_rules"

    id: Mapped[uuid.UUID] = mapped_column(
        UUID(as_uuid=True),
        primary_key=True,
        default=uuid.uuid4,
        server_default=text("gen_random_uuid()"),
    )
    # Normalized host suffix — e.g. instagram.com; matching applies to the suffix.
    domain: Mapped[str] = mapped_column(Text, nullable=False)
    # NULL = rule applies to all students under the creating teacher
    # Non-NULL = rule applies to this specific student only
    student_id: Mapped[uuid.UUID | None] = mapped_column(
        UUID(as_uuid=True),
        ForeignKey("users.id", ondelete="CASCADE"),
        nullable=True,
    )
    created_by: Mapped[uuid.UUID] = mapped_column(
        UUID(as_uuid=True),
        ForeignKey("users.id", ondelete="CASCADE"),
        nullable=False,
    )
    # Soft toggle — allows disabling without losing the rule
    active: Mapped[bool] = mapped_column(
        Boolean,
        nullable=False,
        default=True,
        server_default=text("true"),
    )
    # Explicit DNS action.  Existing rows and omitted API values default to block.
    action: Mapped[str] = mapped_column(
        Text,
        nullable=False,
        default="block",
        server_default=text("'block'"),
    )
    created_at: Mapped[datetime] = mapped_column(
        DateTime(timezone=True),
        nullable=False,
        server_default=func.now(),
    )

    __table_args__ = (
        CheckConstraint(
            "action IN ('block', 'allow')",
            name="ck_block_rules_action",
        ),
        Index(
            "uq_block_rules_teacher_global_domain",
            "created_by",
            "domain",
            unique=True,
            postgresql_where=text("student_id IS NULL"),
        ),
        Index(
            "uq_block_rules_teacher_student_domain",
            "created_by",
            "student_id",
            "domain",
            unique=True,
            postgresql_where=text("student_id IS NOT NULL"),
        ),
    )
