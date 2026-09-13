"""Single-use offline access, independent of production and external providers."""

import base64
import re
import secrets
import uuid

from .auth import hash_password
from .store import token_hash


def code_digest(code):
    normalized = code.upper().replace("-", "").replace(" ", "")
    if not re.fullmatch(r"VO[A-Z2-7]{32}", normalized):
        raise PermissionError("Invalid or already used recovery code")
    return token_hash(normalized)


class RecoveryAccess:
    def __init__(self, auth):
        self.auth, self.store = auth, auth.store

    def status(self, user):
        with self.store.connect() as connection:
            row = connection.execute(
                "SELECT count(*) remaining,max(created) created FROM recovery_codes WHERE operator_id=? AND active=1 AND used=0",
                (user["id"],),
            ).fetchone()
        return {
            "ready": row["remaining"] > 0,
            "remaining": row["remaining"],
            "created": row["created"],
        }

    def generate(self, user):
        batch, now = str(uuid.uuid4()), self.store.clock()
        codes = []
        for _ in range(8):
            encoded = base64.b32encode(secrets.token_bytes(20)).decode()
            codes.append(
                "VO-"
                + "-".join(encoded[index : index + 4] for index in range(0, 32, 4))
            )
        with self.store.connect() as connection:
            connection.execute("BEGIN IMMEDIATE")
            self.auth.require_current(connection, user)
            # An abandoned draft never replaces the currently usable codes.
            connection.execute(
                "DELETE FROM recovery_codes WHERE operator_id=? AND active=0",
                (user["id"],),
            )
            connection.executemany(
                "INSERT INTO recovery_codes(operator_id,batch,digest,created) VALUES(?,?,?,?)",
                [(user["id"], batch, code_digest(code), now) for code in codes],
            )
            self.store.audit(connection, user["id"], "recovery_codes.generated", batch)
        return {"batch": batch, "codes": codes}

    def activate(self, user, batch, code):
        self.auth.throttle("recovery-confirm:" + user["id"])
        digest = code_digest(code)
        with self.store.connect() as connection:
            connection.execute("BEGIN IMMEDIATE")
            self.auth.require_current(connection, user)
            row = connection.execute(
                "SELECT created,active,used FROM recovery_codes WHERE operator_id=? AND batch=? AND digest=?",
                (user["id"], batch, digest),
            ).fetchone()
            if row and row["active"] and row["used"]:
                # Retry a lost activation response without consuming a second code.
                status = connection.execute(
                    "SELECT count(*) remaining,max(created) created FROM recovery_codes WHERE operator_id=? AND active=1 AND used=0",
                    (user["id"],),
                ).fetchone()
                return {
                    "ready": status["remaining"] > 0,
                    "remaining": status["remaining"],
                    "created": status["created"],
                }
            if (
                row is None
                or row["active"]
                or row["used"]
                or not 0 <= self.store.clock() - row["created"] <= 900
            ):
                raise PermissionError("Recovery code draft is invalid or expired")
            connection.execute(
                "UPDATE recovery_codes SET active=0 WHERE operator_id=?", (user["id"],)
            )
            connection.execute(
                "UPDATE recovery_codes SET active=1 WHERE operator_id=? AND batch=?",
                (user["id"], batch),
            )
            connection.execute(
                "UPDATE recovery_codes SET used=1 WHERE operator_id=? AND digest=?",
                (user["id"], digest),
            )
            self.store.audit(connection, user["id"], "recovery_codes.activated", batch)
        return self.status(user)

    def login(self, name, code, client):
        self.auth.throttle("recovery-login:" + client)
        self.auth.throttle("recovery-account:" + token_hash(name))
        digest = code_digest(code)
        with self.store.connect() as connection:
            connection.execute("BEGIN IMMEDIATE")
            row = connection.execute(
                """SELECT o.* FROM operators o JOIN recovery_codes c ON c.operator_id=o.id
                WHERE o.name=? AND o.active=1 AND c.digest=? AND c.active=1 AND c.used=0""",
                (name, digest),
            ).fetchone()
            if row is None:
                raise PermissionError("Invalid or already used recovery code")
            user = dict(row)
            connection.execute(
                "UPDATE recovery_codes SET used=1 WHERE operator_id=? AND digest=?",
                (user["id"], digest),
            )
            # A recovered account revokes all old sessions. The new session can
            # repair credentials; it cannot authorize host mutations by itself.
            connection.execute(
                "UPDATE operators SET version=version+1 WHERE id=?", (user["id"],)
            )
            user["version"] += 1
            self.store.audit(connection, user["id"], "recovery_code.used", user["id"])
        return self.auth.new_session(user, verified=False, recovery=True)

    def reset_password(self, user, password):
        if not user.get("recovery"):
            raise PermissionError("Use an offline recovery code first")
        value = hash_password(password)
        with self.store.connect() as connection:
            connection.execute("BEGIN IMMEDIATE")
            self.auth.require_current(connection, user)
            connection.execute(
                "UPDATE operators SET password=?,version=version+1 WHERE id=?",
                (value, user["id"]),
            )
            self.store.audit(connection, user["id"], "password.recovered", user["id"])
        return self.auth.new_session(
            {**user, "version": user["version"] + 1}, verified=False, recovery=True
        )
