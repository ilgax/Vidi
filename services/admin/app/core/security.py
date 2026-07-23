import logging
from datetime import datetime, timedelta, timezone

import bcrypt
from jose import JWTError, jwt

from app.config import settings

logger = logging.getLogger(__name__)


def hash_password(plain: str) -> str:
    return bcrypt.hashpw(plain.encode(), bcrypt.gensalt()).decode()


def verify_password(plain: str, hashed: str) -> bool:
    return bcrypt.checkpw(plain.encode(), hashed.encode())


def create_access_token(
    subject: str,
    expires_delta: timedelta | None = None,
    auth_version: int = 0,
) -> str:
    expire = datetime.now(timezone.utc) + (
        expires_delta or timedelta(minutes=settings.ACCESS_TOKEN_EXPIRE_MINUTES)
    )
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
    """Return a fresh JWT if the current one expires within 1 hour, else None."""
    payload = verify_token(token)
    if payload is None:
        return None
    if payload.get("ver") != expected_auth_version:
        return None
    exp = payload.get("exp")
    if exp is None:
        return None
    remaining = datetime.fromtimestamp(exp, tz=timezone.utc) - datetime.now(
        timezone.utc
    )
    if remaining < timedelta(hours=1):
        sub = payload.get("sub")
        if sub:
            return create_access_token(
                subject=sub,
                auth_version=expected_auth_version,
            )
    return None
