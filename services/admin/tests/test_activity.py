"""Exercise the actual bounded relational read model, including cross-tenant rows."""

import hashlib
import uuid
from datetime import UTC, datetime, timedelta
from types import SimpleNamespace
from unittest.mock import AsyncMock, patch

import pytest
from fastapi import HTTPException
from sqlalchemy import create_engine, text
from sqlalchemy.dialects import postgresql

from app.services.activity import (
    ActivityScope,
    activity_query,
    activity_range,
    authorize_scope,
    decode_cursor,
    read_activity,
)

NOW = datetime(2026, 9, 22, 12, tzinfo=UTC)
TEACHER, OTHER, STUDENT, FOREIGN, DEVICE, FOREIGN_DEVICE, GROUP = [
    uuid.uuid4() for _ in range(7)
]


@pytest.fixture
def store():
    engine = create_engine("sqlite://")
    conn = engine.connect()
    conn.connection.driver_connection.create_function(
        "md5", 1, lambda x: hashlib.md5(x.encode()).hexdigest()
    )
    conn.connection.driver_connection.create_function(
        "date_trunc",
        2,
        lambda unit, value: (
            datetime.fromisoformat(value)
            .replace(second=0, microsecond=0)
            .strftime("%Y-%m-%d %H:%M:%S.%f")
        ),
    )
    schemas = {
        "users": "id text, name text, surname text, created_by text, role text",
        "devices": "id text, student_id text, name text, model text, platform text",
        "student_groups": "id text, teacher_id text",
        "student_group_members": "group_id text, student_id text",
        "media_activities": "id text, device_id text, last_ended_at datetime, title text, app_name text, category text",
        "android_user_switch_events": "device_id text, client_event_id text, background_at datetime, returned_at datetime",
        "dns_logs": "id integer, device_id text, queried_at datetime, domain text, blocked boolean, block_reason text, block_categories text",
        "app_block_attempts": "id text, device_id text, attempted_at datetime, app_label text, package_name text, reason text",
        "relay_activity": "device_id text, bucket_start datetime, hostname text, destination_ip text, transport text, decision text, reason text, first_seen datetime, last_seen datetime, blocked integer, uploaded integer, downloaded integer, connections integer",
    }
    for table, columns in schemas.items():
        conn.execute(text(f"CREATE TABLE {table} ({columns})"))

    def insert(table, **values):
        values = {
            k: v.hex
            if isinstance(v, uuid.UUID)
            else v.replace(tzinfo=None).strftime("%Y-%m-%d %H:%M:%S.%f")
            if isinstance(v, datetime)
            else v
            for k, v in values.items()
        }
        conn.execute(
            text(
                f"INSERT INTO {table} ({','.join(values)}) VALUES ({','.join(':' + k for k in values)})"
            ),
            values,
        )

    for student, owner, device in [
        (STUDENT, TEACHER, DEVICE),
        (FOREIGN, OTHER, FOREIGN_DEVICE),
    ]:
        insert(
            "users",
            id=student,
            created_by=owner,
            name="Ada",
            surname="Student",
            role="student",
        )
        insert(
            "devices", id=device, student_id=student, name="Tablet", platform="android"
        )
    insert("student_groups", id=GROUP, teacher_id=TEACHER)
    insert("student_group_members", group_id=GROUP, student_id=STUDENT)
    insert("student_group_members", group_id=GROUP, student_id=FOREIGN)
    insert(
        "media_activities",
        id=uuid.uuid4(),
        device_id=DEVICE,
        last_ended_at=NOW,
        title="Physics",
        app_name="YouTube",
        category="education",
    )
    insert(
        "app_block_attempts",
        id=uuid.uuid4(),
        device_id=DEVICE,
        attempted_at=NOW - timedelta(minutes=1),
        app_label="Discord",
        package_name="com.discord",
        reason="internal_policy_exception",
    )
    insert(
        "relay_activity",
        device_id=DEVICE,
        bucket_start=NOW,
        last_seen=NOW - timedelta(minutes=2),
        first_seen=NOW - timedelta(minutes=3),
        hostname="example.com",
        destination_ip="",
        transport="masque",
        decision="allowed",
        reason="certificate_uuid_secret",
        blocked=0,
        uploaded=10,
        downloaded=20,
        connections=2,
    )
    insert(
        "android_user_switch_events",
        device_id=DEVICE,
        client_event_id=uuid.uuid4(),
        background_at=NOW - timedelta(minutes=3),
    )
    for i in range(25):
        insert(
            "dns_logs",
            id=i + 1,
            device_id=DEVICE,
            queried_at=NOW - timedelta(minutes=4 + i),
            domain=f"{i}.example.com",
            blocked=i % 2,
            block_reason="relay_health_timeout",
            block_categories='["facebook", "internal_exception"]',
        )
    insert(
        "dns_logs",
        id=100,
        device_id=FOREIGN_DEVICE,
        queried_at=NOW + timedelta(minutes=1),
        domain="private.example.com",
        blocked=1,
    )
    yield (
        SimpleNamespace(execute=AsyncMock(side_effect=lambda q: conn.execute(q))),
        insert,
    )
    conn.close()
    engine.dispose()


