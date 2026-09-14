import uuid
from datetime import datetime
from typing import Literal

from pydantic import BaseModel, ConfigDict, Field, model_validator

from app.schemas.ios_dns import IOSDNSConfig, IOSDNSSnapshot


# Response body for POST /api/auth/login
class TokenRead(BaseModel):
    access_token: str
    token_type: str = "bearer"


# Input for POST /api/teacher/tokens — create an enrollment token for a student
class TokenCreate(BaseModel):
    model_config = ConfigDict(extra="forbid")

    student_id: uuid.UUID
    target_platform: Literal["android", "ios"]
    ios_dns_config: IOSDNSConfig | None = None
    expires_in_minutes: int = Field(default=15, ge=1, le=10080)  # 1 min – 1 week

    @model_validator(mode="after")
    def platform_options(self):
        if self.target_platform == "android" and self.ios_dns_config is not None:
            raise ValueError("Android tokens cannot include ios_dns_config")
        return self


# Input for POST /api/mdm/enroll — device submits this with the one-time token


# Response body for enrollment token list/create
class EnrollmentTokenRead(BaseModel):
    model_config = ConfigDict(from_attributes=True)

    id: uuid.UUID
    token: str
    student_id: uuid.UUID
    created_by: uuid.UUID
    created_at: datetime
    expires_at: datetime
    used_at: datetime | None
    device_id: uuid.UUID | None
    target_platform: Literal["android", "ios"] | None = None
    ios_dns_config: IOSDNSSnapshot | None = None
    ios_dns_source: Literal["default", "custom", "legacy"] | None = None
