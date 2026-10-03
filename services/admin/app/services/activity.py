"""Bounded, authorized read model over existing activity stores. No collection writes."""

import base64
import binascii
import json
import uuid
from dataclasses import dataclass
from datetime import UTC, datetime, timedelta

from fastapi import HTTPException
from sqlalchemy import (
    DateTime,
    String,
    case,
    cast,
    column,
    exists,
    func,
    literal,
    select,
    table,
    union_all,
)
from sqlalchemy.dialects.postgresql import UUID

from app.models.app_block import AppBlockAttempt
from app.models.device import Device
from app.models.dns_log import DnsLog
from app.models.ios_relay import RelayActivity
from app.models.media_activity import MediaActivity
from app.models.student_group import StudentGroup, StudentGroupMember
from app.models.user import User
from app.routers._teacher_helpers import _get_owned_device, _get_owned_student
from app.schemas.dns_log import KNOWN_BLOCK_CATEGORIES


@dataclass(frozen=True)
class ActivityScope:
    device_id: uuid.UUID | None = None
    student_id: uuid.UUID | None = None
    group_id: uuid.UUID | None = None


async def authorize_scope(session, teacher, scope: ActivityScope):
    # Explicit invalid scopes fail closed rather than falling back to the roster.
    if scope.device_id:
        await _get_owned_device(scope.device_id, teacher, session)
    if scope.student_id:
        await _get_owned_student(
            scope.student_id, teacher, session, include_inactive=True
        )
    if scope.group_id:
        query = select(StudentGroup).where(StudentGroup.id == scope.group_id)
        if teacher.role != "dev":
            query = query.where(StudentGroup.teacher_id == teacher.id)
        if (await session.execute(query)).scalar_one_or_none() is None:
            raise HTTPException(404, "Group not found")


def scope_predicates(teacher, scope: ActivityScope):
    predicates = [User.role == "student"]
    if teacher.role != "dev":
        predicates.append(User.created_by == teacher.id)
    if scope.device_id:
        predicates.append(Device.id == scope.device_id)
    if scope.student_id:
        predicates.append(User.id == scope.student_id)
    if scope.group_id:
        membership = (
            select(StudentGroupMember.student_id)
            .join(StudentGroup, StudentGroup.id == StudentGroupMember.group_id)
            .where(
                StudentGroupMember.group_id == scope.group_id,
                StudentGroupMember.student_id == User.id,
            )
        )
        if teacher.role != "dev":
            membership = membership.where(StudentGroup.teacher_id == teacher.id)
        predicates.append(exists(membership))
    return predicates


def utc(value):
    return value.replace(tzinfo=UTC) if value.tzinfo is None else value.astimezone(UTC)


def activity_range(since, until):
    end = utc(until) if until else datetime.now(UTC)
    start = utc(since) if since else end - timedelta(days=30)
    if start >= end or end - start > timedelta(days=90):
        raise HTTPException(400, "Choose a date range of up to 90 days")
    return start, end


def encode_cursor(row):
    return (
        base64.urlsafe_b64encode(
            json.dumps([utc(row["timestamp"]).isoformat(), row["key"]]).encode()
        )
        .decode()
        .rstrip("=")
    )


def decode_cursor(value):
    try:
        if not value or len(value) > 512:
            raise ValueError()
        at, key = json.loads(
            base64.b64decode(
                value + "=" * (-len(value) % 4), altchars=b"-_", validate=True
            )
        )
        parsed = datetime.fromisoformat(at)
        if (
            parsed.tzinfo is None
            or not 2000 <= parsed.year <= 2100
            or not isinstance(key, str)
            or len(key) != 32
            or any(c not in "0123456789abcdef" for c in key)
        ):
            raise ValueError()
        return utc(parsed), key
    except (ValueError, TypeError, binascii.Error, UnicodeDecodeError):
        raise HTTPException(400, "Invalid activity cursor") from None


switches = table(
    "android_user_switch_events",
    column("device_id", UUID),
    column("client_event_id", UUID),
    column("background_at", DateTime(timezone=True)),
    column("returned_at", DateTime(timezone=True)),
)


