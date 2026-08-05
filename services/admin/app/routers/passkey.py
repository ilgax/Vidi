"""
WebAuthn / Passkey authentication.

Registration flow (requires existing JWT session — teacher registers their passkey):
  POST /api/auth/passkey/register/begin    → registration options
  POST /api/auth/passkey/register/complete → verify attestation, store credential

Authentication flow (public — replaces password for returning users):
  POST /api/auth/passkey/auth/begin        → authentication options + session_key
  POST /api/auth/passkey/auth/complete     → verify assertion, return JWT

Uses a discoverable credential strategy (allow_credentials=[]) so the browser
(Chrome / Samsung Internet on Galaxy Tab) automatically offers stored passkeys
for this RP without needing to type an email first.
"""

import json
import logging
import uuid
from base64 import urlsafe_b64encode
from datetime import UTC, datetime, timedelta
from typing import Annotated, Any, cast

from fastapi import APIRouter, Depends, HTTPException, Request, status
from pydantic import BaseModel, ConfigDict, Field
from sqlalchemy import delete, select
from sqlalchemy.dialects.postgresql import insert as pg_insert
from sqlalchemy.engine import CursorResult
from sqlalchemy.ext.asyncio import AsyncSession

from app.config import settings
from app.core.limiter import limiter
from app.core.permissions import get_current_user
from app.core.security import create_access_token
from app.database import get_session
from app.models.passkey_challenge import PasskeyChallenge
from app.models.passkey_credential import PasskeyCredential
from app.models.user import User
from app.schemas import DataResponse
from app.schemas.token import TokenRead

try:
    from webauthn import (
        base64url_to_bytes,
        generate_authentication_options,
        generate_registration_options,
        options_to_json,
        verify_authentication_response,
        verify_registration_response,
    )
    from webauthn.helpers.exceptions import WebAuthnException
    from webauthn.helpers.structs import (
        AuthenticationCredential,
        AuthenticatorAssertionResponse,
        AuthenticatorAttestationResponse,
        AuthenticatorSelectionCriteria,
        AuthenticatorTransport,
        PublicKeyCredentialDescriptor,
        RegistrationCredential,
        ResidentKeyRequirement,
        UserVerificationRequirement,
    )
except ImportError as exc:  # pragma: no cover
    raise RuntimeError(
        "webauthn package is required: pip install webauthn==2.7.1"
    ) from exc

logger = logging.getLogger(__name__)
router = APIRouter(prefix="/api/auth/passkey", tags=["passkey"])


class _AttestationResponse(BaseModel):
    model_config = ConfigDict(populate_by_name=True)

    client_data_json: str = Field(alias="clientDataJSON")
    attestation_object: str = Field(alias="attestationObject")
    transports: list[str] | None = None


class RegisterCompleteBody(BaseModel):
    model_config = ConfigDict(populate_by_name=True)

    id: str
    raw_id: str = Field(alias="rawId")
    response: _AttestationResponse


class _RegisterBeginData(BaseModel):
    options: dict[str, Any]
    session_key: str


class _RegisterCompleteRequest(BaseModel):
    session_key: str
    credential: RegisterCompleteBody


# ── DB-backed challenge store ────────────────────────────────────────────
# Challenges are persisted in the passkey_challenges table so they survive
# server restarts. Entries expire after 5 minutes and are pruned lazily.

_CHALLENGE_TTL = timedelta(minutes=5)


async def _store_challenge(
    session: AsyncSession,
    challenge_key: str,
    challenge: bytes,
) -> None:
    """Store a WebAuthn challenge in DB, pruning expired entries first."""
    now = datetime.now(UTC)
    await session.execute(
        delete(PasskeyChallenge).where(PasskeyChallenge.expires_at < now)
    )
    statement = pg_insert(PasskeyChallenge).values(
        challenge_key=challenge_key,
        challenge=challenge,
        expires_at=now + _CHALLENGE_TTL,
    )
    statement = statement.on_conflict_do_update(
        index_elements=[PasskeyChallenge.challenge_key],
        set_={
            "challenge": statement.excluded.challenge,
            "expires_at": statement.excluded.expires_at,
        },
    )
    await session.execute(statement)
    await session.commit()


