import base64
import hashlib
import logging
from datetime import UTC, datetime, timedelta

import bcrypt
from jose import JWTError, jwt

from app.config import settings

logger = logging.getLogger(__name__)
_BCRYPT_SHA256_PREFIX = "bcrypt-sha256$"
_MIN_SESSION_LIFETIME = timedelta(days=7)
_SESSION_REFRESH_WINDOW = timedelta(days=1)


def _prehash_password(plain: str) -> bytes:
    digest = hashlib.sha256(plain.encode("utf-8")).digest()
    return base64.b64encode(digest)


def hash_password(plain: str) -> str:
    hashed = bcrypt.hashpw(_prehash_password(plain), bcrypt.gensalt()).decode()
    return _BCRYPT_SHA256_PREFIX + hashed


def verify_password(plain: str, hashed: str) -> bool:
    if hashed.startswith(_BCRYPT_SHA256_PREFIX):
        encoded_hash = hashed.removeprefix(_BCRYPT_SHA256_PREFIX).encode()
        return bcrypt.checkpw(_prehash_password(plain), encoded_hash)

    encoded = plain.encode("utf-8")
    if len(encoded) > 72:
        return False
    return bcrypt.checkpw(encoded, hashed.encode())


def create_access_token(
    subject: str,
    expires_delta: timedelta | None = None,
    auth_version: int = 0,
) -> str:
    if expires_delta is None:
        configured_lifetime = timedelta(minutes=settings.ACCESS_TOKEN_EXPIRE_MINUTES)
        expires_delta = max(configured_lifetime, _MIN_SESSION_LIFETIME)
    expire = datetime.now(UTC) + expires_delta
    payload = {"sub": subject, "exp": expire, "ver": auth_version}
    return jwt.encode(payload, settings.SECRET_KEY, algorithm=settings.ALGORITHM)


def decode_access_token(token: str) -> str:
    payload = jwt.decode(token, settings.SECRET_KEY, algorithms=[settings.ALGORITHM])
    sub: str | None = payload.get("sub")
    if sub is None:
        raise JWTError("Token missing subject claim")
    return sub


def verify_token(token: str) -> dict | None:
    """Decode a JWT and return the payload dict, or None if invalid/expired."""
    try:
        payload: dict = jwt.decode(
            token, settings.SECRET_KEY, algorithms=[settings.ALGORITHM]
        )
        if payload.get("sub") is None:
            return None
        return payload
    except JWTError:
        return None


def maybe_refresh_token(token: str, expected_auth_version: int) -> str | None:
    """Return a fresh JWT if the current one expires within 1 day, else None."""
    payload = verify_token(token)
    if payload is None:
        return None
    if payload.get("ver") != expected_auth_version:
        return None
    exp = payload.get("exp")
    if exp is None:
        return None
    remaining = datetime.fromtimestamp(exp, tz=UTC) - datetime.now(UTC)
    if remaining < _SESSION_REFRESH_WINDOW:
        sub = payload.get("sub")
        if sub:
            return create_access_token(
                subject=sub,
                auth_version=expected_auth_version,
            )
    return None
