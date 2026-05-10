"""
Vidi CA and per-device identity certificate service.

Each enrolled device receives a unique RSA-2048 certificate signed by the
Vidi CA.  The certificate is embedded as a PKCS#12 bundle inside the
.mobileconfig profile, and iOS presents it during every MDM checkin via
mutual TLS — this is what "device authority" means.

The certificate CN is set to str(pre_device_id).  NanoMDM stores the
full identity cert PEM in its `nano_devices` table when the device first
authenticates.  Vidi's webhook handler reads that PEM, extracts the CN,
and resolves it back to the enrollment token / student.
"""

import base64
import datetime
import uuid
from functools import lru_cache

from cryptography import x509
from cryptography.hazmat.primitives import hashes, serialization
from cryptography.hazmat.primitives.asymmetric import rsa
from cryptography.hazmat.primitives.serialization import pkcs12
from cryptography.x509.oid import NameOID

from app.config import settings
import logging
import os

logger = logging.getLogger(__name__)

@lru_cache(maxsize=1)
def _load_ca() -> tuple[x509.Certificate, rsa.RSAPrivateKey]:
    """Load and cache the Vidi CA cert and key.
    
    Order of preference:
    1. Raw PEM files from settings.CA_CERT_PATH / CA_KEY_PATH (if they exist)
    2. Base64-encoded PEM strings from settings.CA_CERT_PEM / CA_KEY_PEM
    """
    cert_bytes: bytes | None = None
    key_bytes: bytes | None = None

    # 1. Try file paths first
    for path in [settings.CA_CERT_PATH, "vidi_ca.crt", "/app/vidi_ca.crt"]:
        logger.info("Checking CA cert path: %s", path)
        if path and os.path.exists(path):
            logger.info("Found CA cert at: %s", path)
            with open(path, "rb") as f:
                cert_bytes = f.read()
            break
    
    for path in [settings.CA_KEY_PATH, "vidi_ca.key", "/app/vidi_ca.key"]:
        if path and os.path.exists(path):
            with open(path, "rb") as f:
                key_bytes = f.read()
            break

    # 2. Fallback to base64 strings
    if not cert_bytes and settings.CA_CERT_PEM:
        try:
            cert_bytes = base64.b64decode(settings.CA_CERT_PEM)
        except Exception:
            cert_bytes = settings.CA_CERT_PEM.encode()

    if not key_bytes and settings.CA_KEY_PEM:
        try:
            key_bytes = base64.b64decode(settings.CA_KEY_PEM)
        except Exception:
            key_bytes = settings.CA_KEY_PEM.encode()

    if not cert_bytes or not key_bytes:
        raise RuntimeError(
            "Vidi CA certificates not found. Set CA_CERT_PATH/CA_KEY_PATH to "
            "PEM file paths OR provide CA_CERT_PEM/CA_KEY_PEM as base64 strings."
        )

    # Load into cryptography objects
    try:
        ca_cert = x509.load_pem_x509_certificate(cert_bytes) # type: ignore
    except Exception as exc:
        raise RuntimeError(f"Failed to load CA certificate: {exc}") from exc

    try:
        ca_key = serialization.load_pem_private_key(
            key_bytes, # type: ignore
            password=None,
        )
    except Exception as exc:
        raise RuntimeError(f"Failed to load CA private key: {exc}") from exc

    if not isinstance(ca_key, rsa.RSAPrivateKey):
        raise RuntimeError("CA key is not an RSA private key")

    return ca_cert, ca_key


def generate_device_p12(pre_device_id: uuid.UUID) -> bytes:
    """Generate a per-device identity cert and return it as PKCS#12 DER bytes.

    The cert is:
    - Signed by the Vidi CA
    - RSA-2048 key
    - Valid for 10 years
    - CN = str(pre_device_id)  (e.g. "550e8400-e29b-41d4-a716-446655440000")
    - Encrypted with a password derived from pre_device_id so the PKCS#12
      password can be reproduced without storing it separately.

    The derived password is placed into the com.apple.security.pkcs12
    profile payload's Password field by the profile generator.
    """
    ca_cert, ca_key = _load_ca()

    device_key = rsa.generate_private_key(public_exponent=65537, key_size=2048)

    now = datetime.datetime.now(datetime.timezone.utc)
    subject = x509.Name([
        x509.NameAttribute(NameOID.COMMON_NAME, str(pre_device_id)),
        x509.NameAttribute(NameOID.ORGANIZATION_NAME, "Vidi"),
    ])

    cert = (
        x509.CertificateBuilder()
        .subject_name(subject)
        .issuer_name(ca_cert.subject)
        .public_key(device_key.public_key())
        .serial_number(x509.random_serial_number())
        .not_valid_before(now)
        .not_valid_after(now + datetime.timedelta(days=3650))
        .add_extension(
            x509.BasicConstraints(ca=False, path_length=None),
            critical=True,
        )
        .add_extension(
            x509.KeyUsage(
                digital_signature=True,
                key_encipherment=True,
                content_commitment=False,
                data_encipherment=False,
                key_agreement=False,
                key_cert_sign=False,
                crl_sign=False,
                encipher_only=False,
                decipher_only=False,
            ),
            critical=True,
        )
        .sign(ca_key, hashes.SHA256())
    )

    # Derive password from pre_device_id — reproducible, no extra storage needed.
    p12_password = p12_password_for(pre_device_id)

    p12_bytes = pkcs12.serialize_key_and_certificates(
        name=str(pre_device_id).encode(),
        key=device_key,
        cert=cert,
        cas=None,
        encryption_algorithm=serialization.BestAvailableEncryption(p12_password),
    )

    return p12_bytes


def p12_password_for(pre_device_id: uuid.UUID) -> bytes:
    """Return the PKCS#12 password for a given pre_device_id.

    Derived as the UUID string with hyphens removed.  The profile generator
    embeds this as the Password field in the com.apple.security.pkcs12 payload.
    """
    return str(pre_device_id).replace("-", "").encode()


def extract_cn_from_pem(cert_pem: str) -> str:
    """Parse a PEM certificate and return its Common Name.

    Used by the NanoMDM webhook handler to resolve UDID → pre_device_id
    by reading nano_devices.identity_cert from the shared PostgreSQL.
    """
    cert = x509.load_pem_x509_certificate(cert_pem.encode())
    attrs = cert.subject.get_attributes_for_oid(NameOID.COMMON_NAME)
    if not attrs:
        raise ValueError("Certificate has no CN attribute")
    val = attrs[0].value
    return val if isinstance(val, str) else val.decode("utf-8")
