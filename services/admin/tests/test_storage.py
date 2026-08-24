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


def _configure_cloudinary(monkeypatch, **overrides):
    values = {
        "CLOUDINARY_CLOUD_NAME": "test-cloud",
        "CLOUDINARY_API_KEY": "test-api-key",
        "CLOUDINARY_API_SECRET": "test-api-secret",
    }
    values.update(overrides)
    for name, value in values.items():
        monkeypatch.setattr(storage.settings, name, value)


def _valid_png():
    return BytesIO(b"\x89PNG\r\n\x1a\nimage-data")


@pytest.fixture(autouse=True)
def block_real_cloudinary(monkeypatch):
    def unexpected_upload(*args, **kwargs):
        raise AssertionError("tests must not contact Cloudinary")

    monkeypatch.setattr(storage.cloudinary.uploader, "upload", unexpected_upload)


def _mock_cloudinary_upload(monkeypatch, response):
    calls = []

    def fake_upload(file, **options):
        calls.append({"content": file.read(), "options": options})
        return response

    monkeypatch.setattr(storage.cloudinary.uploader, "upload", fake_upload)
    return calls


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
async def test_upload_uses_generated_cloudinary_public_id_and_image_namespace(monkeypatch):
    _configure_cloudinary(monkeypatch)
    calls = _mock_cloudinary_upload(
        monkeypatch,
        {"secure_url": "https://res.cloudinary.com/test-cloud/image/upload/v1/lock"},
    )

    public_url = await upload_lock_image(_valid_png(), "../../backup.sql")

    assert public_url == "https://res.cloudinary.com/test-cloud/image/upload/v1/lock"
    assert len(calls) == 1
    uploaded = calls[0]
    assert uploaded["content"] == b"\x89PNG\r\n\x1a\nimage-data"
    options = uploaded["options"]
    assert options["resource_type"] == "image"
    assert options["overwrite"] is False
    assert options["use_filename"] is False
    assert options["unique_filename"] is False
    assert re.fullmatch(
        r"vidi/lock-images/[0-9a-f-]{36}", options["public_id"]
    )
    assert "backup.sql" not in options["public_id"]
    assert options["cloud_name"] == "test-cloud"
    assert options["api_key"] == "test-api-key"
    assert options["api_secret"] == "test-api-secret"


@pytest.mark.asyncio
async def test_upload_uses_async_thread_offload(monkeypatch):
    _configure_cloudinary(monkeypatch)
    calls = _mock_cloudinary_upload(
        monkeypatch,
        {"secure_url": "https://res.cloudinary.com/test-cloud/image/upload/v1/lock"},
    )
    thread_calls = []
    original_to_thread = storage.asyncio.to_thread

    async def record_to_thread(function, *args, **kwargs):
        thread_calls.append(function)
        return await original_to_thread(function, *args, **kwargs)

    monkeypatch.setattr(storage.asyncio, "to_thread", record_to_thread)

    await upload_lock_image(_valid_png())

    assert thread_calls == [storage.cloudinary.uploader.upload]
    assert len(calls) == 1


@pytest.mark.asyncio
async def test_upload_requires_cloudinary_storage_configuration(monkeypatch):
    _configure_cloudinary(monkeypatch, CLOUDINARY_API_SECRET=None)

    with pytest.raises(LockImageStorageNotConfiguredError):
        await upload_lock_image(_valid_png())


@pytest.mark.asyncio
@pytest.mark.parametrize(
    "response",
    [
        {},
        {"url": "https://res.cloudinary.com/test-cloud/image/upload/v1/lock"},
        {"secure_url": ""},
    ],
)
async def test_upload_requires_non_empty_secure_url(monkeypatch, response):
    _configure_cloudinary(monkeypatch)
    _mock_cloudinary_upload(monkeypatch, response)

    with pytest.raises(LockImageUploadError):
        await upload_lock_image(_valid_png())


@pytest.mark.asyncio
@pytest.mark.parametrize(
    "secure_url",
    [
        "http://res.cloudinary.com/test-cloud/image/upload/v1/lock",
        "not-a-url",
    ],
)
async def test_upload_rejects_non_https_delivery_url(monkeypatch, secure_url):
    _configure_cloudinary(monkeypatch)
    _mock_cloudinary_upload(monkeypatch, {"secure_url": secure_url})

    with pytest.raises(LockImageUploadError):
        await upload_lock_image(_valid_png())


@pytest.mark.asyncio
async def test_upload_wraps_cloudinary_failures_without_provider_details(monkeypatch):
    _configure_cloudinary(monkeypatch)

    def fail_upload(*args, **kwargs):
        raise RuntimeError("internal API secret and provider response details")

    monkeypatch.setattr(storage.cloudinary.uploader, "upload", fail_upload)

    with pytest.raises(LockImageUploadError) as error:
        await upload_lock_image(_valid_png())

    assert "API secret" not in str(error.value)
    assert "provider response" not in str(error.value)


@pytest.mark.asyncio
async def test_route_maps_invalid_image_to_400(client):
    from app import main as app_module

    app_module.app.dependency_overrides[require_teacher] = lambda: None

    response = client.post(
        "/api/teacher/lock-image",
        files={"file": ("lock.svg", b"<svg></svg>", "image/svg+xml")},
    )

    assert response.status_code == 400
    assert response.json()["detail"] == (
        "File must be a supported image no larger than 5 MiB"
    )


@pytest.mark.asyncio
async def test_route_maps_missing_configuration_to_503(client, monkeypatch):
    from app import main as app_module

    app_module.app.dependency_overrides[require_teacher] = lambda: None
    _configure_cloudinary(monkeypatch, CLOUDINARY_CLOUD_NAME=None)

    response = client.post(
        "/api/teacher/lock-image",
        files={"file": ("lock.png", _valid_png().read(), "image/png")},
    )

    assert response.status_code == 503
    assert response.json()["detail"] == "Lock-image storage is not configured"


@pytest.mark.asyncio
async def test_route_maps_cloudinary_failure_to_502_without_provider_details(
    client, monkeypatch
):
    from app import main as app_module

    app_module.app.dependency_overrides[require_teacher] = lambda: None

    async def fail_upload(*args, **kwargs):
        raise LockImageUploadError("internal provider API secret details")

    monkeypatch.setattr(lock_image_router, "upload_lock_image", fail_upload)

    response = client.post(
        "/api/teacher/lock-image",
        files={"file": ("lock.png", _valid_png().read(), "image/png")},
    )

    assert response.status_code == 502
    assert response.json()["detail"] == "Lock image could not be stored"
    assert "internal provider" not in response.text
    assert "API secret" not in response.text
