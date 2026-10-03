# Import all models here so that Alembic's autogenerate can discover them
# when it inspects Base.metadata. The order matches the FK dependency chain.
from app.models.alert import Alert
from app.models.app_block import AppBlockAttempt, AppBlockRule
from app.models.audit_event import AuditEvent
from app.models.block_rule import BlockRule
from app.models.browsing_activity import BrowsingActivity
from app.models.category_policy import CategoryPolicy
from app.models.device import Device
from app.models.dns_log import DnsLog
from app.models.enrollment_token import EnrollmentToken
from app.models.ios_app_remediation import (
    IOSAppRemediation,
    IOSAppRemediationCommand,
    IOSAppRemediationDevice,
)
from app.models.ios_compliance import (
    IOSComplianceApp,
    IOSComplianceEnrollment,
    IOSComplianceScan,
)
from app.models.ios_profile_integrity import (
    IOSBootstrapProfileExpectation,
    IOSProfileIntegrity,
    IOSProfileRepairDevice,
)
from app.models.ios_relay import (
    IOSRelayDevice,
    IOSRelayIdentity,
    RelayActivity,
    RelayActivityReceipt,
)
from app.models.mdm import (
    MdmCommand,
    MdmInstalledApp,
    MdmInventory,
    MdmProfile,
    RepairJob,
    RepairToken,
)
from app.models.media_activity import (
    MediaActivity,
    MediaActivityAsset,
    MediaActivityInterval,
    MediaCategoryCache,
)
from app.models.passkey_challenge import PasskeyChallenge
from app.models.passkey_credential import PasskeyCredential
from app.models.schedule import Schedule
from app.models.screen_time import ScreenTimeEntry, ScreenTimeRequest
from app.models.student_group import StudentGroup, StudentGroupMember
from app.models.student_transfer import StudentTransfer
from app.models.system_setting import SystemSetting
from app.models.teacher_branding import TeacherBranding
from app.models.user import User
from app.models.user_fcm_token import UserFcmToken

__all__ = [
    "Alert",
    "AppBlockAttempt",
    "AppBlockRule",
    "AuditEvent",
    "BlockRule",
    "BrowsingActivity",
    "CategoryPolicy",
    "Device",
    "DnsLog",
    "EnrollmentToken",
    "IOSAppRemediation",
    "IOSAppRemediationCommand",
    "IOSAppRemediationDevice",
    "IOSBootstrapProfileExpectation",
    "IOSComplianceApp",
    "IOSComplianceEnrollment",
    "IOSComplianceScan",
    "IOSProfileIntegrity",
    "IOSProfileRepairDevice",
    "IOSRelayDevice",
    "IOSRelayIdentity",
    "MdmCommand",
    "MdmInstalledApp",
    "MdmInventory",
    "MdmProfile",
    "MediaActivity",
    "MediaActivityAsset",
    "MediaActivityInterval",
    "MediaCategoryCache",
    "PasskeyChallenge",
    "PasskeyCredential",
    "RelayActivity",
    "RelayActivityReceipt",
    "RepairJob",
    "RepairToken",
    "Schedule",
    "ScreenTimeEntry",
    "ScreenTimeRequest",
    "StudentGroup",
    "StudentGroupMember",
    "StudentTransfer",
    "SystemSetting",
    "TeacherBranding",
    "User",
    "UserFcmToken",
]
