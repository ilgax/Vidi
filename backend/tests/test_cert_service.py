"""
Unit tests for cert_service.py — CA loading and certificate operations.
"""

import base64
import uuid
from datetime import datetime, timezone
from unittest.mock import patch, MagicMock

import pytest
from cryptography import x509
from cryptography.hazmat.primitives import hashes, serialization
from cryptography.hazmat.primitives.asymmetric import rsa
from cryptography.x509.oid import NameOID

from app.services.cert_service import (
    extract_cn_from_pem,
    generate_device_p12,
    p12_password_for,
    _load_ca,
)


class TestP12Password:
    def test_returns_bytes(self):
        pre_id = uuid.uuid4()
        password = p12_password_for(pre_id)
        assert isinstance(password, bytes)

    def test_no_hyphens(self):
        pre_id = uuid.UUID("550e8400-e29b-41d4-a716-446655440000")
        password = p12_password_for(pre_id)
        assert password == b"550e8400e29b41d4a716446655440000"

    def test_deterministic(self):
        pre_id = uuid.uuid4()
        assert p12_password_for(pre_id) == p12_password_for(pre_id)


class TestExtractCnFromPem:
    def test_extracts_cn(self):
        key = rsa.generate_private_key(public_exponent=65537, key_size=2048)
        subject = x509.Name([
            x509.NameAttribute(NameOID.COMMON_NAME, "test-device-id"),
            x509.NameAttribute(NameOID.ORGANIZATION_NAME, "Vidi"),
        ])
        cert = (
            x509.CertificateBuilder()
            .subject_name(subject)
            .issuer_name(subject)
            .public_key(key.public_key())
            .serial_number(x509.random_serial_number())
            .not_valid_before(datetime(2025, 1, 1, tzinfo=timezone.utc))
            .not_valid_after(datetime(2035, 1, 1, tzinfo=timezone.utc))
            .sign(key, hashes.SHA256())
        )
        cert_pem = cert.public_bytes(serialization.Encoding.PEM).decode()
        cn = extract_cn_from_pem(cert_pem)
        assert cn == "test-device-id"

    def test_no_cn_raises(self):
        key = rsa.generate_private_key(public_exponent=65537, key_size=2048)
        subject = x509.Name([
            x509.NameAttribute(NameOID.ORGANIZATION_NAME, "Vidi"),
        ])
        cert = (
            x509.CertificateBuilder()
            .subject_name(subject)
            .issuer_name(subject)
            .public_key(key.public_key())
            .serial_number(x509.random_serial_number())
            .not_valid_before(datetime(2025, 1, 1, tzinfo=timezone.utc))
            .not_valid_after(datetime(2035, 1, 1, tzinfo=timezone.utc))
            .sign(key, hashes.SHA256())
        )
        cert_pem = cert.public_bytes(serialization.Encoding.PEM).decode()
        with pytest.raises(ValueError, match="no CN"):
            extract_cn_from_pem(cert_pem)
