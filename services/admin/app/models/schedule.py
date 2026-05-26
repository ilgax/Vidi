import uuid
from datetime import time

from sqlalchemy import ForeignKey, Text, Time, text
from sqlalchemy.dialects.postgresql import ARRAY, UUID
from sqlalchemy.orm import Mapped, mapped_column
from sqlalchemy import Integer

from app.database import Base


class Schedule(Base):
    __tablename__ = "schedules"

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
        index=True,
    )
    # 0=Sunday through 6=Saturday — PostgreSQL integer array
    days_of_week: Mapped[list[int]] = mapped_column(ARRAY(Integer), nullable=False)
    # Local time in the student's timezone — stored without timezone info
    start_time: Mapped[time] = mapped_column(Time, nullable=False)
    end_time: Mapped[time] = mapped_column(Time, nullable=False)
    # IANA timezone string — e.g. 'Europe/Istanbul'
    timezone: Mapped[str] = mapped_column(Text, nullable=False)
