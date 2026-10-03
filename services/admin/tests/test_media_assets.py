import uuid
from datetime import timedelta
from types import SimpleNamespace
from unittest.mock import AsyncMock, MagicMock

import pytest

from app.models.media_activity import MediaActivityAsset
from tests.conftest import make_user
from tests.test_media_activity import (
    NOW,
    activity_row,
    row_result,
    scalar_result,
    set_auth_override,
)

HASH = "a" * 64


def one(value):
    result = MagicMock()
    result.scalar_one_or_none.return_value = value
    return result


@pytest.mark.parametrize("mime", ["image/png", "image/jpeg"])
def test_owned_asset_mime_and_headers(
    client, mock_session, teacher_id, device_id, student_id, mime
):
    teacher = make_user(teacher_id, "teacher")
    set_auth_override(client, mock_session, teacher)
    mock_session.execute = AsyncMock(
        side_effect=[
            one(SimpleNamespace(id=device_id, student_id=student_id)),
            one(SimpleNamespace(id=student_id, created_by=teacher_id)),
        ]
    )
    # The hash is one of the device's app icons, the only assets teachers load.
    mock_session.scalar = AsyncMock(return_value=True)
    mock_session.get = AsyncMock(
        return_value=SimpleNamespace(body=b"normalized", mime_type=mime)
    )
    response = client.get(f"/api/teacher/media-assets/{device_id}/{HASH}")
    assert response.status_code == 200
    assert response.content == b"normalized"
    assert response.headers["content-type"] == mime
    assert response.headers["x-content-type-options"] == "nosniff"
    assert response.headers["cache-control"] == "private, no-store"
    assert "etag" not in response.headers
    mock_session.get.assert_awaited_once_with(MediaActivityAsset, (device_id, HASH))


def test_other_teacher_cannot_read(
    client, mock_session, teacher_id, device_id, student_id
):
    set_auth_override(client, mock_session, make_user(teacher_id, "teacher"))
    mock_session.execute = AsyncMock(
        side_effect=[
            one(SimpleNamespace(id=device_id, student_id=student_id)),
            one(SimpleNamespace(id=student_id, created_by=uuid.uuid4())),
        ]
    )
    mock_session.get = AsyncMock()
    assert (
        client.get(f"/api/teacher/media-assets/{device_id}/{HASH}").status_code == 403
    )
    mock_session.get.assert_not_awaited()


def test_dev_missing_and_invalid_hash(client, mock_session, teacher_id, device_id):
    set_auth_override(client, mock_session, make_user(teacher_id, "dev"))
    mock_session.get = AsyncMock(return_value=None)
    assert (
        client.get(f"/api/teacher/media-assets/{device_id}/{HASH}").status_code == 404
    )
    assert (
        client.get(f"/api/teacher/media-assets/{device_id}/{HASH.upper()}").status_code
        == 400
    )


def test_activity_hashes_and_latest_multidevice_summary_icon(
    client, mock_session, teacher_id
):
    set_auth_override(client, mock_session, make_user(teacher_id, "dev"))
    old_device, new_device = uuid.uuid4(), uuid.uuid4()
    activity = activity_row(device_id=new_device)
    activity.artwork_sha256 = "b" * 64
    activity.app_icon_sha256 = HASH
    mock_session.execute = AsyncMock(
        side_effect=[
            scalar_result([activity]),
            row_result([(activity.id, NOW - timedelta(minutes=10), NOW)]),
            row_result(
                [
                    (
                        "spotify",
                        "Spotify",
                        old_device,
                        "c" * 64,
                        NOW - timedelta(minutes=10),
                        NOW - timedelta(minutes=2),
                    ),
                    (
                        "spotify",
                        "Spotify",
                        new_device,
                        HASH,
                        NOW - timedelta(minutes=5),
                        NOW,
                    ),
                    (
                        "spotify",
                        "Spotify",
                        old_device,
                        None,
                        NOW - timedelta(minutes=1),
                        NOW + timedelta(minutes=1),
                    ),
                ]
            ),
        ]
    )
    response = client.get(
        "/api/teacher/media-activities",
        params={
            "since": (NOW - timedelta(hours=1)).isoformat(),
            "until": NOW.isoformat(),
        },
    )
    assert response.status_code == 200
    data = response.json()["data"]
    assert data["items"][0]["artwork_sha256"] == "b" * 64
    assert data["items"][0]["app_icon_sha256"] == HASH
    assert data["summary"] == {
        "total_playing_ms": 600_000,
        "apps": [
            {
                "package_name": "spotify",
                "app_name": "Spotify",
                "playing_ms": 600_000,
                "icon_device_id": str(new_device),
                "app_icon_sha256": HASH,
            }
        ],
    }
