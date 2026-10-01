import uuid
from io import BytesIO
from unittest.mock import AsyncMock

import pytest

from app.core.limiter import limiter
from app.core.permissions import require_teacher
from app.models.teacher_branding import TeacherBranding
from app.routers import teacher_branding as branding_router
from app.services.storage import CLOUDINARY_BRANDING_IMAGE_NAMESPACE
from tests.conftest import MockScalarResult, make_user

PNG = b"\x89PNG\r\n\x1a\n" + b"\x00" * 32
BLOCK_URL = "https://res.cloudinary.com/demo/image/upload/vidi/branding/block.png"
LOCK_URL = "https://res.cloudinary.com/demo/image/upload/vidi/branding/lock.png"


@pytest.fixture(autouse=True)
def _isolated(monkeypatch):
    limiter.reset()
    monkeypatch.setattr(branding_router, "audit", AsyncMock())
    yield
    limiter.reset()


@pytest.fixture
def teacher():
    return make_user(uuid.uuid4(), role="teacher")


@pytest.fixture
def as_teacher(teacher):
    from app import main as app_module

    app_module.app.dependency_overrides[require_teacher] = lambda: teacher
    return teacher


def _stored(mock_session):
    """The branding row the router added to the session."""
    added = [c.args[0] for c in mock_session.add.call_args_list]
    assert len(added) == 1 and isinstance(added[0], TeacherBranding)
    return added[0]


def test_get_without_branding_returns_app_defaults(client, as_teacher):
    response = client.get("/api/teacher/branding")

    assert response.status_code == 200
    assert response.json()["data"] == {
        "home_image_url": None,
        "lock_image_url": None,
        "app_block_image_url": None,
        "launcher_icon": None,
        "updated_at": None,
    }


def test_developer_account_cannot_own_branding(client):
    from app import main as app_module

    developer = make_user(uuid.uuid4(), role="dev")
    app_module.app.dependency_overrides[require_teacher] = lambda: developer

    assert client.get("/api/teacher/branding").status_code == 403
    assert client.delete("/api/teacher/branding/lock-image").status_code == 403


def test_upload_creates_branding_in_the_branding_namespace(
    client, as_teacher, mock_session, monkeypatch
):
    upload = AsyncMock(return_value=BLOCK_URL)
    monkeypatch.setattr(branding_router, "upload_lock_image", upload)

    response = client.post(
        "/api/teacher/branding/app-block-image",
        files={"file": ("block.png", PNG, "image/png")},
    )

    assert response.status_code == 200
    assert response.json()["data"]["app_block_image_url"] == BLOCK_URL
    assert response.json()["data"]["lock_image_url"] is None
    assert upload.await_args.kwargs["namespace"] == CLOUDINARY_BRANDING_IMAGE_NAMESPACE
    row = _stored(mock_session)
    assert row.teacher_id == as_teacher.id
    assert row.app_block_image_url == BLOCK_URL
    assert row.lock_image_url is None
    mock_session.commit.assert_awaited()


def test_upload_replaces_only_the_requested_image(
    client, as_teacher, mock_session, monkeypatch
):
    existing = TeacherBranding(
        teacher_id=as_teacher.id,
        lock_image_url=LOCK_URL,
        app_block_image_url=BLOCK_URL,
    )
    mock_session.execute = AsyncMock(return_value=MockScalarResult(existing))
    new_url = "https://res.cloudinary.com/demo/image/upload/vidi/branding/new.png"
    monkeypatch.setattr(
        branding_router, "upload_lock_image", AsyncMock(return_value=new_url)
    )

    response = client.post(
        "/api/teacher/branding/lock-image",
        files={"file": ("lock.png", PNG, "image/png")},
    )

    assert response.status_code == 200
    assert existing.lock_image_url == new_url
    assert existing.app_block_image_url == BLOCK_URL
    mock_session.add.assert_not_called()