@pytest.mark.asyncio
@pytest.mark.parametrize(
    ("role", "expected"),
    [("teacher", ("YouTube", "education")), ("dev", ("Physics", "YouTube"))],
)
async def test_media_titles_are_dev_only(store, role, expected):
    page = await read_activity(
        store[0],
        SimpleNamespace(id=TEACHER, role=role),
        ActivityScope(device_id=DEVICE),
        limit=50,
    )
    media = [r for r in page["items"] if r["type"] == "media"]
    assert [(r["title"], r["subtitle"]) for r in media] == [expected]


@pytest.mark.asyncio
async def test_recent_is_five_newest_mixed_events_and_no_internal_reasons(store):
    page = await read_activity(
        store[0],
        SimpleNamespace(id=TEACHER, role="teacher"),
        ActivityScope(device_id=DEVICE),
        limit=5,
    )
    rows = page["items"]
    assert len(rows) == 5
    assert [r["type"] for r in rows] == [
        "media",
        "blocked",
        "network",
        "device",
        "network",
    ]
    assert [r["timestamp"] for r in rows] == sorted(
        (r["timestamp"] for r in rows), reverse=True
    )
    assert rows[1]["reason"] == "policy"
    assert rows[2]["uploaded"] == 10
    assert rows[4]["categories"] == ["facebook"]
    assert "internal_exception" not in str(page)
    for private in [
        "internal_policy_exception",
        "relay_health_timeout",
        "certificate_uuid_secret",
        "masque",
    ]:
        assert private not in str(page)


@pytest.mark.asyncio
async def test_cursor_pages_are_bounded_and_do_not_repeat_equal_timestamps(store):
    for i in range(10):
        store[1](
            "media_activities",
            id=uuid.uuid4(),
            device_id=DEVICE,
            last_ended_at=NOW,
            title=str(i),
            app_name="Music",
        )
    seen, cursor = [], None
    while True:
        page = await read_activity(
            store[0],
            SimpleNamespace(id=TEACHER, role="teacher"),
            ActivityScope(),
            limit=5,
            before=cursor,
        )
        assert len(page["items"]) <= 5
        seen.extend(r["key"] for r in page["items"])
        cursor = page["next_cursor"]
        if not cursor:
            break
    assert len(seen) == len(set(seen)) == 39


@pytest.mark.asyncio
@pytest.mark.parametrize(
    "scope",
    [
        ActivityScope(),
        ActivityScope(group_id=GROUP),
        ActivityScope(student_id=STUDENT),
        ActivityScope(device_id=DEVICE),
    ],
)
async def test_all_scopes_remain_inside_teacher_tenant(store, scope):
    page = await read_activity(
        store[0], SimpleNamespace(id=TEACHER, role="teacher"), scope, limit=100
    )
    assert len(page["items"]) == 29
    assert all(r["device_id"] == DEVICE for r in page["items"])


@pytest.mark.asyncio
async def test_conflicting_scopes_return_empty_and_filters_apply_on_server(store):
    teacher = SimpleNamespace(id=TEACHER, role="teacher")
    page = await read_activity(
        store[0], teacher, ActivityScope(device_id=FOREIGN_DEVICE), limit=5
    )
    assert page == {"items": [], "next_cursor": None}
    page = await read_activity(
        store[0],
        teacher,
        ActivityScope(),
        kind="blocks",
        start=NOW - timedelta(minutes=2),
        end=NOW,
    )
    assert [r["title"] for r in page["items"]] == ["Discord"]


@pytest.mark.asyncio
async def test_explicit_unauthorized_scope_is_rejected_before_reading():
    with (
        patch(
            "app.services.activity._get_owned_device",
            new=AsyncMock(side_effect=HTTPException(404, "Device not found")),
        ),
        pytest.raises(HTTPException) as exc,
    ):
        await authorize_scope(
            AsyncMock(),
            SimpleNamespace(id=TEACHER, role="teacher"),
            ActivityScope(device_id=FOREIGN_DEVICE),
        )
    assert exc.value.status_code == 404


