import uuid
from datetime import datetime

from pydantic import BaseModel, ConfigDict


# Response body for POST /api/auth/login
class TokenRead(BaseModel):
    access_token: str
    token_type: str = "bearer"


# Input for POST /api/teacher/tokens — create an enrollment token for a student
class TokenCreate(BaseModel):
    student_id: uuid.UUID


# Input for POST /api/mdm/enroll — device submits this with the one-time token
class EnrollRequest(BaseModel):
    token: str
    udid: str
    platform: str
    name: str | None = None
    model: str | None = None
    os_version: str | None = None


# Response body for enrollment token list/create
class EnrollmentTokenRead(BaseModel):
    model_config = ConfigDict(from_attributes=True)

    id: uuid.UUID
    token: str
    student_id: uuid.UUID
    created_by: uuid.UUID
    expires_at: datetime
    used_at: datetime | None
    device_id: uuid.UUID | None