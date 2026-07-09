import logging
import uuid
from typing import BinaryIO

import aiobotocore.session

from app.config import settings

logger = logging.getLogger(__name__)

MAX_LOCK_IMAGE_BYTES = 5 * 1024 * 1024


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


async def upload_lock_image(file: BinaryIO, filename: str) -> str | None:
    """Upload a validated lock image to R2 and return its public URL."""
    if not all(
        [
            settings.R2_ACCESS_KEY_ID,
            settings.R2_SECRET_ACCESS_KEY,
            settings.R2_ENDPOINT,
        ]
    ):
        logger.warning("R2 not configured for image uploads")
        return None

    validated = _validated_lock_image(file)
    if validated is None:
        logger.warning("Rejected invalid or oversized lock image")
        return None
    content, ext, content_type = validated
    s3_key = f"lock-images/{uuid.uuid4()}{ext}"

    session = aiobotocore.session.get_session()
    async with session.create_client(
        "s3",
        endpoint_url=settings.R2_ENDPOINT,
        aws_access_key_id=settings.R2_ACCESS_KEY_ID,
        aws_secret_access_key=settings.R2_SECRET_ACCESS_KEY,
        region_name="auto",
    ) as client:
        try:
            await client.put_object(
                Bucket=settings.R2_BUCKET_NAME,
                Key=s3_key,
                Body=content,
                ContentType=content_type,
            )
            return f"{settings.R2_ENDPOINT}/{settings.R2_BUCKET_NAME}/{s3_key}"
        except Exception:
            logger.exception("Failed to upload image to R2")
            return None
