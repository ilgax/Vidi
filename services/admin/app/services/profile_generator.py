"""Generate Apple .mobileconfig profiles for student device enrollment.

Each profile contains three payloads:

1. com.apple.dnsSettings.managed — routes all system DNS through Vidi's
   CoreDNS DoH server.

2. com.apple.security.pkcs12 — per-device RSA-2048 identity certificate.

3. com.apple.mdm — enrolls the device with NanoMDM.
"""

import plistlib
import uuid

from app.config import settings
from app.services.cert_service import p12_password_for

# ── Localization ─────────────────────────────────────────────────────────────

STRINGS = {
    "en": {
        "mdm_display_name": "Device Management",
        "mdm_description": "Enrolls the device for remote monitoring.",
        "profile_display_name": "Sayaç Kaç Net — {name}",
        "profile_description": (
            "Student device monitoring service. "
            "Removing this profile immediately alerts your teacher."
        ),
        "dns_display_name": "Monitoring DNS",
        "dns_description": "Routes device DNS through the monitoring server.",
        "identity_display_name": "Device Identity",
        "identity_description": "Identity certificate for monitoring authentication.",
    },
    "tr": {
        "mdm_display_name": "Cihaz Yönetimi",
        "mdm_description": "Cihazı uzaktan izleme için kaydeder.",
        "profile_display_name": "Sayaç Kaç Net — {name}",
        "profile_description": (
            "Öğrenci cihazı izleme servisi. "
            "Bu profilin kaldırılması eğitmeninize anında bildirim gönderir."
        ),
        "dns_display_name": "İzleme DNS",
        "dns_description": "Cihaz DNS trafiğini izleme sunucusu üzerinden yönlendirir.",
        "identity_display_name": "Cihaz Kimliği",
        "identity_description": "İzleme kimlik doğrulaması için sertifika.",
    },
}


def generate_profile(
    pre_device_id: uuid.UUID,
    doh_domain: str,
    student_name: str,
    mdm_server_url: str,
    identity_p12: bytes,
    lang: str = "en",
) -> bytes:
    """Return a .mobileconfig plist as bytes."""
    profile_uuid = uuid.uuid4()
    dns_payload_uuid = uuid.uuid4()
    p12_payload_uuid = uuid.uuid4()
    mdm_payload_uuid = uuid.uuid4()

    doh_url = f"https://{doh_domain}/dns-query"
    mdm_url = f"{mdm_server_url}/mdm"

    # Fallback to English if language not supported
    s = STRINGS.get(lang, STRINGS["en"])

    # Password derived from pre_device_id — reproducible, no storage needed.
    p12_password = p12_password_for(pre_device_id).decode()

    mdm_payload: dict = {
        "PayloadType": "com.apple.mdm",
        "PayloadVersion": 1,
        "PayloadIdentifier": f"{doh_domain}.vidi.mdm.{mdm_payload_uuid}",
        "PayloadUUID": str(mdm_payload_uuid).upper(),
        "PayloadDisplayName": s["mdm_display_name"],
        "PayloadDescription": s["mdm_description"],
        "ServerURL": mdm_url,
        "CheckInURL": mdm_url,
        "IdentityCertificateUUID": str(p12_payload_uuid).upper(),
        "SignMessage": True,
        "CheckOutWhenRemoved": True,
        "AccessRights": 8191,
    }

    if settings.MDM_PUSH_TOPIC:
        mdm_payload["Topic"] = settings.MDM_PUSH_TOPIC

    profile: dict = {
        "PayloadType": "Configuration",
        "PayloadVersion": 1,
        "PayloadIdentifier": f"{doh_domain}.vidi.profile.{profile_uuid}",
        "PayloadUUID": str(profile_uuid).upper(),
        "PayloadDisplayName": s["profile_display_name"].format(name=student_name),
        "PayloadDescription": s["profile_description"],
        "PayloadOrganization": "Vidi",
        "PayloadRemovalDisallowed": False,
        "PayloadContent": [
            # ── 1. DNS over HTTPS ─────────────────────────────────────────────
            {
                "PayloadType": "com.apple.dnsSettings.managed",
                "PayloadVersion": 1,
                "PayloadIdentifier": f"{doh_domain}.vidi.dns.{dns_payload_uuid}",
                "PayloadUUID": str(dns_payload_uuid).upper(),
                "PayloadDisplayName": s["dns_display_name"],
                "PayloadDescription": s["dns_description"],
                "DNSSettings": {
                    "DNSProtocol": "HTTPS",
                    "ServerURL": doh_url,
                    "ServerName": doh_domain,
                    "HTTPExtraHeaders": {
                        "X-Device-ID": str(pre_device_id),
                    },
                },
            },
            # ── 2. Device identity certificate (PKCS#12) ─────────────────────
            {
                "PayloadType": "com.apple.security.pkcs12",
                "PayloadVersion": 1,
                "PayloadIdentifier": f"{doh_domain}.vidi.identity.{p12_payload_uuid}",
                "PayloadUUID": str(p12_payload_uuid).upper(),
                "PayloadDisplayName": s["identity_display_name"],
                "PayloadDescription": s["identity_description"],
                "PayloadContent": identity_p12,
                "Password": p12_password,
            },
            # ── 3. MDM enrollment ─────────────────────────────────────────────
            mdm_payload,
        ],
    }

    return plistlib.dumps(profile, fmt=plistlib.FMT_XML)