def test_production_query_bounds_every_source_and_retains_ownership():
    query = activity_query(
        SimpleNamespace(id=TEACHER, role="teacher"),
        ActivityScope(device_id=DEVICE),
        limit=5,
    )
    sql = str(
        query.compile(
            dialect=postgresql.dialect(), compile_kwargs={"literal_binds": True}
        )
    )
    assert sql.count("LIMIT 6") == 6
    assert sql.count("users.created_by =") == 5
    assert sql.count("devices.id =") >= 5


@pytest.mark.parametrize("value", ["oops", "e30", "W10", "!" * 513])
def test_invalid_cursor(value):
    with pytest.raises(HTTPException):
        decode_cursor(value)


def test_bounded_date_range():
    assert activity_range(None, NOW) == (NOW - timedelta(days=30), NOW)
    for start in [NOW, NOW + timedelta(days=1), NOW - timedelta(days=91)]:
        with pytest.raises(HTTPException):
            activity_range(start, NOW)


def authenticate_activity(client, user):
    from fastapi import Request

    from app import main
    from app.core.permissions import get_current_user, require_teacher

    async def current(request: Request):
        request.state.auth_user = user
        return user

    main.app.dependency_overrides[get_current_user] = current
    main.app.dependency_overrides[require_teacher] = current


def test_activity_requires_authentication(client):
    assert client.get("/api/teacher/activity").status_code == 401


@pytest.mark.parametrize(
    "path",
    [
        "/api/teacher/activity",
        "/api/teacher/activity/network-summary",
        "/api/teacher/activity/recent",
    ],
)
def test_activity_endpoints_reject_foreign_device(client, mock_session, path):
    from tests.conftest import MockScalarResult, make_device, make_user

    teacher = make_user(TEACHER)
    authenticate_activity(client, teacher)
    mock_session.execute.side_effect = [
        MockScalarResult(make_device(FOREIGN_DEVICE, FOREIGN)),
        MockScalarResult(make_user(FOREIGN, role="student", created_by=OTHER)),
    ]
    with patch("app.routers.teacher_activity.read_activity", new=AsyncMock()) as read:
        response = client.get(path, params={"device_id": str(FOREIGN_DEVICE)})
    assert response.status_code == 403
    read.assert_not_awaited()


def test_recent_endpoint_uses_five_and_empty_state(client, mock_session):
    from tests.conftest import MockScalarResult, make_device, make_user

    teacher = make_user(TEACHER)
    authenticate_activity(client, teacher)
    mock_session.execute.side_effect = [
        MockScalarResult(make_device(DEVICE, STUDENT)),
        MockScalarResult(make_user(STUDENT, role="student", created_by=TEACHER)),
    ]
    with patch(
        "app.routers.teacher_activity.read_activity",
        new=AsyncMock(return_value={"items": [], "next_cursor": None}),
    ) as read:
        response = client.get(
            "/api/teacher/activity/recent", params={"device_id": str(DEVICE)}
        )
    assert response.status_code == 200
    assert response.json()["data"] == {"items": []}
    assert read.await_args.kwargs == {"limit": 5}


def test_group_filter_does_not_fall_back_to_all_students(client, mock_session):
    from tests.conftest import make_user

    authenticate_activity(client, make_user(TEACHER))
    with patch("app.routers.teacher_activity.read_activity", new=AsyncMock()) as read:
        response = client.get(
            "/api/teacher/activity", params={"group_id": str(uuid.uuid4())}
        )
    assert response.status_code == 404
    read.assert_not_awaited()


