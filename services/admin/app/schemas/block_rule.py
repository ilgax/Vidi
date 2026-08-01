import uuid
from datetime import datetime

from pydantic import BaseModel, ConfigDict


class BlockRuleCreate(BaseModel):
    domain: str
    action: str = "block"
    # NULL = applies to all students under the creating teacher
    student_id: uuid.UUID | None = None


class BlockRuleRead(BaseModel):
    model_config = ConfigDict(from_attributes=True)

    id: uuid.UUID
    domain: str
    student_id: uuid.UUID | None
    created_by: uuid.UUID
    active: bool
    action: str
    created_at: datetime
