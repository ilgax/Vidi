import uuid
from datetime import datetime
from typing import Literal

from pydantic import BaseModel, ConfigDict, EmailStr


class UserCreate(BaseModel):
    email: EmailStr
    password: str
    role: Literal["teacher", "student"]


class UserRead(BaseModel):
    model_config = ConfigDict(from_attributes=True)

    id: uuid.UUID
    email: str
    role: str
    created_by: uuid.UUID | None
    created_at: datetime
    is_active: bool


class UserUpdate(BaseModel):
    email: EmailStr | None = None
    is_active: bool | None = None