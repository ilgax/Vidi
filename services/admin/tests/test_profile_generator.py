"""
Unit tests for profile_generator.py — .mobileconfig profile generation.
"""

import plistlib
import uuid

from app.services.profile_generator import generate_profile


class TestGenerateProfile:
    """Verify the generated plist has correct structure and content."""

    def test_returns_valid_plist(self):
        pre_id = uuid.uuid4()
        profile_bytes = generate_profile(
            pre_device_id=pre_id,
            doh_domain="dns.example.com",
            student_name="John Doe",
            mdm_server_url="https://mdm.example.com",
            identity_p12=b"fake-p12-data",
        )
        profile = plistlib.loads(profile_bytes)

        assert profile["PayloadDisplayName"] == "Sayaç Kaç Net — John Doe"
        assert profile["PayloadOrganization"] == "Vidi"
        assert profile["PayloadType"] == "Configuration"

    def test_has_three_payloads(self):
        pre_id = uuid.uuid4()
        profile_bytes = generate_profile(
            pre_device_id=pre_id,
            doh_domain="dns.example.com",
            student_name="Student",
            mdm_server_url="https://mdm.example.com",
            identity_p12=b"fake-p12",
        )
        profile = plistlib.loads(profile_bytes)
        content = profile["PayloadContent"]
        assert len(content) == 3

    def test_dns_payload_has_device_id_header(self):
        pre_id = uuid.uuid4()
        profile_bytes = generate_profile(
            pre_device_id=pre_id,
            doh_domain="dns.example.com",
            student_name="Student",
            mdm_server_url="https://mdm.example.com",
            identity_p12=b"fake-p12",
        )
        profile = plistlib.loads(profile_bytes)
        dns_payload = profile["PayloadContent"][0]
        assert dns_payload["PayloadType"] == "com.apple.dnsSettings.managed"
        assert dns_payload["DNSSettings"]["DNSProtocol"] == "HTTPS"
        assert dns_payload["DNSSettings"]["ServerURL"] == "https://dns.example.com/dns-query"
        assert dns_payload["DNSSettings"]["HTTPExtraHeaders"]["X-Device-ID"] == str(pre_id)

    def test_mdm_payload_has_checkout(self):
        pre_id = uuid.uuid4()
        profile_bytes = generate_profile(
            pre_device_id=pre_id,
            doh_domain="dns.example.com",
            student_name="Student",
            mdm_server_url="https://mdm.example.com",
            identity_p12=b"fake-p12",
        )
        profile = plistlib.loads(profile_bytes)
        mdm_payload = profile["PayloadContent"][2]
        assert mdm_payload["PayloadType"] == "com.apple.mdm"
        assert mdm_payload["CheckOutWhenRemoved"] is True
        assert mdm_payload["SignMessage"] is True
        assert mdm_payload["ServerURL"] == "https://mdm.example.com/mdm"
        assert mdm_payload["CheckInURL"] == "https://mdm.example.com/mdm"

    def test_identity_payload_contains_p12_data(self):
        pre_id = uuid.uuid4()
        p12_data = b"fake-p12-bytes"
        profile_bytes = generate_profile(
            pre_device_id=pre_id,
            doh_domain="dns.example.com",
            student_name="Student",
            mdm_server_url="https://mdm.example.com",
            identity_p12=p12_data,
        )
        profile = plistlib.loads(profile_bytes)
        identity_payload = profile["PayloadContent"][1]
        assert identity_payload["PayloadType"] == "com.apple.security.pkcs12"
        assert identity_payload["PayloadContent"] == p12_data

    def test_profile_removal_not_disallowed(self):
        pre_id = uuid.uuid4()
        profile_bytes = generate_profile(
            pre_device_id=pre_id,
            doh_domain="dns.example.com",
            student_name="Student",
            mdm_server_url="https://mdm.example.com",
            identity_p12=b"fake-p12",
        )
        profile = plistlib.loads(profile_bytes)
        assert profile["PayloadRemovalDisallowed"] is False
