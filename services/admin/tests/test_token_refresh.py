"""Regression tests for token refresh — guards against the auth bypass where
maybe_refresh_token minted a valid JWT from *unsigned* claims."""

from datetime import datetime, timedelta, timezone

from jose import jwt

from app.config import settings
from app.core.security import create_access_token, maybe_refresh_token


class TestMaybeRefreshToken:
    def test_refreshes_valid_token_near_expiry(self):
        sub = "user-abc"
        token = create_access_token(
            subject=sub,
            expires_delta=timedelta(minutes=5),
            auth_version=3,
        )
        refreshed = maybe_refresh_token(token, expected_auth_version=3)
        assert refreshed is not None
        payload = jwt.decode(
            refreshed, settings.SECRET_KEY, algorithms=[settings.ALGORITHM]
        )
        assert payload["sub"] == sub
        assert payload["ver"] == 3

    def test_rejects_stale_auth_version(self):
        token = create_access_token(
            subject="user-abc",
            expires_delta=timedelta(minutes=5),
            auth_version=2,
        )
        assert maybe_refresh_token(token, expected_auth_version=3) is None

    def test_no_refresh_when_far_from_expiry(self):
        sub = "user-abc"
        token = create_access_token(subject=sub, expires_delta=timedelta(hours=2))
        assert maybe_refresh_token(token, expected_auth_version=0) is None

    def test_rejects_unsigned_token(self):
        # The old bug: get_unverified_claims accepted this, then minted a valid
        # JWT from the forged sub. Now verify_token (signature-checked) is used,
        # so an unsigned/foreign-signed token must be rejected.
        forged = jwt.encode(
            {
                "sub": "attacker-target-uuid",
                "exp": datetime.now(timezone.utc) + timedelta(minutes=1),
            },
            "wrong-secret",
            algorithm=settings.ALGORITHM,
        )
        assert maybe_refresh_token(forged, expected_auth_version=0) is None

    def test_rejects_garbage_input(self):
        assert maybe_refresh_token("not-a-jwt", expected_auth_version=0) is None
        assert maybe_refresh_token("", expected_auth_version=0) is None