def test_reset_clears_only_the_requested_image(client, as_teacher, mock_session):
    existing = TeacherBranding(
        teacher_id=as_teacher.id,
        lock_image_url=LOCK_URL,
        app_block_image_url=BLOCK_URL,
    )
    mock_session.execute = AsyncMock(return_value=MockScalarResult(existing))

    response = client.delete("/api/teacher/branding/app-block-image")

    assert response.status_code == 200
    assert existing.app_block_image_url is None
    assert existing.lock_image_url == LOCK_URL


def test_reset_without_branding_creates_nothing(client, as_teacher, mock_session):
    response = client.delete("/api/teacher/branding/lock-image")

    assert response.status_code == 200
    assert response.json()["data"]["lock_image_url"] is None
    mock_session.add.assert_not_called()
    mock_session.commit.assert_not_awaited()


def test_unknown_image_kind_is_rejected(client, as_teacher):
    response = client.post(
        "/api/teacher/branding/launcher-icon",
        files={"file": ("icon.png", PNG, "image/png")},
    )

    assert response.status_code == 422


def test_invalid_image_is_rejected_before_storage(client, as_teacher, mock_session):
    response = client.post(
        "/api/teacher/branding/lock-image",
        files={"file": ("lock.svg", BytesIO(b"<svg></svg>"), "image/svg+xml")},
    )

    assert response.status_code == 400
    mock_session.add.assert_not_called()


def test_home_image_is_its_own_slot(client, as_teacher, mock_session, monkeypatch):
    home_url = "https://res.cloudinary.com/demo/image/upload/vidi/branding/home.png"
    monkeypatch.setattr(
        branding_router, "upload_lock_image", AsyncMock(return_value=home_url)
    )

    response = client.post(
        "/api/teacher/branding/home-image",
        files={"file": ("home.png", PNG, "image/png")},
    )

    assert response.status_code == 200
    assert response.json()["data"]["home_image_url"] == home_url
    row = _stored(mock_session)
    assert row.home_image_url == home_url
    assert row.lock_image_url is None
    assert row.app_block_image_url is None


def _signed_in(teacher, actor):
    """Authenticate as `actor`, acting on `teacher` (impersonation when they differ)."""
    from fastapi import Request

    from app import main as app_module
    from app.core.permissions import get_current_user

    def current_user(request: Request):
        request.state.auth_user = actor
        return teacher

    app_module.app.dependency_overrides[get_current_user] = current_user


def test_developer_sets_a_bundled_launcher_icon(client, teacher, mock_session):
    developer = make_user(uuid.uuid4(), role="dev")
    _signed_in(teacher, developer)

    response = client.put(
        "/api/teacher/branding/launcher-icon", json={"key": "umit_yilmaz"}
    )

    assert response.status_code == 200
    assert response.json()["data"]["launcher_icon"] == "umit_yilmaz"
    row = _stored(mock_session)
    assert row.teacher_id == teacher.id
    assert row.launcher_icon == "umit_yilmaz"
    branding_router.audit.assert_awaited()
    assert branding_router.audit.await_args.kwargs["actor"] is developer


def test_teacher_cannot_pick_a_launcher_icon(client, teacher, mock_session):
    _signed_in(teacher, teacher)

    response = client.put(
        "/api/teacher/branding/launcher-icon", json={"key": "umit_yilmaz"}
    )

    assert response.status_code == 403
    mock_session.add.assert_not_called()


@pytest.mark.parametrize("key", ["", "Umit", "../icon", "a" * 41, "umit-yilmaz"])
def test_launcher_icon_key_must_name_a_bundled_resource(client, teacher, key):
    _signed_in(teacher, make_user(uuid.uuid4(), role="dev"))

    response = client.put("/api/teacher/branding/launcher-icon", json={"key": key})

    assert response.status_code == 422


def test_clearing_the_launcher_icon_restores_the_vidi_icon(client, teacher, mock_session):
    existing = TeacherBranding(teacher_id=teacher.id, launcher_icon="umit_yilmaz")
    mock_session.execute = AsyncMock(return_value=MockScalarResult(existing))
    _signed_in(teacher, make_user(uuid.uuid4(), role="dev"))

    response = client.put("/api/teacher/branding/launcher-icon", json={"key": None})

    assert response.status_code == 200
    assert existing.launcher_icon is None
