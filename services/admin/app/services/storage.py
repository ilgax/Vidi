import asyncio
import logging
import uuid
from collections.abc import Mapping
from io import BytesIO
from typing import Any, BinaryIO
from urllib.parse import urlsplit

import cloudinary
import cloudinary.uploader

from app.config import settings

logger = logging.getLogger(__name__)

MAX_LOCK_IMAGE_BYTES = 5 * 1024 * 1024
CLOUDINARY_LOCK_IMAGE_NAMESPACE = "vidi/lock-images"
CLOUDINARY_BRANDING_IMAGE_NAMESPACE = "vidi/branding"


class LockImageValidationError(ValueError):
    """The upload is not one of the supported lock-image formats/sizes."""


class LockImageStorageNotConfiguredError(RuntimeError):
    """The required server-side Cloudinary settings are incomplete."""


class LockImageUploadError(RuntimeError):
    """The image could not be uploaded or delivered by Cloudinary."""


def _validated_lock_image(file: BinaryIO) -> tuple[bytes, str, str] | None:
    """Read one bounded raster image and return its bytes, extension, and MIME type."""
    content = file.read(MAX_LOCK_IMAGE_BYTES + 1)
    if len(content) > MAX_LOCK_IMAGE_BYTES:
        return None

    if content.startswith(b"\x89PNG\r\n\x1a\n"):
        return content, ".png", "image/png"
    if content.startswith(b"\xff\xd8\xff"):
        return content, ".jpg", "image/jpeg"
    if content.startswith((b"GIF87a", b"GIF89a")):
        return content, ".gif", "image/gif"
    if len(content) >= 12 and content[:4] == b"RIFF" and content[8:12] == b"WEBP":
        return content, ".webp", "image/webp"
    return None


def _cloudinary_storage_config() -> tuple[str, str, str]:
    """Read explicit Cloudinary settings without consulting global env state."""
    required = {
        "CLOUDINARY_CLOUD_NAME": settings.CLOUDINARY_CLOUD_NAME,
        "CLOUDINARY_API_KEY": settings.CLOUDINARY_API_KEY,
        "CLOUDINARY_API_SECRET": settings.CLOUDINARY_API_SECRET,
    }
    missing = [name for name, value in required.items() if not str(value or "").strip()]
    if missing:
        logger.error(
            "Lock-image storage is not configured; missing: %s",
            ", ".join(missing),
        )
        raise LockImageStorageNotConfiguredError

    return (
        str(settings.CLOUDINARY_CLOUD_NAME).strip(),
        str(settings.CLOUDINARY_API_KEY).strip(),
        str(settings.CLOUDINARY_API_SECRET).strip(),
    )


def _cloudinary_upload_options(
    cloud_name: str,
    api_key: str,
    api_secret: str,
    namespace: str = CLOUDINARY_LOCK_IMAGE_NAMESPACE,
) -> dict[str, Any]:
    """Build authenticated upload options with a server-generated public ID."""
    return {
        "cloud_name": cloud_name,
        "api_key": api_key,
        "api_secret": api_secret,
        "public_id": f"{namespace}/{uuid.uuid4()}",
        "resource_type": "image",
        "overwrite": False,
        "use_filename": False,
        "unique_filename": False,
    }


def _secure_cloudinary_url(upload_result: object) -> str:
    """Extract the provider's HTTPS delivery URL without constructing one."""
    if not isinstance(upload_result, Mapping):
        logger.error("Cloudinary lock-image upload returned an invalid response")
        raise LockImageUploadError

    secure_url = upload_result.get("secure_url")
    if not isinstance(secure_url, str) or not secure_url.strip():
        logger.error("Cloudinary lock-image upload returned no secure_url")
        raise LockImageUploadError
    secure_url = secure_url.strip()

    try:
        parsed_url = urlsplit(secure_url)
    except ValueError:
        logger.error("Cloudinary lock-image upload returned an invalid secure_url")
        raise LockImageUploadError from None

    if parsed_url.scheme.lower() != "https" or not parsed_url.netloc:
        logger.error("Cloudinary lock-image upload returned a non-HTTPS secure_url")
        raise LockImageUploadError

    return secure_url


async def _upload_to_cloudinary(
    content: bytes,
    options: dict[str, Any],
) -> object:
    """Run the blocking Cloudinary SDK call outside the FastAPI event loop."""
    return await asyncio.to_thread(
        cloudinary.uploader.upload,
        BytesIO(content),
        **options,
    )


async def upload_lock_image(
    file: BinaryIO,
    _filename: str | None = None,
    namespace: str = CLOUDINARY_LOCK_IMAGE_NAMESPACE,
) -> str:
    """Validate, upload to Cloudinary, and return its HTTPS secure_url.

    The filename is intentionally ignored. The Cloudinary public ID is generated
    server-side so user-controlled names/extensions cannot select an asset path.
    """
    try:
        validated = _validated_lock_image(file)
    except Exception as exc:
        logger.exception("Failed to read lock-image upload")
        raise LockImageUploadError from exc

    if validated is None:
        logger.warning("Rejected invalid, unsupported, or oversized lock image")
        raise LockImageValidationError

    content, _extension, _content_type = validated
    cloud_name, api_key, api_secret = _cloudinary_storage_config()
    options = _cloudinary_upload_options(cloud_name, api_key, api_secret, namespace)

    try:
        upload_result = await _upload_to_cloudinary(content, options)
        return _secure_cloudinary_url(upload_result)
    except LockImageUploadError:
        raise
    except Exception as exc:
        logger.exception("Failed to upload lock image to Cloudinary")
        raise LockImageUploadError from exc