@pytest.mark.asyncio
@pytest.mark.parametrize("kind", ["overview", "network"])
@pytest.mark.parametrize("platform", ["ios", "android"])
async def test_relay_authority_deduplicates_ios_dns_before_limits_and_cursors(
    store, kind, platform
):
    session, insert = store
    device = uuid.uuid4()
    insert("devices", id=device, student_id=STUDENT, name="Scoped", platform=platform)
    for i in range(8):
        at = NOW - timedelta(minutes=i)
        insert(
            "dns_logs",
            id=200 + i,
            device_id=device,
            queried_at=at,
            domain="YouTube.COM.",
            blocked=False,
        )
        insert(
            "relay_activity",
            device_id=device,
            bucket_start=at,
            first_seen=at + timedelta(seconds=1),
            last_seen=at + timedelta(seconds=20),
            hostname="youtube.com",
            destination_ip="",
            transport="tcp",
            decision="allowed",
            reason="",
            blocked=0,
            uploaded=1,
            downloaded=2,
            connections=1,
        )
    insert(
        "media_activities",
        id=uuid.uuid4(),
        device_id=device,
        last_ended_at=NOW + timedelta(minutes=2),
        title="Physics",
        app_name="YouTube",
    )
    insert(
        "app_block_attempts",
        id=uuid.uuid4(),
        device_id=device,
        attempted_at=NOW + timedelta(minutes=1),
        app_label="Discord",
        reason="always_block",
    )
    teacher = SimpleNamespace(id=TEACHER, role="teacher")
    query = {"kind": kind, "limit": 5}
    page = await read_activity(
        session, teacher, ActivityScope(device_id=device), **query
    )
    assert len(page["items"]) == 5
    network = [row for row in page["items"] if row["type"] == "network"]
    if kind == "overview":
        assert [row["type"] for row in page["items"][:2]] == ["media", "blocked"]
    if platform == "ios":
        assert all(row["uploaded"] == 1 for row in network)
        assert len({row["period_start"].minute for row in network}) == len(network)
    else:
        assert any(row["title"] == "YouTube.COM." for row in page["items"])
    rows = list(page["items"])
    while page["next_cursor"]:
        page = await read_activity(
            session,
            teacher,
            ActivityScope(device_id=device),
            before=page["next_cursor"],
            **query,
        )
        rows.extend(page["items"])
    assert len(rows) == (8 if platform == "ios" else 16) + (
        2 if kind == "overview" else 0
    )
    assert session.execute.call_count <= 5


@pytest.mark.asyncio
async def test_ios_dns_blocks_and_uncovered_minutes_remain_visible(store):
    session, insert = store
    device = uuid.uuid4()
    insert("devices", id=device, student_id=STUDENT, name="iPad", platform="ios")
    for i, blocked in enumerate([True, False]):
        insert(
            "dns_logs",
            id=300 + i,
            device_id=device,
            queried_at=NOW - timedelta(minutes=i),
            domain="youtube.com",
            blocked=blocked,
            block_reason="manual",
        )
    for relay_device, at in [
        (FOREIGN_DEVICE, NOW - timedelta(minutes=1)),
        (device, NOW - timedelta(minutes=2)),
    ]:
        insert(
            "relay_activity",
            device_id=relay_device,
            bucket_start=at,
            first_seen=at,
            last_seen=at,
            hostname="youtube.com",
            destination_ip="",
            transport="tcp",
            decision="allowed",
            reason="",
            blocked=0,
            uploaded=1,
            downloaded=2,
            connections=1,
        )
    page = await read_activity(
        session,
        SimpleNamespace(id=TEACHER, role="teacher"),
        ActivityScope(device_id=device),
        kind="network",
    )
    assert [r["type"] for r in page["items"]] == ["blocked", "network", "network"]
    assert page["items"][0]["reason"] == "manual"
    assert page["items"][1]["uploaded"] == 0
    assert all(r["device_id"] == device for r in page["items"])


def test_network_summary_returns_json_numbers(client, mock_session):
    from decimal import Decimal

    from tests.conftest import MockScalarResult, make_device, make_user

    class Rows:
        def __init__(self, rows):
            self.rows = rows

        def mappings(self):
            return self

        def one(self):
            return self.rows[0]

        def all(self):
            return self.rows

    teacher = make_user(TEACHER)
    authenticate_activity(client, teacher)
    hour = datetime(2026, 9, 30, 10, tzinfo=UTC)
    mock_session.execute.side_effect = [
        MockScalarResult(make_device(DEVICE, STUDENT)),
        MockScalarResult(make_user(STUDENT, role="student", created_by=TEACHER)),
        Rows([{"uploaded": Decimal(2048), "downloaded": Decimal(4096)}]),
        Rows([{"name": "example.com", "uploaded": Decimal(2048), "downloaded": Decimal(4096), "connections": Decimal(3), "blocked": Decimal(1)}]),
        Rows([{"start": hour, "bytes": Decimal(6144)}]),
    ]
    response = client.get(
        "/api/teacher/activity/network-summary", params={"device_id": str(DEVICE)}
    )
    assert response.status_code == 200, response.text
    data = response.json()["data"]
    assert data["totals"] == {"uploaded": 2048, "downloaded": 4096}
    assert data["destinations"] == [
        {"name": "example.com", "uploaded": 2048, "downloaded": 4096, "connections": 3, "blocked": 1}
    ]
    assert data["series"][0]["bytes"] == 6144
