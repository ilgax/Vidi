"""Encrypted provider credentials. APIs expose metadata, never stored values."""

import os
from pathlib import Path

from cryptography.fernet import Fernet


class Vault:
    def __init__(self, store):
        self.store = store
        key_path = Path(store.path).with_suffix(".key")
        if not key_path.exists():
            with store.connect() as connection:
                if connection.execute("SELECT count(*) FROM secrets").fetchone()[0]:
                    raise ValueError("Restore the existing management encryption key")
            try:
                fd = os.open(key_path, os.O_WRONLY | os.O_CREAT | os.O_EXCL, 0o600)
                with os.fdopen(fd, "wb") as target:
                    target.write(Fernet.generate_key())
                    target.flush()
                    os.fsync(target.fileno())
            except FileExistsError:
                pass
        self.cipher = Fernet(key_path.read_bytes())

    def put(self, name, value, actor):
        with self.store.connect() as connection:
            connection.execute(
                "INSERT OR REPLACE INTO secrets VALUES(?,?,?)",
                (
                    name,
                    self.cipher.encrypt(value.encode()).decode(),
                    self.store.clock(),
                ),
            )
            self.store.audit(connection, actor, "integration.updated", name)

    def get(self, name):
        with self.store.connect() as connection:
            row = connection.execute(
                "SELECT value FROM secrets WHERE name=?", (name,)
            ).fetchone()
        return self.cipher.decrypt(row[0].encode()).decode() if row else None

    def metadata(self):
        with self.store.connect() as connection:
            return [
                {"name": row["name"], "configured": True, "updated": row["updated"]}
                for row in connection.execute(
                    "SELECT name,updated FROM secrets ORDER BY name"
                )
            ]
