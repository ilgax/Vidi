# Import all models here so that Alembic's autogenerate can discover them
# when it inspects Base.metadata. The order matches the FK dependency chain.
from app.models.user import User
from app.models.device import Device
from app.models.enrollment_token import EnrollmentToken
from app.models.dns_log import DnsLog
from app.models.alert import Alert
from app.models.block_rule import BlockRule
from app.models.schedule import Schedule
from app.models.passkey_credential import PasskeyCredential
from app.models.system_setting import SystemSetting
from app.models.audit_event import AuditEvent
from app.models.passkey_challenge import PasskeyChallenge

__all__ = [
    "User",
    "Device",
    "EnrollmentToken",
    "DnsLog",
    "Alert",
    "BlockRule",
    "Schedule",
    "PasskeyCredential",
    "SystemSetting",
    "AuditEvent",
    "PasskeyChallenge",
]
