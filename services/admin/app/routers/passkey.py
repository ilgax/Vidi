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

import base64
import hashlib
import hmac
import json
import logging
import secrets
import uuid
from datetime import UTC, datetime, timedelta
from typing import Annotated, Any

from fastapi import APIRouter, Depends, HTTPException, Request, status
from pydantic import BaseModel, ConfigDict, Field, field_validator
from sqlalchemy import delete, func, select, text
from sqlalchemy.dialects.postgresql import insert as pg_insert
from sqlalchemy.exc import IntegrityError
from sqlalchemy.ext.asyncio import AsyncSession

from app.config import settings
from app.core import runtime_settings
from app.core.limiter import limiter
from app.core.permissions import get_current_user
from app.core.security import (
    create_access_token,
    verify_password,
)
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
MAX_PASSKEYS = 10


async def _passkey_user(
    request: Request, user: Annotated[User, Depends(get_current_user)]
) -> User:
    # A dev's impersonation session must never enroll a credential for a teacher.
    if request.state.auth_user.id != user.id:
        raise HTTPException(403, "Passkeys cannot be managed while impersonating")
    if user.role not in ("teacher", "dev"):
        raise HTTPException(403, "Students cannot manage passkeys")
    return user


class PasskeyName(BaseModel):
    name: str = Field(min_length=1, max_length=100)

    @field_validator("name")
    @classmethod
    def clean_name(cls, value: str) -> str:
        value = value.strip()
        if not value:
            raise ValueError("Passkey name cannot be blank")
        return value


class PasskeyRead(BaseModel):
    model_config = ConfigDict(from_attributes=True)

    id: uuid.UUID
    name: str
    created_at: datetime
    last_used_at: datetime | None
    transports: list[str]
    device_type: str | None


class DeletePasskeyBody(BaseModel):
    current_password: str = Field(min_length=1, max_length=1024)


async def _lock_owner(session: AsyncSession, user: User) -> User:
    # Serialize additions/removals per account, including the limit check.
    # Refresh after challenge consumption's commit and reject revoked sessions.
    expected_version = user.auth_version
    result = await session.execute(
        select(User)
        .where(User.id == user.id)
        .with_for_update()
        .execution_options(populate_existing=True)
    )
    owner = result.scalar_one_or_none()
    if (
        owner is None
        or not owner.is_active
        or owner.auth_version != expected_version
        or owner.role not in ("teacher", "dev")
    ):
        raise HTTPException(401, "Could not validate credentials")
    return owner


async def _credential_count(session: AsyncSession, user_id: uuid.UUID) -> int:
    return (
        await session.execute(
            select(func.count())
            .select_from(PasskeyCredential)
            .where(PasskeyCredential.user_id == user_id)
        )
    ).scalar_one()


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
    name: str | None = Field(default=None, max_length=100)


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


def _android_cert_fingerprints() -> list[str]:
    """Return configured signing fingerprints as normalized uppercase hex."""
    fingerprints: list[str] = []
    for raw in (
        runtime_settings.get("ANDROID_RELEASE_CERT_SHA256"),
        runtime_settings.get("ANDROID_PLAY_APP_SIGNING_CERT_SHA256"),
    ):
        compact = raw.replace(":", "").replace(" ", "").strip().upper()
        if not compact:
            continue
        if len(compact) != 64 or any(ch not in "0123456789ABCDEF" for ch in compact):
            logger.error(
                "Ignoring invalid Android signing certificate SHA-256 configuration"
            )
            continue
        if compact not in fingerprints:
            fingerprints.append(compact)
    return fingerprints


def _android_app_origins() -> list[str]:
    origins: list[str] = []
    for fingerprint in _android_cert_fingerprints():
        encoded = (
            base64.urlsafe_b64encode(bytes.fromhex(fingerprint)).decode().rstrip("=")
        )
        origins.append(f"android:apk-key-hash:{encoded}")
    return origins