async def _pop_challenge(session: AsyncSession, challenge_key: str) -> bytes:
    """Retrieve and delete a WebAuthn challenge from DB, or raise.

    Uses a single atomic DELETE ... RETURNING so concurrent assertions
    with the same session_key cannot both read the challenge (replay).
    """
    now = datetime.now(UTC)
    result = await session.execute(
        delete(PasskeyChallenge)
        .where(
            PasskeyChallenge.challenge_key == challenge_key,
            PasskeyChallenge.expires_at >= now,
        )
        .returning(PasskeyChallenge.challenge)
    )
    row = result.scalar_one_or_none()
    if row is not None:
        await session.commit()
        return row

    # Check if the key exists but is expired
    result = await session.execute(
        select(PasskeyChallenge.expires_at).where(
            PasskeyChallenge.challenge_key == challenge_key
        )
    )
    expired = result.scalar_one_or_none()
    if expired is not None:
        raise HTTPException(
            status_code=status.HTTP_400_BAD_REQUEST, detail="Challenge expired"
        )
    raise HTTPException(
        status_code=status.HTTP_400_BAD_REQUEST, detail="Challenge not found"
    )


def _get_rp_params() -> tuple[str, str]:
    """Return the configured WebAuthn relying-party identity.

    RP identity is deployment configuration, never a value inferred from
    attacker-controlled Host or Origin request headers.
    """
    return settings.RP_ID, settings.RP_ORIGIN


# ── Status ───────────────────────────────────────────────────────────────────


@router.get("/credentials", response_model=DataResponse[list[dict]])
async def list_credentials(
    user: Annotated[User, Depends(get_current_user)],
    session: Annotated[AsyncSession, Depends(get_session)],
) -> DataResponse[list[dict]]:
    """Return list of passkeys the current user has registered."""
    result = await session.execute(
        select(PasskeyCredential).where(PasskeyCredential.user_id == user.id)
    )
    creds = result.scalars().all()
    return DataResponse(
        data=[
            {
                "id": str(c.id),
                "raw_id": (
                    urlsafe_b64encode(c.credential_id).rstrip(b"=").decode("ascii")
                    if isinstance(c.credential_id, bytes)
                    else str(c.credential_id)
                ),
                "aaguid": c.aaguid,
                "created_at": c.created_at.isoformat(),
                "sign_count": c.sign_count,
            }
            for c in creds
        ]
    )


@router.delete("/credentials/{credential_id}", response_model=DataResponse[None])
@router.delete("/credentials", response_model=DataResponse[None])
async def delete_credentials(
    user: Annotated[User, Depends(get_current_user)],
    session: Annotated[AsyncSession, Depends(get_session)],
    credential_id: str | None = None,
) -> DataResponse[None]:
    """
    Remove one passkey from the current user (by rawId) — or all when no
    credential is specified (legacy behavior).

    DELETE /credentials/{credential_id}  → delete one (rawId, base64url)
    DELETE /credentials                  → delete all (legacy bulk removal)
    """
    if credential_id is not None:
        try:
            target_raw = base64url_to_bytes(credential_id)
        except ValueError:
            raise HTTPException(
                status_code=status.HTTP_400_BAD_REQUEST,
                detail="Invalid credential id",
            )
        result = await session.execute(
            delete(PasskeyCredential).where(
                PasskeyCredential.user_id == user.id,
                PasskeyCredential.credential_id == target_raw,
            )
        )
        await session.commit()
        if cast("CursorResult[Any]", result).rowcount == 0:
            raise HTTPException(
                status_code=status.HTTP_404_NOT_FOUND, detail="Passkey not found"
            )
        logger.info("Passkey removed for user %s", user.id)
        return DataResponse(data=None)

    await session.execute(
        delete(PasskeyCredential).where(PasskeyCredential.user_id == user.id)
    )
    await session.commit()
    logger.info("All passkeys removed for user %s", user.id)
    return DataResponse(data=None)


