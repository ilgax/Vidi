import uuid
from datetime import datetime

from sqlalchemy import DateTime, LargeBinary, Text, text
from sqlalchemy.dialects.postgresql import UUID
from sqlalchemy.orm import Mapped, mapped_column

from app.database import Base


class PasskeyChallenge(Base):
    """WebAuthn challenge store — persists across restarts.

    Registration challenges are keyed by "reg:{user_id}".
    Authentication challenges are keyed by "auth:{session_key}".

    Entries are pruned automatically when expired — the TTL is set at
    insert time (5 minutes from creation). A periodic cleanup task is
    optional; the store/pop functions prune expired entries lazily.
    """

    __tablename__ = "passkey_challenges"

    id: Mapped[uuid.UUID] = mapped_column(
        UUID(as_uuid=True),
        primary_key=True,
        default=uuid.uuid4,
        server_default=text("gen_random_uuid()"),
    )
    challenge_key: Mapped[str] = mapped_column(
        Text, unique=True, nullable=False, comment="reg:{user_id} or auth:{session_key}"
    )
    challenge: Mapped[bytes] = mapped_column(
        LargeBinary, nullable=False
    )
    expires_at: Mapped[datetime] = mapped_column(
        DateTime(timezone=True), nullable=False, comment="TTL-based expiry (5 min)"
    )
