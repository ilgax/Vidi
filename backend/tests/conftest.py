import uuid
from datetime import datetime, timezone

import pytest

from app.models.device import Device


@pytest.fixture
def teacher_id():
    return uuid.uuid4()


@pytest.fixture
def student_id():
    return uuid.uuid4()


@pytest.fixture
def device_id():
    return uuid.uuid4()


def make_device(device_id, student_id, **kwargs):
    defaults = {
        "id": device_id,
        "student_id": student_id,
        "udid": str(device_id),
        "platform": "ios",
        "status": "active",
        "last_checkin": datetime.now(timezone.utc),
        "enrolled_at": datetime.now(timezone.utc),
        "grace_period_mins": 10,
        "name": None,
        "model": None,
        "os_version": None,
        "last_ip": None,
        "last_asn": None,
        "last_ip_type": None,
    }
    defaults.update(kwargs)
    return Device(**defaults)