@router.post("/register/begin", response_model=DataResponse[_RegisterBeginData])
@limiter.limit("20/minute")
async def register_begin(
    request: Request,
    user: Annotated[User, Depends(get_current_user)],
    session: Annotated[AsyncSession, Depends(get_session)],
) -> DataResponse[_RegisterBeginData]:
    """Generate WebAuthn registration options. Requires an active JWT session."""
    if user.role == "student":
        raise HTTPException(
            status_code=status.HTTP_403_FORBIDDEN,
            detail="Students cannot register passkeys",
        )

    rp_id, _ = _get_rp_params()

    result = await session.execute(
        select(PasskeyCredential.credential_id).where(
            PasskeyCredential.user_id == user.id
        )
    )
    existing_ids = result.scalars().all()
    exclude_credentials = [
        PublicKeyCredentialDescriptor(id=cid) for cid in existing_ids
    ]

    options = generate_registration_options(
        rp_id=rp_id,
        rp_name=settings.RP_NAME,
        user_id=str(user.id).encode(),
        user_name=user.name or str(user.id),
        user_display_name=user.name or str(user.id),
        authenticator_selection=AuthenticatorSelectionCriteria(
            resident_key=ResidentKeyRequirement.PREFERRED,
            user_verification=UserVerificationRequirement.REQUIRED,
        ),
        exclude_credentials=exclude_credentials,
    )

    session_key = str(uuid.uuid4())
    await _store_challenge(
        session,
        f"reg:{user.id}:{session_key}",
        options.challenge,
    )
    return DataResponse(
        data=_RegisterBeginData(
            options=json.loads(options_to_json(options)),
            session_key=session_key,
        )
    )


@router.post("/register/complete", response_model=DataResponse[dict])
@limiter.limit("20/minute")
async def register_complete(
    request: Request,
    body: _RegisterCompleteRequest,
    user: Annotated[User, Depends(get_current_user)],
    session: Annotated[AsyncSession, Depends(get_session)],
) -> DataResponse[dict]:
    """Verify attestation and persist the new passkey credential."""
    challenge = await _pop_challenge(session, f"reg:{user.id}:{body.session_key}")
    rp_id, origin = _get_rp_params()
    credential = body.credential

    try:
        reg_credential = RegistrationCredential(
            id=credential.id,
            raw_id=base64url_to_bytes(credential.raw_id),
            response=AuthenticatorAttestationResponse(
                client_data_json=base64url_to_bytes(
                    credential.response.client_data_json
                ),
                attestation_object=base64url_to_bytes(
                    credential.response.attestation_object
                ),
                transports=(
                    [AuthenticatorTransport(t) for t in credential.response.transports]
                    if credential.response.transports
                    else None
                ),
            ),
        )
        verification = verify_registration_response(
            credential=reg_credential,
            expected_challenge=challenge,
            expected_rp_id=rp_id,
            expected_origin=origin,
        )
    except (TypeError, ValueError, WebAuthnException) as exc:
        logger.warning("Passkey registration failed for user %s: %s", user.id, exc)
        raise HTTPException(
            status_code=status.HTTP_400_BAD_REQUEST,
            detail="Passkey registration failed",
        ) from exc

    cred = PasskeyCredential(
        user_id=user.id,
        credential_id=verification.credential_id,
        public_key=verification.credential_public_key,
        sign_count=verification.sign_count,
        aaguid=str(verification.aaguid) if verification.aaguid else "",
    )
    session.add(cred)
    await session.commit()

    logger.info("Passkey registered for user %s (aaguid=%s)", user.id, cred.aaguid)
    return DataResponse(data={"registered": True})


# ── Authentication ────────────────────────────────────────────────────────────


class _AuthBeginData(BaseModel):
    options: dict[str, Any]
    session_key: str


@router.post("/auth/begin", response_model=DataResponse[_AuthBeginData])
@limiter.limit("30/minute")
async def auth_begin(
    request: Request,
    session: Annotated[AsyncSession, Depends(get_session)],
) -> DataResponse[_AuthBeginData]:
    """
    Generate WebAuthn authentication options.

    Uses empty allow_credentials (discoverable/resident key) so the browser
    prompts all available passkeys for this RP — no email required.
    Returns a session_key that must be echoed back in auth/complete.
    """
    rp_id, _ = _get_rp_params()

    options = generate_authentication_options(
        rp_id=rp_id,
        allow_credentials=[],
        user_verification=UserVerificationRequirement.REQUIRED,
    )

    session_key = str(uuid.uuid4())
    await _store_challenge(session, f"auth:{session_key}", options.challenge)

    return DataResponse(
        data=_AuthBeginData(
            options=json.loads(options_to_json(options)),
            session_key=session_key,
        )
    )


