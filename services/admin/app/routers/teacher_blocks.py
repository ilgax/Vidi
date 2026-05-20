import logging
import uuid
from typing import Annotated

from fastapi import APIRouter, Depends, HTTPException, Request, status
from sqlalchemy import select
from sqlalchemy.ext.asyncio import AsyncSession

from app.core.limiter import limiter
from app.core.permissions import require_teacher
from app.database import get_session
from app.models.block_rule import BlockRule
from app.models.user import User
from app.routers._teacher_helpers import _get_owned_student
from app.schemas import DataResponse
from app.schemas.block_rule import BlockRuleCreate, BlockRuleRead

logger = logging.getLogger(__name__)

router = APIRouter(prefix="/api/teacher", tags=["teacher-blocks"])


@router.get("/blocks", response_model=DataResponse[list[BlockRuleRead]])
@limiter.limit("100/minute")
async def list_blocks(
    request: Request,
    teacher: Annotated[User, Depends(require_teacher)],
    session: Annotated[AsyncSession, Depends(get_session)],
) -> DataResponse[list[BlockRuleRead]]:
    query = select(BlockRule).where(BlockRule.active == True)  # noqa: E712
    if teacher.role != "dev":
        query = query.where(BlockRule.created_by == teacher.id)
    result = await session.execute(query)
    rules = result.scalars().all()
    return DataResponse(data=[BlockRuleRead.model_validate(r) for r in rules])


@router.post(
    "/blocks",
    response_model=DataResponse[BlockRuleRead],
    status_code=status.HTTP_201_CREATED,
)
@limiter.limit("100/minute")
async def create_block(
    request: Request,
    body: BlockRuleCreate,
    teacher: Annotated[User, Depends(require_teacher)],
    session: Annotated[AsyncSession, Depends(get_session)],
) -> DataResponse[BlockRuleRead]:
    if body.student_id is not None:
        await _get_owned_student(body.student_id, teacher, session)

    rule = BlockRule(
        domain=body.domain, student_id=body.student_id, created_by=teacher.id
    )
    session.add(rule)
    await session.commit()
    await session.refresh(rule)
    logger.info("Teacher %s created block rule for domain %s", teacher.id, body.domain)
    return DataResponse(data=BlockRuleRead.model_validate(rule))


@router.delete("/blocks/{block_id}", response_model=DataResponse[dict])
@limiter.limit("100/minute")
async def delete_block(
    request: Request,
    block_id: uuid.UUID,
    teacher: Annotated[User, Depends(require_teacher)],
    session: Annotated[AsyncSession, Depends(get_session)],
) -> DataResponse[dict]:
    result = await session.execute(select(BlockRule).where(BlockRule.id == block_id))
    rule = result.scalar_one_or_none()
    if rule is None:
        raise HTTPException(
            status_code=status.HTTP_404_NOT_FOUND, detail="Block rule not found"
        )

    if teacher.role != "dev" and rule.created_by != teacher.id:
        raise HTTPException(
            status_code=status.HTTP_403_FORBIDDEN, detail="Access denied"
        )

    await session.delete(rule)
    await session.commit()
    logger.info("Teacher %s deleted block rule %s", teacher.id, block_id)
    return DataResponse(data={})
