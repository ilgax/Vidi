"""Independent recovery identities; no production JWT or database trust."""

import base64
import hashlib
import json
import secrets
import uuid

from webauthn import (
    generate_authentication_options,
    generate_registration_options,
    options_to_json,
    verify_authentication_response,
    verify_registration_response,
)
from webauthn.helpers.structs import (
    AuthenticatorSelectionCriteria,
    PublicKeyCredentialDescriptor,
    UserVerificationRequirement,
)

from .store import Conflict, Store, token_hash


def encode(value: bytes) -> str:
    return base64.urlsafe_b64encode(value).decode().rstrip("=")


def decode(value: str) -> bytes:
    return base64.urlsafe_b64decode(value + "=" * (-len(value) % 4))


def hash_password(password: str) -> str:
    if not 14 <= len(password) <= 256:
        raise ValueError("Use a password between 14 and 256 characters")
    salt = secrets.token_bytes(16)
    value = hashlib.scrypt(password.encode(), salt=salt, n=16384, r=8, p=1)
    return encode(salt) + ":" + encode(value)


def verify_password(password: str, saved: str) -> bool:
    if len(password) > 256:
        return False
    salt, expected = saved.split(":")
    actual = hashlib.scrypt(password.encode(), salt=decode(salt), n=16384, r=8, p=1)
    return secrets.compare_digest(actual, decode(expected))


