import re
from io import BytesIO

import pytest

from app.core.permissions import require_teacher
from app.routers import teacher_lock_image as lock_image_router
from app.services import storage
from app.services.storage import (
    MAX_LOCK_IMAGE_BYTES,
    LockImageStorageNotConfiguredError,
    LockImageUploadError,
    _validated_lock_image,
    upload_lock_image,
)


class FakeR2Client:
    def __init__(self, calls, error=None):
        self.calls = calls
        self.error = error

    async def __aenter__(self):
        return self

    async def __aexit__(self, exc_type, exc, traceback):
        return None

    async def put_object(self, **kwargs):
        if self.error is not None:
            raise self.error
        self.calls.append(kwargs)


class FakeR2Session:
    def __init__(self, calls, error=None):
        self.calls = calls
        self.error = error
        self.client_args = None

    def create_client(self, service_name, **kwargs):
        self.client_args = (service_name, kwargs)
        return FakeR2Client(self.calls, self.error)


def _configure_lock_image_storage(monkeypatch, **overrides):
    values = {
        "R2_ACCESS_KEY_ID": "test-access-key",
        "R2_SECRET_ACCESS_KEY": "test-secret-key",
        "R2_ENDPOINT": "https://account-id.r2.cloudflarestorage.com",
        "LOCK_IMAGE_R2_BUCKET_NAME": "vidi-lock-images",
        "LOCK_IMAGE_PUBLIC_BASE_URL": "https://lock-images.example.com",
    }
    values.update(overrides)
    for name, value in values.items():
        monkeypatch.setattr(storage.settings, name, value)


def _valid_png():
    return BytesIO(b"\x89PNG\r\n\x1a\nimage-data")


def test_validated_lock_image_uses_detected_png_type():
    image = _valid_png()

    assert _validated_lock_image(image) == (
        b"\x89PNG\r\n\x1a\nimage-data",
        ".png",
        "image/png",
    )


@pytest.mark.parametrize(
    ("content", "extension", "content_type"),
    [
        (b"\xff\xd8\xffjpeg-data", ".jpg", "image/jpeg"),
        (b"GIF89agif-data", ".gif", "image/gif"),
        (b"RIFFxxxxWEBPwebp-data", ".webp", "image/webp"),
    ],
)
def test_validated_lock_image_supports_other_allowed_formats(
    content, extension, content_type
):
    assert _validated_lock_image(BytesIO(content)) == (
        content,
        extension,
        content_type,
    )


def test_validated_lock_image_rejects_non_raster_content():
    assert _validated_lock_image(BytesIO(b"<svg></svg>")) is None


def test_validated_lock_image_rejects_oversized_content():
    image = BytesIO(b"\x89PNG\r\n\x1a\n" + b"x" * MAX_LOCK_IMAGE_BYTES)

    assert _validated_lock_image(image) is None


@pytest.mark.asyncio
async def test_upload_uses_generated_key_dedicated_bucket_and_public_base(monkeypatch):
    _configure_lock_image_storage(
        monkeypatch,
        LOCK_IMAGE_PUBLIC_BASE_URL="https://lock-images.example.com///",
    )
    put_calls = []
    session = FakeR2Session(put_calls)
    monkeypatch.setattr(storage.aiobotocore.session, "get_session", lambda: session)

    public_url = await upload_lock_image(_valid_png(), "../../backup.sql")

    assert len(put_calls) == 1
    uploaded = put_calls[0]
    assert re.fullmatch(r"lock-images/[0-9a-f-]{36}\.png", uploaded["Key"])
    assert uploaded["Bucket"] == "vidi-lock-images"
    assert uploaded["ContentType"] == "image/png"
    assert uploaded["Body"] == b"\x89PNG\r\n\x1a\nimage-data"
    assert public_url.startswith("https://lock-images.example.com/lock-images/")
    assert "example.com//" not in public_url
    assert "r2.cloudflarestorage.com" not in public_url
    assert session.client_args[0] == "s3"
    assert session.client_args[1]["endpoint_url"] == (
        "https://account-id.r2.cloudflarestorage.com"
    )


@pytest.mark.asyncio
async def test_upload_requires_lock_image_storage_configuration(monkeypatch):
    _configure_lock_image_storage(monkeypatch, LOCK_IMAGE_PUBLIC_BASE_URL=None)

    with pytest.raises(LockImageStorageNotConfiguredError):
        await upload_lock_image(_valid_png())


@pytest.mark.asyncio
async def test_upload_rejects_public_base_equal_to_s3_endpoint(monkeypatch):
    _configure_lock_image_storage(
        monkeypatch,
        LOCK_IMAGE_PUBLIC_BASE_URL="https://account-id.r2.cloudflarestorage.com/",
    )

    with pytest.raises(LockImageStorageNotConfiguredError):
        await upload_lock_image(_valid_png())


@pytest.mark.asyncio
async def test_upload_rejects_backup_bucket_as_lock_image_bucket(monkeypatch):
    _configure_lock_image_storage(
        monkeypatch,
        LOCK_IMAGE_R2_BUCKET_NAME="vidi-backups",
    )

    with pytest.raises(LockImageStorageNotConfiguredError):
        await upload_lock_image(_valid_png())


@pytest.mark.asyncio
async def test_upload_wraps_r2_failures_without_returning_an_api_url(monkeypatch):
    _configure_lock_image_storage(monkeypatch)
    session = FakeR2Session([], RuntimeError("internal credentials and endpoint details"))
    monkeypatch.setattr(storage.aiobotocore.session, "get_session", lambda: session)

    with pytest.raises(LockImageUploadError):
        await upload_lock_image(_valid_png())


@pytest.mark.asyncio
async def test_route_returns_503_for_missing_storage_and_hides_upload_failures(
    client, monkeypatch
):
    from app import main as app_module

    app_module.app.dependency_overrides[require_teacher] = lambda: None

    invalid_image = client.post(
        "/api/teacher/lock-image",
        files={"file": ("lock.svg", b"<svg></svg>", "image/svg+xml")},
    )
    assert invalid_image.status_code == 400
    assert invalid_image.json()["detail"] == (
        "File must be a supported image no larger than 5 MiB"
    )

    _configure_lock_image_storage(monkeypatch, LOCK_IMAGE_PUBLIC_BASE_URL=None)
    missing_config = client.post(
        "/api/teacher/lock-image",
        files={"file": ("lock.png", _valid_png().read(), "image/png")},
    )
    assert missing_config.status_code == 503
    assert missing_config.json()["detail"] == "Lock-image storage is not configured"

    async def fail_upload(*args, **kwargs):
        raise LockImageUploadError("internal provider details")

    monkeypatch.setattr(lock_image_router, "upload_lock_image", fail_upload)
    upload_failure = client.post(
        "/api/teacher/lock-image",
        files={"file": ("lock.png", _valid_png().read(), "image/png")},
    )
    assert upload_failure.status_code == 502
    assert upload_failure.json()["detail"] == "Lock image could not be stored"
    assert "internal provider details" not in upload_failure.text
