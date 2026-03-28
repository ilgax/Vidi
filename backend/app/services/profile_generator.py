"""Generate Apple .mobileconfig profiles for student device enrollment.

Current output: DNSSettings payload only.

The MDM enrollment payload requires an APNS push certificate and a per-device
identity certificate (PKCS#12).  Including a partial MDM payload causes iOS to
reject the entire profile, so it is omitted until NanoMDM is integrated.

The DNSSettings payload alone is sufficient for DNS monitoring: it routes all
system DNS through the MiHRu proxy at MDM priority level, which is higher than
any user-installed DNS profile and cannot be overridden without removing the
profile entirely.
"""

import plistlib
import uuid


def generate_profile(
    pre_device_id: uuid.UUID,
    doh_domain: str,
    student_email: str,
) -> bytes:
    """Return a signed-ready .mobileconfig plist as bytes.

    Args:
        pre_device_id: The UUID that will identify this device in DNS logs and
                       (later) as the device primary key after MDM enrollment.
        doh_domain:    Hostname of the DNS proxy, e.g. ``dns.xcyn.dev``.
                       The DoH URL is constructed as
                       ``https://{doh_domain}/dns-query``.
        student_email: Used only in the profile display name so teachers can
                       tell profiles apart on a shared screen.
    """
    profile_uuid = uuid.uuid4()
    dns_payload_uuid = uuid.uuid4()

    doh_url = f"https://{doh_domain}/dns-query"

    profile: dict = {
        "PayloadType": "Configuration",
        "PayloadVersion": 1,
        "PayloadIdentifier": f"{doh_domain}.mihru.profile.{profile_uuid}",
        "PayloadUUID": str(profile_uuid).upper(),
        "PayloadDisplayName": f"MiHRu — {student_email}",
        "PayloadDescription": (
            "MiHRu device monitoring. "
            "Removing this profile immediately alerts your teacher."
        ),
        "PayloadOrganization": "MiHRu",
        # Students can remove the profile — removal is detected, not prevented.
        "PayloadRemovalDisallowed": False,
        "PayloadContent": [
            {
                "PayloadType": "com.apple.dnsSettings.managed",
                "PayloadVersion": 1,
                "PayloadIdentifier": f"{doh_domain}.mihru.dns.{dns_payload_uuid}",
                "PayloadUUID": str(dns_payload_uuid).upper(),
                "PayloadDisplayName": "MiHRu DNS",
                "PayloadDescription": (
                    "Routes device DNS through the MiHRu monitoring server."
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
            }
            # TODO: add com.apple.mdm payload once APNS certificate and
            # NanoMDM server URL are available.  The payload requires:
            #   - Topic (APNS topic from push cert)
            #   - ServerURL / CheckInURL (NanoMDM endpoint)
            #   - IdentityCertificateUUID (per-device PKCS#12 in the profile)
            #   - CheckOutWhenRemoved: True
        ],
    }

    return plistlib.dumps(profile, fmt=plistlib.FMT_XML)
