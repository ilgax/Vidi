import logging
import uuid
from typing import BinaryIO
from urllib.parse import urlsplit

import aiobotocore.session

from app.config import settings

logger = logging.getLogger(__name__)

MAX_LOCK_IMAGE_BYTES = 5 * 1024 * 1024


class LockImageValidationError(ValueError):
    """The upload is not one of the supported lock-image formats/sizes."""


class LockImageStorageNotConfiguredError(RuntimeError):
    """The dedicated lock-image storage settings are incomplete or unsafe."""


class LockImageUploadError(RuntimeError):
    """The image could not be uploaded to the configured object storage."""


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


def _lock_image_storage_config() -> tuple[str, str, str, str, str]:
    """Return lock-image storage settings without ever falling back to backups."""
    required = {
        "R2_ACCESS_KEY_ID": settings.R2_ACCESS_KEY_ID,
        "R2_SECRET_ACCESS_KEY": settings.R2_SECRET_ACCESS_KEY,
        "R2_ENDPOINT": settings.R2_ENDPOINT,
        "LOCK_IMAGE_R2_BUCKET_NAME": settings.LOCK_IMAGE_R2_BUCKET_NAME,
        "LOCK_IMAGE_PUBLIC_BASE_URL": settings.LOCK_IMAGE_PUBLIC_BASE_URL,
    }
    missing = [name for name, value in required.items() if not str(value or "").strip()]
    if missing:
        logger.error(
            "Lock-image storage is not configured; missing: %s",
            ", ".join(missing),
        )
        raise LockImageStorageNotConfiguredError

    access_key = str(settings.R2_ACCESS_KEY_ID).strip()
    secret_key = str(settings.R2_SECRET_ACCESS_KEY).strip()
    endpoint = str(settings.R2_ENDPOINT).strip()
    bucket = str(settings.LOCK_IMAGE_R2_BUCKET_NAME).strip()
    public_base = str(settings.LOCK_IMAGE_PUBLIC_BASE_URL).strip()

    # Never allow an explicit misconfiguration to turn the private backup
    # bucket into the public lock-image bucket.
    if bucket == str(settings.R2_BUCKET_NAME).strip():
        logger.error(
            "Lock-image storage is not configured: "
            "LOCK_IMAGE_R2_BUCKET_NAME must be separate from R2_BUCKET_NAME"
        )
        raise LockImageStorageNotConfiguredError

    try:
        public_parts = urlsplit(public_base)
        endpoint_parts = urlsplit(endpoint)
    except ValueError as exc:
        logger.error(
            "Lock-image storage is not configured: "
            "R2_ENDPOINT or LOCK_IMAGE_PUBLIC_BASE_URL is not a valid URL"
        )
        raise LockImageStorageNotConfiguredError from exc

    if (
        endpoint_parts.scheme.lower() != "https"
        or not endpoint_parts.netloc
        or endpoint_parts.username is not None
        or endpoint_parts.password is not None
        or endpoint_parts.query
        or endpoint_parts.fragment
    ):
        logger.error(
            "Lock-image storage is not configured: "
            "R2_ENDPOINT must be an HTTPS API endpoint without embedded credentials"
        )
        raise LockImageStorageNotConfiguredError

    if (
        public_parts.scheme.lower() != "https"
        or not public_parts.netloc
        or public_parts.username is not None
        or public_parts.password is not None
        or public_parts.query
        or public_parts.fragment
    ):
        logger.error(
            "Lock-image storage is not configured: "
            "LOCK_IMAGE_PUBLIC_BASE_URL must be an HTTPS public base without credentials or query data"
        )
        raise LockImageStorageNotConfiguredError

    # A public base accidentally copied from the S3 API endpoint would recreate
    # the original bug. Fail closed instead of handing that URL to Android.
    if (
        endpoint.rstrip("/") == public_base.rstrip("/")
        or (
            endpoint_parts.scheme.lower() == public_parts.scheme.lower()
            and endpoint_parts.netloc.lower() == public_parts.netloc.lower()
        )
    ):
        logger.error(
            "Lock-image storage is not configured: "
            "LOCK_IMAGE_PUBLIC_BASE_URL must be separate from R2_ENDPOINT"
        )
        raise LockImageStorageNotConfiguredError

    return access_key, secret_key, endpoint, bucket, public_base


def _lock_image_public_url(public_base: str, s3_key: str) -> str:
    """Join a configured public object origin and generated key safely."""
    return f"{public_base.rstrip('/')}/{s3_key.lstrip('/')}"


async def upload_lock_image(file: BinaryIO, _filename: str | None = None) -> str:
    """Upload a validated lock image and return its public delivery URL.

    The filename is intentionally ignored. Object keys are generated server-side
    so user-controlled names/extensions cannot select an object path.
    """
    try:
        validated = _validated_lock_image(file)
    except Exception as exc:
        logger.exception("Failed to read lock-image upload")
        raise LockImageUploadError from exc

    if validated is None:
        logger.warning("Rejected invalid, unsupported, or oversized lock image")
        raise LockImageValidationError

    content, ext, content_type = validated
    s3_key = f"lock-images/{uuid.uuid4()}{ext}"
    access_key, secret_key, endpoint, bucket, public_base = _lock_image_storage_config()

    try:
        session = aiobotocore.session.get_session()
        async with session.create_client(
            "s3",
            endpoint_url=endpoint,
            aws_access_key_id=access_key,
            aws_secret_access_key=secret_key,
            region_name="auto",
        ) as client:
            await client.put_object(
                Bucket=bucket,
                Key=s3_key,
                Body=content,
                ContentType=content_type,
            )
    except Exception as exc:
        logger.exception("Failed to upload lock image to configured R2 storage")
        raise LockImageUploadError from exc

    return _lock_image_public_url(public_base, s3_key)
