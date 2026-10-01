import uuid
from datetime import datetime

from sqlalchemy import DateTime, ForeignKey, Text, func
from sqlalchemy.dialects.postgresql import UUID
from sqlalchemy.orm import Mapped, mapped_column

from app.database import Base


class TeacherBranding(Base):
    """Per-teacher images that replace the app's generic defaults."""

    __tablename__ = "teacher_branding"

    teacher_id: Mapped[uuid.UUID] = mapped_column(
        UUID(as_uuid=True),
        ForeignKey("users.id", ondelete="CASCADE"),
        primary_key=True,
    )
    # Shown on the app's main screen once the device is enrolled.
    home_image_url: Mapped[str | None] = mapped_column(Text, nullable=True)
    # Shown on a locked device only when the lock itself carries no image.
    # Images chosen for one specific lock always take precedence.
    lock_image_url: Mapped[str | None] = mapped_column(Text, nullable=True)
    # Shown on the Android overlay that covers a blocked app.
    app_block_image_url: Mapped[str | None] = mapped_column(Text, nullable=True)
    # Key of a launcher icon bundled in the Android app; NULL keeps the
    # Vidi icon. Only developers set it, to a key a release bundles.
    launcher_icon: Mapped[str | None] = mapped_column(Text, nullable=True)
    updated_at: Mapped[datetime] = mapped_column(
        DateTime(timezone=True),
        nullable=False,
        server_default=func.now(),
        onupdate=func.now(),
    )
