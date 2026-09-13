import uuid
from typing import Annotated

from fastapi import APIRouter, Depends, HTTPException, Request
from pydantic import BaseModel, ConfigDict, Field
from sqlalchemy import select
from sqlalchemy.ext.asyncio import AsyncSession

from app.core.limiter import limiter
from app.core.permissions import require_dev
from app.core.student_transfer import transfer_preview, transfer_student
from app.database import get_session
from app.models.student_group import StudentGroup
from app.models.student_transfer import StudentTransfer
from app.models.user import User
from app.schemas import DataResponse

router = APIRouter(prefix="/api/dev/students", tags=["dev-student-transfers"])


class TransferRequest(BaseModel):
    model_config = ConfigDict(extra="forbid")
    source_id: uuid.UUID
    destination_id: uuid.UUID
    request_id: uuid.UUID
    group_id: uuid.UUID | None = None
    preview_revision: str = Field(pattern="^[a-f0-9]{64}$")


@router.get("/{student_id}/transfer", response_model=DataResponse[dict])
@limiter.limit("30/minute")
async def transfer_options(
    request: Request,
    student_id: uuid.UUID,
    dev: Annotated[User, Depends(require_dev)],
    session: Annotated[AsyncSession, Depends(get_session)],
    destination_id: uuid.UUID | None = None,
):
    student = await session.get(User, student_id)
    if student is None or student.role != "student":
        raise HTTPException(404, "Student not found")
    source = await session.get(User, student.created_by) if student.created_by else None
    teachers = list(
        (
            await session.execute(
                select(User)
                .where(User.role == "teacher", User.is_active == True)
                .order_by(User.name, User.id)
            )
        ).scalars()
    )
    groups = list(
        (
            await session.execute(select(StudentGroup).order_by(StudentGroup.name))
        ).scalars()
    )
    history = list(
        (
            await session.execute(
                select(StudentTransfer)
                .where(StudentTransfer.student_id == student_id)
                .order_by(StudentTransfer.created_at.desc())
                .limit(20)
            )
        ).scalars()
    )
    return DataResponse(
        data={
            "source": {
                "id": str(source.id),
                "name": " ".join(filter(None, [source.name, source.surname])),
                "role": source.role,
            }
            if source
            else None,
            "preview": await transfer_preview(
                session, student_id, student.created_by, destination_id
            )
            if destination_id and source
            else None,
            "teachers": [
                {
                    "id": str(teacher.id),
                    "name": " ".join(filter(None, [teacher.name, teacher.surname])),
                }
                for teacher in teachers
            ],
            "groups": [
                {
                    "id": str(group.id),
                    "name": group.name,
                    "teacher_id": str(group.teacher_id),
                }
                for group in groups
            ],
            "history": [
                {
                    "id": str(item.id),
                    "source_id": str(item.source_id),
                    "destination_id": str(item.destination_id),
                    "at": item.created_at.isoformat(),
                    "reconciled": item.reconciled_at is not None,
                }
                for item in history
            ],
        }
    )


@router.post("/{student_id}/transfer", response_model=DataResponse[dict])
@limiter.limit("10/minute")
async def transfer(
    request: Request,
    student_id: uuid.UUID,
    body: TransferRequest,
    dev: Annotated[User, Depends(require_dev)],
    session: Annotated[AsyncSession, Depends(get_session)],
):
    record = await transfer_student(
        session,
        dev,
        student_id,
        body.source_id,
        body.destination_id,
        body.request_id,
        body.group_id,
        body.preview_revision,
    )
    return DataResponse(
        data={
            "id": str(record.id),
            "student_id": str(record.student_id),
            "owner_id": str(record.destination_id),
            "reconciliation": "complete" if record.reconciled_at else "pending",
            **record.details,
        }
    )
