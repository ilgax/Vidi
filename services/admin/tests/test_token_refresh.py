"""Regression tests for token refresh — guards against the auth bypass where
maybe_refresh_token minted a valid JWT from *unsigned* claims."""

from datetime import UTC, datetime, timedelta

import pytest
from jose import jwt

from app.config import settings
from app.core.security import create_access_token, maybe_refresh_token, verify_token


class TestMaybeRefreshToken:
    @pytest.mark.parametrize("minutes", [10080, 20160, 43200])
    def test_configured_session_duration_is_used_for_issuance_and_refresh(
        self, monkeypatch, minutes
    ):
        monkeypatch.setattr(settings, "ACCESS_TOKEN_EXPIRE_MINUTES", minutes)
        issued_at = datetime.now(UTC)
        expiring = create_access_token(
            subject="user-abc", expires_delta=timedelta(minutes=5), auth_version=3
        )
        tokens = (
            create_access_token(subject="user-abc", auth_version=3),
            maybe_refresh_token(expiring, expected_auth_version=3),
        )
        for token in tokens:
            payload = jwt.decode(
                token, settings.SECRET_KEY, algorithms=[settings.ALGORITHM]
            )
            lifetime = datetime.fromtimestamp(payload["exp"], tz=UTC) - issued_at
            assert timedelta(minutes=minutes) - timedelta(seconds=1) <= lifetime
            assert lifetime <= timedelta(minutes=minutes) + timedelta(seconds=1)
            assert payload["ver"] == 3

    def test_default_session_lasts_at_least_seven_days_with_legacy_short_setting(
        self, monkeypatch
    ):
        monkeypatch.setattr(settings, "ACCESS_TOKEN_EXPIRE_MINUTES", 120)
        issued_at = datetime.now(UTC)
        token = create_access_token(subject="user-abc", auth_version=3)
        payload = jwt.decode(
            token, settings.SECRET_KEY, algorithms=[settings.ALGORITHM]
        )
        expires_at = datetime.fromtimestamp(payload["exp"], tz=UTC)
        assert expires_at >= issued_at + timedelta(days=7) - timedelta(seconds=1)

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
        token = create_access_token(subject=sub, expires_delta=timedelta(days=2))
        assert maybe_refresh_token(token, expected_auth_version=0) is None

    def test_rejects_unsigned_token(self):
        # The old bug: get_unverified_claims accepted this, then minted a valid
        # JWT from the forged sub. Now verify_token (signature-checked) is used,
        # so an unsigned/foreign-signed token must be rejected.
        forged = jwt.encode(
            {
                "sub": "attacker-target-uuid",
                "exp": datetime.now(UTC) + timedelta(minutes=1),
            },
            "wrong-secret",
            algorithm=settings.ALGORITHM,
        )
        assert maybe_refresh_token(forged, expected_auth_version=0) is None

    def test_rejects_token_without_expiry(self):
        unbounded = jwt.encode(
            {"sub": "user-abc", "ver": 0},
            settings.SECRET_KEY,
            algorithm=settings.ALGORITHM,
        )
        assert verify_token(unbounded) is None

    def test_rejects_garbage_input(self):
        assert maybe_refresh_token("not-a-jwt", expected_auth_version=0) is None
        assert maybe_refresh_token("", expected_auth_version=0) is None
