import logging
import uuid
import os
from typing import BinaryIO

import aiobotocore.session
from app.config import settings

logger = logging.getLogger(__name__)

async def upload_lock_image(file: BinaryIO, filename: str) -> str | None:
    """Uploads an image to R2 and returns the public URL."""
    
    # Require R2 config
    if not all([settings.R2_ACCESS_KEY_ID, settings.R2_SECRET_ACCESS_KEY, settings.R2_ENDPOINT]):
        logger.warning("R2 not configured for image uploads")
        return None

    # Generate unique filename to avoid collisions
    ext = os.path.splitext(filename)[1]
    s3_key = f"lock-images/{uuid.uuid4()}{ext}"

    session = aiobotocore.session.get_session()
    async with session.create_client(
        's3',
        endpoint_url=settings.R2_ENDPOINT,
        aws_access_key_id=settings.R2_ACCESS_KEY_ID,
        aws_secret_access_key=settings.R2_SECRET_ACCESS_KEY,
        region_name='auto' # R2 uses auto
    ) as client:
        try:
            await client.put_object(
                Bucket=settings.R2_BUCKET_NAME,
                Key=s3_key,
                Body=file,
                ContentType="image/png" # Standard for our use case, better detection could be added
            )
            
            # Construct public URL. 
            # Note: R2 buckets need 'Public Access' enabled or a Custom Domain to be reachable by the Android app.
            # We'll assume the user has configured this in Cloudflare.
            # If using custom domain: f"https://yourdomain.com/{s3_key}"
            # If using R2 dev endpoint: f"{settings.R2_ENDPOINT}/{settings.R2_BUCKET_NAME}/{s3_key}"
            
            return f"{settings.R2_ENDPOINT}/{settings.R2_BUCKET_NAME}/{s3_key}"
        except Exception:
            logger.exception("Failed to upload image to R2")
            return None
