import uuid
from datetime import datetime
from typing import Literal

from pydantic import BaseModel, ConfigDict


class UserCreate(BaseModel):
    role: Literal["teacher", "student"]
    name: str | None = None
    surname: str | None = None
    password: str | None = None


class UserRead(BaseModel):
    model_config = ConfigDict(from_attributes=True)

    id: uuid.UUID
    name: str | None
    surname: str | None
    role: str
    created_by: uuid.UUID | None
    created_at: datetime
    is_active: bool


class UserUpdate(BaseModel):
    name: str | None = None
    surname: str | None = None
    is_active: bool | None = None