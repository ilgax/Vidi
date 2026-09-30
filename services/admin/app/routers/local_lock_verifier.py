"""Public verification material derived from the existing registered COSE key."""

import base64

from cryptography.hazmat.primitives import serialization
from cryptography.hazmat.primitives.asymmetric import ec, rsa
from fastapi import HTTPException
from webauthn.helpers.decode_credential_public_key import (
    DecodedEC2PublicKey,
    DecodedRSAPublicKey,
    decode_credential_public_key,
)
from webauthn.helpers.exceptions import WebAuthnException

from app.models.passkey_credential import PasskeyCredential


def b64(value: bytes) -> str:
    return base64.urlsafe_b64encode(value).decode().rstrip("=")


def public_verifier(credential: PasskeyCredential) -> dict:
    try:
        key = decode_credential_public_key(credential.public_key)
        public: ec.EllipticCurvePublicKey | rsa.RSAPublicKey
        if isinstance(key, DecodedEC2PublicKey) and key.alg == -7 and key.crv == 1:
            if len(key.x) != 32 or len(key.y) != 32:
                raise ValueError("Invalid P256 coordinates")
            public = ec.EllipticCurvePublicNumbers(
                int.from_bytes(key.x), int.from_bytes(key.y), ec.SECP256R1()
            ).public_key()
        elif isinstance(key, DecodedRSAPublicKey) and key.alg == -257:
            public = rsa.RSAPublicNumbers(
                int.from_bytes(key.e), int.from_bytes(key.n)
            ).public_key()
            if public.key_size < 2048:
                raise ValueError("Weak RSA key")
        else:
            raise ValueError("Unsupported local verification algorithm")
        spki = public.public_bytes(
            serialization.Encoding.DER, serialization.PublicFormat.SubjectPublicKeyInfo
        )
    except (ValueError, TypeError, KeyError, IndexError, WebAuthnException) as exc:
        raise HTTPException(
            422, "Credential is not supported for local verification"
        ) from exc
    return {
        "credential_reference": str(credential.id),
        "credential_id": b64(credential.credential_id),
        "public_key_spki": b64(spki),
        "algorithm": int(key.alg),
        "user_handle": b64(str(credential.user_id).encode()),
        "backup_eligible": {"single_device": False, "multi_device": True}.get(
            credential.device_type or ""
        ),
    }