class Auth:
    def __init__(self, store: Store, origin: str, rp_id: str):
        self.store, self.origin, self.rp_id = store, origin, rp_id
        self.dummy = hash_password(secrets.token_urlsafe(32))

    def bootstrap(self, name: str, password: str):
        """Local provisioning only. Never overwrite credentials on restart."""
        password_hash = hash_password(password)
        with self.store.connect() as connection:
            connection.execute("BEGIN IMMEDIATE")
            if connection.execute("SELECT 1 FROM operators").fetchone():
                raise Conflict("Operations already has an administrator")
            operator_id = str(uuid.uuid4())
            connection.execute(
                "INSERT INTO operators(id,name,password) VALUES(?,?,?)",
                (operator_id, name, password_hash),
            )
            self.store.audit(
                connection, operator_id, "operator.bootstrapped", operator_id
            )

    def throttle(self, key: str):
        now = self.store.clock()
        with self.store.connect() as connection:
            connection.execute("BEGIN IMMEDIATE")
            connection.execute("DELETE FROM attempts WHERE until<?", (now,))
            row = connection.execute(
                "SELECT count FROM attempts WHERE key=?", (key,)
            ).fetchone()
            if row and row["count"] >= 10:
                raise PermissionError("Too many attempts; try again later")
            connection.execute(
                "INSERT INTO attempts VALUES(?,1,?) ON CONFLICT(key) DO UPDATE SET count=count+1",
                (key, now + 300),
            )

    def login(self, name: str, password: str, client: str):
        self.throttle("login:" + client)
        with self.store.connect() as connection:
            row = connection.execute(
                "SELECT * FROM operators WHERE name=? AND active=1", (name,)
            ).fetchone()
        valid = verify_password(password, row["password"] if row else self.dummy)
        if not row or not valid:
            raise PermissionError("Invalid Operations credentials")
        # Password login permits inspection and initial passkey enrollment only.
        return self.new_session(dict(row), verified=False)

    @staticmethod
    def require_current(connection, user):
        if not connection.execute(
            "SELECT 1 FROM operators WHERE id=? AND version=? AND active=1",
            (user["id"], user["version"]),
        ).fetchone():
            raise PermissionError("Operations access changed; sign in again")

    def new_session(self, user, verified, recovery=False):
        token = secrets.token_urlsafe(48)
        now = self.store.clock()
        with self.store.connect() as connection:
            connection.execute("BEGIN IMMEDIATE")
            self.require_current(connection, user)
            connection.execute("DELETE FROM sessions WHERE expires<?", (now,))
            connection.execute(
                "INSERT INTO sessions VALUES(?,?,?,?,?)",
                (
                    token_hash(token),
                    user["id"],
                    user["version"],
                    now + (600 if recovery else 3600),
                    now if verified else 0,
                ),
            )
            if recovery:
                connection.execute(
                    "INSERT INTO recovery_sessions VALUES(?)", (token_hash(token),)
                )
            self.store.audit(
                connection,
                user["id"],
                "session.created",
                user["id"],
                {"passkey": verified, "recovery": recovery},
            )
        return token

    def session(self, token: str, elevated=False):
        with self.store.connect() as connection:
            row = connection.execute(
                """SELECT o.*,s.verified,s.expires AS session_expires,
                EXISTS(SELECT 1 FROM recovery_sessions r WHERE r.token=s.token) AS recovery
                FROM sessions s JOIN operators o ON o.id=s.operator_id
                WHERE s.token=? AND s.version=o.version AND o.active=1 AND s.expires>?""",
                (token_hash(token), self.store.clock()),
            ).fetchone()
        if row is None:
            raise PermissionError("Sign in to Operations")
        # A passkey verified once at sign-in covers every change for the session.
        if elevated and (row["recovery"] or not row["verified"]):
            raise PermissionError("Verify your Operations passkey before this action")
        return dict(row)

    def require_registration_authority(self, user, has_keys):
        if (
            has_keys
            and not user.get("recovery")
            and not 0 <= self.store.clock() - user["verified"] <= 300
        ):
            raise PermissionError("Verify an existing passkey first")

    def begin(self, user, kind):
        with self.store.connect() as connection:
            connection.execute("BEGIN IMMEDIATE")
            self.require_current(connection, user)
            keys = connection.execute(
                "SELECT id FROM passkeys WHERE operator_id=?", (user["id"],)
            ).fetchall()
            # Existing credentials must authorize adding another credential.
            if kind == "register":
                self.require_registration_authority(user, bool(keys))
            descriptors = [
                PublicKeyCredentialDescriptor(id=decode(row["id"])) for row in keys
            ]
            if kind == "register":
                options = generate_registration_options(
                    rp_id=self.rp_id,
                    rp_name="Vidi Operations",
                    user_name=user["name"],
                    user_id=user["id"].encode(),
                    exclude_credentials=descriptors,
                    authenticator_selection=AuthenticatorSelectionCriteria(
                        user_verification=UserVerificationRequirement.REQUIRED
                    ),
                )
            elif kind == "authenticate" and keys:
                options = generate_authentication_options(
                    rp_id=self.rp_id,
                    allow_credentials=descriptors,
                    user_verification=UserVerificationRequirement.REQUIRED,
                )
            else:
                raise ValueError("Register a recovery passkey first")
            challenge_id = str(uuid.uuid4())
            connection.execute(
                "DELETE FROM challenges WHERE expires<? OR operator_id=?",
                (self.store.clock(), user["id"]),
            )
            connection.execute(
                "INSERT INTO challenges VALUES(?,?,?,?,?)",
                (
                    challenge_id,
                    user["id"],
                    kind,
                    encode(options.challenge),
                    self.store.clock() + 180,
                ),
            )
        return {"id": challenge_id, "options": json.loads(options_to_json(options))}

    def finish(self, user, challenge_id, credential, name="Recovery passkey"):
        with self.store.connect() as connection:
            connection.execute("BEGIN IMMEDIATE")
            row = connection.execute(
                "SELECT * FROM challenges WHERE id=? AND operator_id=? AND expires>?",
                (challenge_id, user["id"], self.store.clock()),
            ).fetchone()
            connection.execute("DELETE FROM challenges WHERE id=?", (challenge_id,))
        if row is None:
            raise PermissionError("Passkey challenge expired")
        try:
            if row["kind"] == "register":
                verified = verify_registration_response(
                    credential=credential,
                    expected_challenge=decode(row["value"]),
                    expected_rp_id=self.rp_id,
                    expected_origin=self.origin,
                    require_user_verification=True,
                )
                with self.store.connect() as connection:
                    connection.execute("BEGIN IMMEDIATE")
                    self.require_current(connection, user)
                    # Another first enrollment may have committed while this
                    # response was being verified. Recheck before adding a key.
                    self.require_registration_authority(
                        user,
                        connection.execute(
                            "SELECT 1 FROM passkeys WHERE operator_id=? LIMIT 1",
                            (user["id"],),
                        ).fetchone()
                        is not None,
                    )
                    connection.execute(
                        "INSERT INTO passkeys VALUES(?,?,?,?,?)",
                        (
                            encode(verified.credential_id),
                            user["id"],
                            encode(verified.credential_public_key),
                            verified.sign_count,
                            name[:80],
                        ),
                    )
                    self.store.audit(
                        connection,
                        user["id"],
                        "passkey.registered",
                        encode(verified.credential_id),
                    )
            else:
                with self.store.connect() as connection:
                    key = connection.execute(
                        "SELECT * FROM passkeys WHERE id=? AND operator_id=?",
                        (credential.get("id"), user["id"]),
                    ).fetchone()
                if not key:
                    raise ValueError("Unknown passkey")
                verified = verify_authentication_response(
                    credential=credential,
                    expected_challenge=decode(row["value"]),
                    expected_rp_id=self.rp_id,
                    expected_origin=self.origin,
                    credential_public_key=decode(key["public_key"]),
                    credential_current_sign_count=key["sign_count"],
                    require_user_verification=True,
                )
                with self.store.connect() as connection:
                    connection.execute("BEGIN IMMEDIATE")
                    self.require_current(connection, user)
                    changed = connection.execute(
                        "UPDATE passkeys SET sign_count=? WHERE id=? AND sign_count=?",
                        (verified.new_sign_count, key["id"], key["sign_count"]),
                    )
                    if changed.rowcount != 1:
                        raise ValueError("Concurrent passkey use")
        except Exception as exc:
            raise PermissionError("Passkey verification failed") from exc
        if user.get("recovery"):
            with self.store.connect() as connection:
                connection.execute("BEGIN IMMEDIATE")
                self.require_current(connection, user)
                connection.execute(
                    "UPDATE operators SET version=version+1 WHERE id=?", (user["id"],)
                )
                self.store.audit(connection, user["id"], "access.recovered", user["id"])
            user = {**user, "version": user["version"] + 1}
        return self.new_session(user, verified=True)
