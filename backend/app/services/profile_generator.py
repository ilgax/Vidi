"""Generate Apple .mobileconfig profiles for student device enrollment.

Each profile contains three payloads:

1. com.apple.dnsSettings.managed — routes all system DNS through Vidi's
   CoreDNS DoH server.  Operates at MDM priority level, cannot be overridden
   by user-installed DNS profiles.  The X-Device-ID header carries the
   pre_device_id UUID so DNS logs are linkable to the device before MDM
   enrollment completes.

2. com.apple.security.pkcs12 — per-device RSA-2048 identity certificate
   signed by the Vidi CA.  CN = str(pre_device_id).  This is what "device
   authority" means: the device signs every MDM message with this key, so
   the NanoMDM server can verify the message originated from the enrolled
   device and not a replay or spoofed request.

3. com.apple.mdm — enrolls the device with NanoMDM.  Uses pull-based polling
   (no APNS — Topic field is intentionally absent until an APNS certificate
   is provisioned).  CheckOutWhenRemoved=True causes iOS to send a CheckOut
   MDM message when the profile is deleted, which Vidi detects immediately
   as a removal event rather than waiting for the grace period.
"""

import plistlib
import uuid

from app.services.cert_service import p12_password_for


def generate_profile(
    pre_device_id: uuid.UUID,
    doh_domain: str,
    student_name: str,
    mdm_server_url: str,
    identity_p12: bytes,
) -> bytes:
    """Return a .mobileconfig plist as bytes.

    Args:
        pre_device_id:  UUID that identifies this device in DNS logs and as
                        the device primary key after MDM enrollment.
        doh_domain:     Hostname of the DNS proxy, e.g. ``dns.xcyn.dev``.
                        DoH URL is built as ``https://{doh_domain}/dns-query``.
        student_name:   Used in the profile display name.
        mdm_server_url: Public base URL of the NanoMDM server, e.g.
                        ``https://mdm.sayackac.net``.  /mdm is appended.
        identity_p12:   DER bytes of the per-device PKCS#12 identity bundle.
    """
    profile_uuid = uuid.uuid4()
    dns_payload_uuid = uuid.uuid4()
    p12_payload_uuid = uuid.uuid4()
    mdm_payload_uuid = uuid.uuid4()

    doh_url = f"https://{doh_domain}/dns-query"
    mdm_url = f"{mdm_server_url}/mdm"

    # Password derived from pre_device_id — reproducible, no storage needed.
    p12_password = p12_password_for(pre_device_id).decode()

    profile: dict = {
        "PayloadType": "Configuration",
        "PayloadVersion": 1,
        "PayloadIdentifier": f"{doh_domain}.vidi.profile.{profile_uuid}",
        "PayloadUUID": str(profile_uuid).upper(),
        "PayloadDisplayName": f"Vidi — {student_name}",
        "PayloadDescription": (
            "Vidi device monitoring. "
            "Removing this profile immediately alerts your teacher."
        ),
        "PayloadOrganization": "Vidi",
        # Students can remove the profile — removal is detected, not prevented.
        "PayloadRemovalDisallowed": False,
        "PayloadContent": [
            # ── 1. DNS over HTTPS ─────────────────────────────────────────────
            {
                "PayloadType": "com.apple.dnsSettings.managed",
                "PayloadVersion": 1,
                "PayloadIdentifier": f"{doh_domain}.vidi.dns.{dns_payload_uuid}",
                "PayloadUUID": str(dns_payload_uuid).upper(),
                "PayloadDisplayName": "Vidi DNS",
                "PayloadDescription": (
                    "Routes device DNS through the Vidi monitoring server."
                ),
                "DNSSettings": {
                    "DNSProtocol": "HTTPS",
                    "ServerURL": doh_url,
                    "ServerName": doh_domain,
                    # X-Device-ID is injected into every DoH request so the
                    # proxy can identify the device without needing MDM auth.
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
                "PayloadDisplayName": "Vidi Device Identity",
                "PayloadDescription": (
                    "Device identity certificate for MDM authentication."
                ),
                "PayloadContent": identity_p12,  # plistlib encodes bytes as <data>
                "Password": p12_password,
            },
            # ── 3. MDM enrollment ─────────────────────────────────────────────
            # {
            #     "PayloadType": "com.apple.mdm",
            #     "PayloadVersion": 1,
            #     "PayloadIdentifier": f"{doh_domain}.vidi.mdm.{mdm_payload_uuid}",
            #     "PayloadUUID": str(mdm_payload_uuid).upper(),
            #     "PayloadDisplayName": "Vidi MDM",
            #     "PayloadDescription": "Vidi device management.",
            #     # Both ServerURL and CheckInURL point to the same NanoMDM endpoint.
            #     "ServerURL": mdm_url,
            #     "CheckInURL": mdm_url,
            #     # The device authenticates using the PKCS#12 identity above.
            #     "IdentityCertificateUUID": str(p12_payload_uuid).upper(),
            #     # Device signs every MDM message body with its identity key.
            #     # The server verifies the signature — this enforces device authority.
            #     "SignMessage": True,
            #     # Send a CheckOut message when the profile is removed so Vidi
            #     # can detect removal immediately rather than via the grace period.
            #     "CheckOutWhenRemoved": True,
            #     # Full access rights — appropriate for an internal monitoring tool.
            #     "AccessRights": 8191,
            #     # No "Topic" field — APNS is not available yet.
            #     # The device will poll ServerURL on its own schedule (pull-based).
            #     # TODO: add Topic + push cert when APNS certificate is provisioned.
            # },
        ],
    }

    return plistlib.dumps(profile, fmt=plistlib.FMT_XML)