class _AuthCompleteBody(BaseModel):
    session_key: str
    credential: dict[str, Any]


@router.post("/auth/complete", response_model=TokenRead)
@limiter.limit("30/minute")
async def auth_complete(
    request: Request,
    body: _AuthCompleteBody,
    session: Annotated[AsyncSession, Depends(get_session)],
) -> TokenRead:
    """Verify the WebAuthn assertion and return a JWT on success."""
    challenge = await _pop_challenge(session, f"auth:{body.session_key}")
    rp_id, origin = _get_rp_params()

    cred_body = body.credential
    try:
        resp = cred_body["response"]
        raw_id_bytes = base64url_to_bytes(cred_body["rawId"])
        user_handle_raw = resp.get("userHandle")
        auth_credential = AuthenticationCredential(
            id=cred_body["id"],
            raw_id=raw_id_bytes,
            response=AuthenticatorAssertionResponse(
                client_data_json=base64url_to_bytes(resp["clientDataJSON"]),
                authenticator_data=base64url_to_bytes(resp["authenticatorData"]),
                signature=base64url_to_bytes(resp["signature"]),
                user_handle=base64url_to_bytes(user_handle_raw)
                if user_handle_raw
                else None,
            ),
        )
    except (KeyError, TypeError):
        raise HTTPException(
            status_code=status.HTTP_400_BAD_REQUEST, detail="Invalid credential format"
        )

    credential_result = await session.execute(
        select(PasskeyCredential)
        .where(PasskeyCredential.credential_id == raw_id_bytes)
        .with_for_update()
    )
    stored = credential_result.scalar_one_or_none()
    if stored is None:
        raise HTTPException(
            status_code=status.HTTP_401_UNAUTHORIZED, detail="Passkey not recognised"
        )

    if user_handle_raw:
        try:
            user_handle_bytes = base64url_to_bytes(user_handle_raw)
        except ValueError:
            user_handle_bytes = b""
        if user_handle_bytes != str(stored.user_id).encode():
            logger.warning(
                "Passkey authentication rejected: userHandle %s does not match credential owner %s",
                user_handle_raw,
                stored.user_id,
            )
            raise HTTPException(
                status_code=status.HTTP_401_UNAUTHORIZED,
                detail="Passkey does not belong to this account",
            )
    else:
        logger.warning(
            "Passkey authentication missing userHandle (credential_id=%s)",
            raw_id_bytes.hex(),
        )
        raise HTTPException(
            status_code=status.HTTP_401_UNAUTHORIZED,
            detail="Passkey verification failed",
        )

    try:
        verification = verify_authentication_response(
            credential=auth_credential,
            expected_challenge=challenge,
            expected_rp_id=rp_id,
            expected_origin=origin,
            credential_public_key=stored.public_key,
            credential_current_sign_count=stored.sign_count,
        )
    except (ValueError, WebAuthnException) as exc:
        logger.warning(
            "Passkey authentication failed (credential_id=%s): %s",
            raw_id_bytes.hex(),
            exc,
        )
        raise HTTPException(
            status_code=status.HTTP_401_UNAUTHORIZED,
            detail="Passkey verification failed",
        ) from exc

    stored.sign_count = verification.new_sign_count

    user_result = await session.execute(
        select(User).where(
            User.id == stored.user_id,
            User.is_active == True,
            User.role.in_(("teacher", "dev")),
        )
    )
    user = user_result.scalar_one_or_none()
    if user is None:
        raise HTTPException(
            status_code=status.HTTP_401_UNAUTHORIZED,
            detail="User not found, inactive, or not authorized",
        )

    await session.commit()

    token = create_access_token(
        subject=str(user.id),
        auth_version=user.auth_version,
    )
    logger.info("User %s authenticated via passkey", user.id)
    return TokenRead(access_token=token)