def _android_assertion_origins() -> list[str]:
    """Origins an Android dev-portal assertion may carry.

    Credential providers that verify the app through Digital Asset Links may
    report the RP's web origin instead of android:apk-key-hash (observed for
    the production panel). Both identify the same RP-linked app, so the web
    origin is accepted only once an app signing identity is configured.
    """
    origins = _android_app_origins()
    return [*origins, settings.RP_ORIGIN] if origins else []


@router.get("/android-asset-links", include_in_schema=False)
async def android_asset_links() -> list[dict[str, Any]]:
    """Digital Asset Links statement used by Android Credential Manager."""
    fingerprints = _android_cert_fingerprints()
    if not fingerprints:
        raise HTTPException(503, "Android passkey identity is not configured")
    return [
        {
            "relation": [
                "delegate_permission/common.handle_all_urls",
                "delegate_permission/common.get_login_creds",
            ],
            "target": {
                "namespace": "android_app",
                "package_name": runtime_settings.get("ANDROID_PACKAGE_NAME"),
                "sha256_cert_fingerprints": [
                    ":".join(fp[index : index + 2] for index in range(0, 64, 2))
                    for fp in fingerprints
                ],
            },
        }
    ]


# ── Status ───────────────────────────────────────────────────────────────────


@router.get("/credentials", response_model=DataResponse[list[PasskeyRead]])
async def list_credentials(
    user: Annotated[User, Depends(_passkey_user)],
    session: Annotated[AsyncSession, Depends(get_session)],
) -> DataResponse[list[PasskeyRead]]:
    """Return list of passkeys the current user has registered."""
    result = await session.execute(
        select(PasskeyCredential)
        .where(PasskeyCredential.user_id == user.id)
        .order_by(PasskeyCredential.created_at, PasskeyCredential.id)
    )
    creds = result.scalars().all()
    return DataResponse(data=[PasskeyRead.model_validate(c) for c in creds])


@router.delete("/credentials/{credential_id}", response_model=DataResponse[None])
@limiter.limit("5/minute")
async def delete_credentials(
    request: Request,
    credential_id: uuid.UUID,
    body: DeletePasskeyBody,
    user: Annotated[User, Depends(_passkey_user)],
    session: Annotated[AsyncSession, Depends(get_session)],
) -> DataResponse[None]:
    """Remove exactly one credential after proving password login still works."""
    owner = await _lock_owner(session, user)
    target = (
        await session.execute(
            select(PasskeyCredential).where(
                PasskeyCredential.id == credential_id,
                PasskeyCredential.user_id == owner.id,
            )
        )
    ).scalar_one_or_none()
    if target is None:
        raise HTTPException(404, "Passkey not found")
    try:
        password_valid = bool(owner.password_hash) and verify_password(
            body.current_password, owner.password_hash
        )
    except ValueError:
        password_valid = False
    if not password_valid:
        raise HTTPException(422, "Current password is incorrect")
    # Vidi has password login and admin-assisted password reset, no independent
    # recovery codes/email login. A verified password AND login name establish
    # a usable remaining method; a hash alone is not sufficient evidence.
    if (
        await _credential_count(session, owner.id) <= 1
        and not (owner.name or "").strip()
    ):
        raise HTTPException(409, "Set a login name before removing your last passkey")
    await session.execute(
        delete(PasskeyCredential).where(
            PasskeyCredential.id == credential_id, PasskeyCredential.user_id == owner.id
        )
    )
    await session.commit()
    logger.info("Passkey %s removed for user %s", credential_id, user.id)
    return DataResponse(data=None)


@router.patch("/credentials/{credential_id}", response_model=DataResponse[PasskeyRead])
async def rename_credential(
    credential_id: uuid.UUID,
    body: PasskeyName,
    user: Annotated[User, Depends(_passkey_user)],
    session: Annotated[AsyncSession, Depends(get_session)],
) -> DataResponse[PasskeyRead]:
    await _lock_owner(session, user)
    stored = (
        await session.execute(
            select(PasskeyCredential)
            .where(
                PasskeyCredential.id == credential_id,
                PasskeyCredential.user_id == user.id,
            )
            .with_for_update()
        )
    ).scalar_one_or_none()
    if stored is None:
        raise HTTPException(404, "Passkey not found")
    stored.name = body.name
    await session.commit()
    return DataResponse(data=PasskeyRead.model_validate(stored))


