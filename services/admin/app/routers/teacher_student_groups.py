import uuid
from typing import Annotated

from fastapi import APIRouter, Depends, HTTPException, Request, status
from pydantic import BaseModel, Field
from sqlalchemy import delete, func, select
from sqlalchemy.ext.asyncio import AsyncSession

from app.core.limiter import limiter
from app.core.permissions import require_teacher
from app.database import get_session
from app.models.student_group import StudentGroup, StudentGroupMember
from app.models.user import User
from app.schemas import DataResponse

router = APIRouter(prefix="/api/teacher", tags=["teacher-student-groups"])


class StudentGroupCreate(BaseModel):
    name: str = Field(min_length=1, max_length=80)


class StudentGroupUpdate(BaseModel):
    name: str = Field(min_length=1, max_length=80)


class StudentGroupMembersUpdate(BaseModel):
    student_ids: list[uuid.UUID]


class StudentGroupRead(BaseModel):
    id: uuid.UUID
    name: str
    member_ids: list[uuid.UUID]


def _clean_name(name: str) -> str:
    value = name.strip()
    if not value:
        raise HTTPException(
            status_code=status.HTTP_422_UNPROCESSABLE_ENTITY,
            detail="Group name cannot be blank",
        )
    return value


async def _get_group(
    group_id: uuid.UUID,
    teacher: User,
    session: AsyncSession,
) -> StudentGroup:
    query = select(StudentGroup).where(StudentGroup.id == group_id)
    if teacher.role != "dev":
        query = query.where(StudentGroup.teacher_id == teacher.id)
    result = await session.execute(query)
    group = result.scalar_one_or_none()
    if group is None:
        raise HTTPException(status_code=status.HTTP_404_NOT_FOUND, detail="Group not found")
    return group


async def _member_ids(
    group_id: uuid.UUID, session: AsyncSession
) -> list[uuid.UUID]:
    result = await session.execute(
        select(StudentGroupMember.student_id)
        .join(User, User.id == StudentGroupMember.student_id)
        .where(
            StudentGroupMember.group_id == group_id,
            User.role == "student",
            User.is_active == True,
        )
        .order_by(StudentGroupMember.created_at, StudentGroupMember.student_id)
    )
    return list(result.scalars().all())


async def _read_group(
    group: StudentGroup, session: AsyncSession
) -> StudentGroupRead:
    return StudentGroupRead(
        id=group.id,
        name=group.name,
        member_ids=await _member_ids(group.id, session),
    )


async def _ensure_unique_name(
    teacher_id: uuid.UUID,
    name: str,
    session: AsyncSession,
    *,
    exclude_id: uuid.UUID | None = None,
) -> None:
    query = select(StudentGroup.id).where(
        StudentGroup.teacher_id == teacher_id,
        func.lower(StudentGroup.name) == name.lower(),
    )
    if exclude_id is not None:
        query = query.where(StudentGroup.id != exclude_id)
    if (await session.execute(query)).scalar_one_or_none() is not None:
        raise HTTPException(
            status_code=status.HTTP_409_CONFLICT,
            detail="A group with that name already exists",
        )


@router.get("/student-groups", response_model=DataResponse[list[StudentGroupRead]])
@limiter.limit("100/minute")
async def list_student_groups(
    request: Request,
    teacher: Annotated[User, Depends(require_teacher)],
    session: Annotated[AsyncSession, Depends(get_session)],
) -> DataResponse[list[StudentGroupRead]]:
    query = select(StudentGroup).order_by(func.lower(StudentGroup.name), StudentGroup.id)
    if teacher.role != "dev":
        query = query.where(StudentGroup.teacher_id == teacher.id)
    groups = (await session.execute(query)).scalars().all()
    return DataResponse(data=[await _read_group(group, session) for group in groups])


@router.post(
    "/student-groups",
    response_model=DataResponse[StudentGroupRead],
    status_code=status.HTTP_201_CREATED,
)
@limiter.limit("100/minute")
async def create_student_group(
    request: Request,
    body: StudentGroupCreate,
    teacher: Annotated[User, Depends(require_teacher)],
    session: Annotated[AsyncSession, Depends(get_session)],
) -> DataResponse[StudentGroupRead]:
    name = _clean_name(body.name)
    await _ensure_unique_name(teacher.id, name, session)
    group = StudentGroup(teacher_id=teacher.id, name=name)
    session.add(group)
    await session.commit()
    await session.refresh(group)
    return DataResponse(data=await _read_group(group, session))


@router.put(
    "/student-groups/{group_id}", response_model=DataResponse[StudentGroupRead]
)
@limiter.limit("100/minute")
async def update_student_group(
    request: Request,
    group_id: uuid.UUID,
    body: StudentGroupUpdate,
    teacher: Annotated[User, Depends(require_teacher)],
    session: Annotated[AsyncSession, Depends(get_session)],
) -> DataResponse[StudentGroupRead]:
    group = await _get_group(group_id, teacher, session)
    name = _clean_name(body.name)
    await _ensure_unique_name(group.teacher_id, name, session, exclude_id=group.id)
    group.name = name
    await session.commit()
    await session.refresh(group)
    return DataResponse(data=await _read_group(group, session))


@router.put(
    "/student-groups/{group_id}/members",
    response_model=DataResponse[StudentGroupRead],
)
@limiter.limit("100/minute")
async def replace_student_group_members(
    request: Request,
    group_id: uuid.UUID,
    body: StudentGroupMembersUpdate,
    teacher: Annotated[User, Depends(require_teacher)],
    session: Annotated[AsyncSession, Depends(get_session)],
) -> DataResponse[StudentGroupRead]:
    group = await _get_group(group_id, teacher, session)
    requested_ids = list(dict.fromkeys(body.student_ids))

    students: list[User] = []
    if requested_ids:
        result = await session.execute(
            select(User).where(
                User.id.in_(requested_ids),
                User.role == "student",
                User.is_active == True,
            )
        )
        students = list(result.scalars().all())
        if len(students) != len(requested_ids):
            raise HTTPException(
                status_code=status.HTTP_400_BAD_REQUEST,
                detail="One or more students are unavailable",
            )
        if teacher.role != "dev" and any(
            student.created_by != group.teacher_id for student in students
        ):
            raise HTTPException(
                status_code=status.HTTP_403_FORBIDDEN,
                detail="A student does not belong to this teacher",
            )

    await session.execute(
        delete(StudentGroupMember).where(StudentGroupMember.group_id == group.id)
    )
    session.add_all(
        [
            StudentGroupMember(group_id=group.id, student_id=student_id)
            for student_id in requested_ids
        ]
    )
    await session.commit()
    return DataResponse(data=await _read_group(group, session))


@router.delete("/student-groups/{group_id}", response_model=DataResponse[dict])
@limiter.limit("100/minute")
async def delete_student_group(
    request: Request,
    group_id: uuid.UUID,
    teacher: Annotated[User, Depends(require_teacher)],
    session: Annotated[AsyncSession, Depends(get_session)],
) -> DataResponse[dict]:
    group = await _get_group(group_id, teacher, session)
    await session.delete(group)
    await session.commit()
    return DataResponse(data={})
