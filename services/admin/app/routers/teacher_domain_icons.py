from typing import Annotated

from fastapi import APIRouter, Depends, HTTPException, Query, Request, Response
from sqlalchemy import func, select
from sqlalchemy.ext.asyncio import AsyncSession

from app.core.limiter import limiter
from app.core.permissions import require_teacher
from app.database import get_session
from app.models.device import Device
from app.models.dns_log import DnsLog
from app.models.user import User
from app.services.domain_icons import get_domain_icon, normalize_domain

router = APIRouter(prefix="/api/teacher", tags=["teacher-domain-icons"])


@router.get("/domain-icon")
@limiter.limit("120/minute")
async def domain_icon(
    request: Request,
    teacher: Annotated[User, Depends(require_teacher)],
    session: Annotated[AsyncSession, Depends(get_session)],
    domain: Annotated[str, Query(min_length=1, max_length=254)],
) -> Response:
    try:
        normalized = normalize_domain(domain)
    except (ValueError, UnicodeError) as exc:
        raise HTTPException(status_code=422, detail="Invalid domain") from exc
    # Authenticate and check visibility before using even a cached icon.
    query = (
        select(DnsLog.id)
        .join(Device, Device.id == DnsLog.device_id)
        .join(User, User.id == Device.student_id)
        .where(func.lower(func.rtrim(DnsLog.domain, ".")) == normalized)
        .limit(1)
    )
    if teacher.role != "dev":
        query = query.where(User.created_by == teacher.id)
    if (await session.execute(query)).scalar_one_or_none() is None:
        raise HTTPException(status_code=404, detail="Icon unavailable")
    icon = await get_domain_icon(normalized)
    headers = {
        "Cache-Control": "private, max-age=3600",
        "X-Content-Type-Options": "nosniff",
    }
    if icon is None:
        return Response(status_code=204, headers=headers)
    body, media_type = icon
    return Response(content=body, media_type=media_type, headers=headers)