@router.post("/register/begin", response_model=DataResponse[_RegisterBeginData])
@limiter.limit("20/minute")
async def register_begin(
    request: Request,
    user: Annotated[User, Depends(_passkey_user)],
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
    if len(existing_ids) >= MAX_PASSKEYS:
        raise HTTPException(409, "You can register up to 10 passkeys")
    exclude_credentials = [
        PublicKeyCredentialDescriptor(id=cid) for cid in existing_ids
    ]

    options = generate_registration_options(
        rp_id=rp_id,
        rp_name=runtime_settings.get("RP_NAME"),
        user_id=str(user.id).encode(),
        user_name=user.name or str(user.id),
        user_display_name=user.name or str(user.id),
        authenticator_selection=AuthenticatorSelectionCriteria(
            # Login is usernameless: a non-discoverable key cannot be used here.
            resident_key=ResidentKeyRequirement.REQUIRED,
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
    user: Annotated[User, Depends(_passkey_user)],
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
            require_user_verification=True,
        )
    except (TypeError, ValueError, WebAuthnException) as exc:
        logger.warning("Passkey registration failed for user %s: %s", user.id, exc)
        raise HTTPException(
            status_code=status.HTTP_400_BAD_REQUEST,
            detail="Passkey registration failed",
        ) from exc

    await _lock_owner(session, user)
    if await _credential_count(session, user.id) >= MAX_PASSKEYS:
        raise HTTPException(409, "You can register up to 10 passkeys")
    cred = PasskeyCredential(
        user_id=user.id,
        credential_id=verification.credential_id,
        public_key=verification.credential_public_key,
        sign_count=verification.sign_count,
        aaguid=str(verification.aaguid) if verification.aaguid else "",
        name=(body.name or "").strip() or "Passkey",
        transports=[t.value for t in reg_credential.response.transports or []],
        device_type=verification.credential_device_type.value,
        backed_up=verification.credential_backed_up,
    )
    session.add(cred)
    try:
        await session.commit()
    except IntegrityError as exc:
        await session.rollback()
        # The global unique constraint is authoritative even across accounts
        # racing to insert the same credential. Never upsert/reassign keys.
        if getattr(exc.orig, "sqlstate", None) == "23505":
            raise HTTPException(409, "Passkey is already registered") from exc
        raise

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


_BASE64URL_ALPHABET = frozenset(
    b"ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-_"
)


def _decode_user_handle(raw: str) -> bytes:
    """Decode an assertion userHandle, undoing Android's extra encoding layer.

    Android Credential Manager returns base64url(base64url(user.id)) where
    browsers return base64url(user.id). The handle is not covered by the
    assertion signature, so unwrapping one more layer only changes which
    spelling of the same owner ID is compared; the signature still binds
    the stored credential.
    """
    try:
        handle = base64url_to_bytes(raw)
    except ValueError:
        return b""
    if handle and set(handle) <= _BASE64URL_ALPHABET:
        try:
            inner = base64url_to_bytes(handle.decode("ascii"))
        except ValueError:
            return handle
        try:
            uuid.UUID(inner.decode("ascii"))
        except (UnicodeDecodeError, ValueError):
            return handle
        return inner
    return handle


async def _verify_authentication(
    body: _AuthCompleteBody,
    session: AsyncSession,
    *,
    expected_origins: str | list[str],
    allowed_roles: tuple[str, ...],
    challenge_key: str | None = None,
    failure_status: int = status.HTTP_401_UNAUTHORIZED,
) -> User:
    """Verify one assertion and return its active authorized credential owner."""
    challenge = await _pop_challenge(
        session, challenge_key or f"auth:{body.session_key}"
    )
    rp_id, _ = _get_rp_params()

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
    except (KeyError, TypeError, ValueError):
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
        raise HTTPException(status_code=failure_status, detail="Passkey not recognised")

    if user_handle_raw:
        user_handle_bytes = _decode_user_handle(user_handle_raw)
        if user_handle_bytes != str(stored.user_id).encode():
            # The handle is the owner's account ID, not a secret; logging its
            # shape tells an encoding mismatch apart from a foreign credential.
            logger.warning(
                "Passkey authentication rejected: userHandle does not match credential owner %s "
                "(received %d chars decoding to %d bytes: %r)",
                stored.user_id,
                len(user_handle_raw),
                len(user_handle_bytes),
                user_handle_bytes[:64],
            )
            raise HTTPException(
                status_code=failure_status,
                detail="Passkey does not belong to this account",
            )
    else:
        logger.warning(
            "Passkey authentication missing userHandle (credential_id=%s)",
            raw_id_bytes.hex(),
        )
        raise HTTPException(
            status_code=failure_status,
            detail="Passkey verification failed",
        )

    try:
        verification = verify_authentication_response(
            credential=auth_credential,
            expected_challenge=challenge,
            expected_rp_id=rp_id,
            expected_origin=expected_origins,
            credential_public_key=stored.public_key,
            credential_current_sign_count=stored.sign_count,
            require_user_verification=True,
        )
    except (ValueError, WebAuthnException) as exc:
        logger.warning(
            "Passkey authentication failed (credential_id=%s): %s",
            raw_id_bytes.hex(),
            exc,
        )
        raise HTTPException(
            status_code=failure_status,
            detail="Passkey verification failed",
        ) from exc

    if (
        stored.device_type is not None
        and stored.device_type != verification.credential_device_type.value
    ):
        raise HTTPException(failure_status, "Passkey backup eligibility changed")
    stored.sign_count = verification.new_sign_count
    stored.last_used_at = datetime.now(UTC)
    stored.device_type = verification.credential_device_type.value
    stored.backed_up = verification.credential_backed_up

    user_result = await session.execute(
        select(User).where(
            User.id == stored.user_id,
            User.is_active == True,
            User.role.in_(allowed_roles),
        )
    )
    user = user_result.scalar_one_or_none()
    if user is None:
        raise HTTPException(
            status_code=failure_status,
            detail="User not found, inactive, or not authorized",
        )

    await session.commit()
    return user


@router.post("/auth/complete", response_model=TokenRead)
@limiter.limit("30/minute")
async def auth_complete(
    request: Request,
    body: _AuthCompleteBody,
    session: Annotated[AsyncSession, Depends(get_session)],
) -> TokenRead:
    """Verify a browser WebAuthn assertion and return a dashboard JWT."""
    _, browser_origin = _get_rp_params()
    user = await _verify_authentication(
        body,
        session,
        expected_origins=browser_origin,
        allowed_roles=("teacher", "dev"),
    )
    token = create_access_token(
        subject=str(user.id),
        auth_version=user.auth_version,
    )
    logger.info("User %s authenticated via passkey", user.id)
    return TokenRead(access_token=token)


def _internal_dev_auth(request: Request) -> None:
    # Bytes, not str: compare_digest raises TypeError on non-ASCII text.
    if not settings.INTERNAL_API_KEY or not hmac.compare_digest(
        request.headers.get("X-Internal-Key", "").encode(),
        settings.INTERNAL_API_KEY.encode(),
    ):
        raise HTTPException(403, "Internal authentication required")


class _DevTransactionBody(BaseModel):
    model_config = ConfigDict(extra="forbid")
    transaction_id: str = Field(pattern=r"^[A-Za-z0-9_-]{43}$")


class _DevTransactionComplete(_DevTransactionBody):
    credential: dict[str, Any]


async def _scoped_options(
    session: AsyncSession,
    challenge_key: str,
    allow_credentials: list[PublicKeyCredentialDescriptor] | None = None,
) -> dict:
    rp_id, _ = _get_rp_params()
    options = generate_authentication_options(
        rp_id=rp_id,
        allow_credentials=allow_credentials or [],
        user_verification=UserVerificationRequirement.REQUIRED,
    )
    await _store_challenge(session, challenge_key, options.challenge)
    return {"options": json.loads(options_to_json(options))}


def _descriptor(credential: PasskeyCredential) -> PublicKeyCredentialDescriptor:
    transports = []
    for transport in credential.transports or []:
        try:
            transports.append(AuthenticatorTransport(transport))
        except ValueError:
            continue
    return PublicKeyCredentialDescriptor(
        id=credential.credential_id, transports=transports or None
    )


async def _developer_credentials(
    session: AsyncSession,
) -> list[PublicKeyCredentialDescriptor]:
    """Name every active developer credential for the Android ceremony.

    Android's Credential Manager does not reliably offer discoverable
    credentials on USB/NFC security keys when allowCredentials is empty, so a
    developer holding only a security key could never produce an assertion.
    """
    result = await session.execute(
        select(PasskeyCredential)
        .join(User, User.id == PasskeyCredential.user_id)
        .where(User.role == "dev", User.is_active == True)
        .order_by(PasskeyCredential.created_at)
    )
    return [_descriptor(credential) for credential in result.scalars().all()]


@router.post("/internal/devportal/begin")
async def devportal_begin(
    request: Request,
    body: _DevTransactionBody,
    session: Annotated[AsyncSession, Depends(get_session)],
) -> DataResponse[dict]:
    _internal_dev_auth(request)
    if not _android_app_origins():
        raise HTTPException(503, "Android passkey identity is not configured")
    return DataResponse(
        data=await _scoped_options(
            session,
            f"portal:{body.transaction_id}",
            await _developer_credentials(session),
        )
    )


@router.post("/internal/devportal/complete")
async def devportal_complete(
    request: Request,
    body: _DevTransactionComplete,
    session: Annotated[AsyncSession, Depends(get_session)],
) -> DataResponse[dict]:
    # Core owns device identity, blocking, factor order and completion. Admin
    # verifies only the scoped WebAuthn factor using the existing credential table.
    _internal_dev_auth(request)
    origins = _android_assertion_origins()
    if not origins:
        raise HTTPException(503, "Android passkey identity is not configured")
    user = await _verify_authentication(
        _AuthCompleteBody(session_key=body.transaction_id, credential=body.credential),
        session,
        expected_origins=origins,
        allowed_roles=("dev",),
        challenge_key=f"portal:{body.transaction_id}",
    )
    return DataResponse(data={"actor_id": str(user.id)})


def _login_hash(request: Request) -> str:
    return hashlib.sha256(request.headers.get("Authorization", "").encode()).hexdigest()


def _elevation_user(request: Request, user: User) -> None:
    if user.role != "dev" or not user.is_active or request.headers.get("X-Impersonate"):
        raise HTTPException(403, "Active developer required")


@router.post("/elevation/begin")
@limiter.limit("10/minute")
async def elevation_begin(
    request: Request,
    user: Annotated[User, Depends(_passkey_user)],
    session: Annotated[AsyncSession, Depends(get_session)],
) -> DataResponse[dict]:
    _elevation_user(request, user)
    key = secrets.token_urlsafe(32)
    data = await _scoped_options(
        session, f"elevate:{user.id}:{_login_hash(request)}:{key}"
    )
    return DataResponse(data={**data, "session_key": key})


@router.post("/elevation/complete")
@limiter.limit("10/minute")
async def elevation_complete(
    request: Request,
    body: _AuthCompleteBody,
    user: Annotated[User, Depends(_passkey_user)],
    session: Annotated[AsyncSession, Depends(get_session)],
) -> DataResponse[dict]:
    _elevation_user(request, user)
    _, origin = _get_rp_params()
    verified = await _verify_authentication(
        body,
        session,
        expected_origins=origin,
        allowed_roles=("dev",),
        challenge_key=f"elevate:{user.id}:{_login_hash(request)}:{body.session_key}",
        failure_status=403,
    )
    if verified.id != user.id:
        raise HTTPException(403, "Use a passkey belonging to the signed-in developer")
    owner = await _lock_owner(session, user)
    _elevation_user(request, owner)
    token = secrets.token_urlsafe(32)
    expires = datetime.now(UTC) + timedelta(minutes=5)
    await session.execute(
        text("DELETE FROM dev_control_elevations WHERE expires_at <= now()")
    )
    await session.execute(
        text("""INSERT INTO dev_control_elevations
        (token_hash,user_id,auth_version,login_hash,expires_at)
        VALUES (:token,:user,:version,:login,:expires)"""),
        {
            "token": hashlib.sha256(token.encode()).hexdigest(),
            "user": user.id,
            "version": user.auth_version,
            "login": _login_hash(request),
            "expires": expires,
        },
    )
    await session.commit()
    return DataResponse(
        data={
            "elevation": token,
            "expires_at": expires.isoformat(),
            "purpose": "remote_dev_controls",
        }
    )


class _LocalLockDesignation(BaseModel):
    model_config = ConfigDict(extra="forbid")
    credential_id: uuid.UUID | None


@router.get("/secure-lock-credential")
async def secure_lock_credential(
    request: Request,
    user: Annotated[User, Depends(_passkey_user)],
    session: Annotated[AsyncSession, Depends(get_session)],
) -> DataResponse[dict]:
    """The deployment-wide offline override designation, for the dashboard."""
    _elevation_user(request, user)
    row = (
        await session.execute(
            text("""SELECT version,credential_id
        FROM secure_lock_override_authorization WHERE singleton""")
        )
    ).one()
    return DataResponse(
        data={
            "version": row.version,
            "credential_id": str(row.credential_id) if row.credential_id else None,
        }
    )


@router.put("/secure-lock-credential")
async def designate_secure_lock_credential(
    request: Request,
    body: _LocalLockDesignation,
    user: Annotated[User, Depends(_passkey_user)],
    session: Annotated[AsyncSession, Depends(get_session)],
) -> DataResponse[dict]:
    """Explicit opt-in of one existing key; null revokes offline authorization."""
    from app.models.audit_event import AuditEvent
    from app.routers.local_lock_verifier import public_verifier

    _elevation_user(request, user)
    owner = await _lock_owner(session, user)
    if body.credential_id is not None:
        credential = (
            await session.execute(
                select(PasskeyCredential)
                .where(
                    PasskeyCredential.id == body.credential_id,
                    PasskeyCredential.user_id == owner.id,
                )
                .with_for_update()
            )
        ).scalar_one_or_none()
        if credential is None:
            raise HTTPException(404, "Passkey not found")
        public_verifier(credential)  # Reject unsupported keys before authorizing.
    version = (
        await session.execute(
            text("""UPDATE secure_lock_override_authorization
                SET credential_id=:credential,updated_by=:actor
                WHERE singleton RETURNING version"""),
            {"credential": body.credential_id, "actor": owner.id},
        )
    ).scalar_one()
    session.add(
        AuditEvent(
            actor_id=str(owner.id),
            actor_role="dev",
            action="secure_lock.credential_designated",
            target_type="passkey",
            target_id=str(body.credential_id) if body.credential_id else None,
            details=json.dumps({"authorization_version": version}),
        )
    )
    await session.commit()
    return DataResponse(data={"version": version, "credential_id": body.credential_id})


@router.post("/internal/devportal/local-verifier")
async def secure_lock_local_verifier(
    request: Request,
    session: Annotated[AsyncSession, Depends(get_session)],
) -> DataResponse[dict]:
    from app.routers.local_lock_verifier import public_verifier

    _internal_dev_auth(request)
    row = (
        await session.execute(
            text("""SELECT version,credential_id
        FROM secure_lock_override_authorization WHERE singleton""")
        )
    ).one()
    result: dict = {"version": row.version, "verifier": None}
    if row.credential_id is not None:
        credential = (
            await session.execute(
                select(PasskeyCredential)
                .join(User, User.id == PasskeyCredential.user_id)
                .where(
                    PasskeyCredential.id == row.credential_id,
                    User.role == "dev",
                    User.is_active == True,
                )
            )
        ).scalar_one_or_none()
        origins = _android_assertion_origins()
        if credential is not None and origins:
            result["verifier"] = {
                **public_verifier(credential),
                "rp_id": settings.RP_ID,
                "origins": origins,
            }
    return DataResponse(data=result)