def activity_query(
    teacher, scope, *, kind="overview", start=None, end=None, before=None, limit=50
):
    """Limit each indexed source before merging; never load entire histories."""
    sources = []
    cursor = decode_cursor(before) if before else None
    empty = literal(None, type_=String)

    def add(
        model,
        device_id,
        at,
        identity,
        event_type,
        title,
        subtitle=empty,
        *,
        condition=None,
        reason=empty,
        categories=empty,
        uploaded=None,
        downloaded=None,
        period_start=None,
        connections=None,
    ):
        key = func.md5(
            literal(model.name if hasattr(model, "name") else model.__tablename__)
            + ":"
            + cast(identity, String)
        )
        query = (
            select(
                key.label("key"),
                at.label("timestamp"),
                event_type.label("type"),
                title.label("title"),
                subtitle.label("subtitle"),
                Device.id.label("device_id"),
                func.coalesce(Device.name, Device.model, Device.platform).label(
                    "device_name"
                ),
                User.id.label("student_id"),
                func.trim(
                    func.coalesce(User.name, "") + " " + func.coalesce(User.surname, "")
                ).label("student_name"),
                reason.label("reason"),
                categories.label("categories_json"),
                (uploaded if uploaded is not None else literal(0)).label("uploaded"),
                (downloaded if downloaded is not None else literal(0)).label(
                    "downloaded"
                ),
                (period_start if period_start is not None else at).label(
                    "period_start"
                ),
                (connections if connections is not None else literal(1)).label(
                    "connections"
                ),
            )
            .select_from(model)
            .join(Device, Device.id == device_id)
            .join(User, User.id == Device.student_id)
            .where(*scope_predicates(teacher, scope))
        )
        if start is not None:
            query = query.where(at >= start)
        if end is not None:
            query = query.where(at < end)
        if condition is not None:
            query = query.where(condition)
        if cursor:
            query = query.where(
                (at < cursor[0]) | ((at == cursor[0]) & (key < cursor[1]))
            )
        sources.append(
            select(query.order_by(at.desc(), key.desc()).limit(limit + 1).subquery())
        )

    if kind == "overview":
        add(
            MediaActivity,
            MediaActivity.device_id,
            MediaActivity.last_ended_at,
            MediaActivity.id,
            literal("media"),
            *(
                (
                    func.coalesce(MediaActivity.title, MediaActivity.app_name),
                    MediaActivity.app_name,
                )
                if teacher.role == "dev"
                # Teachers see the app and AI category, never the title.
                else (MediaActivity.app_name, func.coalesce(MediaActivity.category, ""))
            ),
        )
        add(
            switches,
            switches.c.device_id,
            switches.c.background_at,
            switches.c.client_event_id,
            literal("device"),
            literal("profile_switch"),
        )
    if kind in ("overview", "network", "blocks"):
        # Relay stores destination-minute aggregates. Within a represented minute
        # its connection is authoritative for iOS; DNS is supporting telemetry.
        # A correlated indexed EXISTS is part of the same bounded query, before
        # source limits and pagination. Do not apply the cursor to coverage: an
        # older DNS row must not reappear after its Relay event was paged past.
        coverage = (
            select(1)
            .select_from(RelayActivity)
            .where(
                RelayActivity.device_id == DnsLog.device_id,
                RelayActivity.bucket_start
                == func.date_trunc("minute", DnsLog.queried_at),
                func.lower(func.rtrim(RelayActivity.hostname, "."))
                == func.lower(func.rtrim(DnsLog.domain, ".")),
                RelayActivity.connections > 0,
            )
        )
        if start is not None:
            coverage = coverage.where(RelayActivity.last_seen >= start)
        if end is not None:
            coverage = coverage.where(RelayActivity.last_seen < end)
        dns_visible = (
            (Device.platform != "ios") | DnsLog.blocked.is_(True) | ~exists(coverage)
        )
        if kind == "blocks":
            dns_visible = dns_visible & DnsLog.blocked.is_(True)
        add(
            DnsLog,
            DnsLog.device_id,
            DnsLog.queried_at,
            DnsLog.id,
            case((DnsLog.blocked, "blocked"), else_="network"),
            DnsLog.domain,
            categories=cast(DnsLog.block_categories, String),
            condition=dns_visible,
            reason=case(
                (DnsLog.block_reason == "manual", "manual"),
                (DnsLog.blocked, "policy"),
                else_=None,
            ),
        )
        relay_identity = (
            cast(RelayActivity.device_id, String)
            + ":"
            + cast(RelayActivity.bucket_start, String)
            + ":"
            + RelayActivity.hostname
            + ":"
            + RelayActivity.destination_ip
            + ":"
            + RelayActivity.transport
            + ":"
            + RelayActivity.decision
            + ":"
            + RelayActivity.reason
        )
        add(
            RelayActivity,
            RelayActivity.device_id,
            RelayActivity.last_seen,
            relay_identity,
            case((RelayActivity.blocked > 0, "blocked"), else_="network"),
            func.coalesce(
                func.nullif(RelayActivity.hostname, ""), RelayActivity.destination_ip
            ),
            condition=RelayActivity.blocked > 0 if kind == "blocks" else None,
            reason=case((RelayActivity.blocked > 0, "policy"), else_=None),
            uploaded=RelayActivity.uploaded,
            downloaded=RelayActivity.downloaded,
            period_start=RelayActivity.first_seen,
            connections=RelayActivity.connections,
        )
    if kind in ("overview", "blocks"):
        add(
            AppBlockAttempt,
            AppBlockAttempt.device_id,
            AppBlockAttempt.attempted_at,
            AppBlockAttempt.id,
            literal("blocked"),
            func.coalesce(AppBlockAttempt.app_label, AppBlockAttempt.package_name),
            reason=case(
                *[
                    (AppBlockAttempt.reason == name, name)
                    for name in (
                        "always_block",
                        "temporary_block",
                        "daily_allowance",
                        "weekly_allowance",
                        "curfew",
                    )
                ],
                else_="policy",
            ),
        )
    feed = union_all(*sources).subquery()
    return (
        select(feed)
        .order_by(feed.c.timestamp.desc(), feed.c.key.desc())
        .limit(limit + 1)
    )


async def read_activity(session, teacher, scope, **kwargs):
    limit = kwargs.get("limit", 50)
    rows = (
        (await session.execute(activity_query(teacher, scope, **kwargs)))
        .mappings()
        .all()
    )
    items = [dict(row) for row in rows[:limit]]
    # Targets contain only public concepts; device references are transformed by
    # the existing privacy middleware, not embedded inside an unrewritable URL.
    for item in items:
        try:
            categories = json.loads(item.pop("categories_json") or "[]")
        except (ValueError, TypeError):
            categories = []
        item["categories"] = (
            [
                category
                for category in categories
                if isinstance(category, str) and category in KNOWN_BLOCK_CATEGORIES
            ]
            if isinstance(categories, list)
            else []
        )
        item["target"] = {
            "media": "media",
            "blocked": "blocks",
            "network": "network",
            "device": "overview",
        }[item["type"]]
    return {
        "items": items,
        "next_cursor": encode_cursor(rows[limit - 1]) if len(rows) > limit else None,
    }
