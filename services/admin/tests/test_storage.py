from io import BytesIO

from app.services.storage import MAX_LOCK_IMAGE_BYTES, _validated_lock_image


def test_validated_lock_image_uses_detected_png_type():
    image = BytesIO(b"\x89PNG\r\n\x1a\nimage-data")

    assert _validated_lock_image(image) == (
        b"\x89PNG\r\n\x1a\nimage-data",
        ".png",
        "image/png",
    )


def test_validated_lock_image_rejects_non_raster_content():
    assert _validated_lock_image(BytesIO(b"<svg></svg>")) is None


def test_validated_lock_image_rejects_oversized_content():
    image = BytesIO(b"\x89PNG\r\n\x1a\n" + b"x" * MAX_LOCK_IMAGE_BYTES)

    assert _validated_lock_image(image) is None
