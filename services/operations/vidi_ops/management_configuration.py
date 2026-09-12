"""Positive configuration inventory for independent management and verification.

Only fixed input names are returned. Paths and credentials remain presence-only;
saved files never stand in for settings loaded by a running process.
"""

import json
import os
import stat
import time
from dataclasses import dataclass
from pathlib import Path

from cryptography.fernet import InvalidToken

from .configuration_observation import public_value, read_file

MANAGER_FILE = Path("/etc/vidi/operations.env")
VERIFIER_FILE = Path("/etc/vidi/backup-verifier.env")
VERIFIER_ASSETS = {
    "backup_decryption_identity": Path("/etc/vidi/backup-age.identity"),
    "backup_signature_public_key": Path("/etc/vidi/backup-signing.pub"),
}
LIMIT = 65536


@dataclass(frozen=True)
class Input:
    kind: str
    owner: str
    workflow: str
    restart: str
    dependencies: tuple[str, ...] = ()


MANAGER = {
    "OPS_ORIGIN": Input("origin", "manager", "origin_migration", "manager"),
    "OPS_DATABASE": Input("path", "manager", "management_recovery", "manager"),
    "OPS_STATIC_DIR": Input("path", "manager", "versioned_upgrade", "manager"),
}
EXECUTOR = {
    "origin": Input("origin", "executor", "host_registration", "executor"),
    "host_id": Input("identifier", "executor", "host_registration", "executor"),
    "token": Input(
        "secret", "executor", "host_registration", "executor", ("host_id", "origin")
    ),
    "role": Input("role", "executor", "host_registration", "executor"),
    "root": Input("path", "executor", "versioned_upgrade", "executor"),
    "state": Input("path", "executor", "management_recovery", "executor"),
}
VERIFIER = {
    "R2_BUCKET_NAME": Input(
        "identifier", "verifier", "provider_managed", "next_verification"
    ),
    "R2_ENDPOINT": Input("url", "verifier", "provider_managed", "next_verification"),
    "R2_ACCESS_KEY_ID": Input(
        "secret", "verifier", "credential_deferred", "next_verification"
    ),
    "R2_SECRET_ACCESS_KEY": Input(
        "secret", "verifier", "credential_deferred", "next_verification"
    ),
    "R2_PROVIDER": Input(
        "identifier", "verifier", "provider_managed", "next_verification"
    ),
    "R2_FORCE_PATH_STYLE": Input(
        "boolean", "verifier", "provider_managed", "next_verification"
    ),
    "BACKUP_R2_PREFIX": Input(
        "path", "verifier", "provider_managed", "next_verification"
    ),
    "BACKUP_VERIFY_PING_URL": Input(
        "secret", "verifier", "monitoring", "next_verification"
    ),
}
# These select the verifier's files and lifecycle. They are inherited by the
# one-shot service, not by its independent executor. Inventory their contract
# without pretending that the executor's environment establishes their values.
VERIFIER_SERVICE = {
    key: Input("path", "verifier_service", "versioned_upgrade", "next_verification")
    for key in (
        "BACKUP_VERIFY_STATE_DIR",
        "BACKUP_VERIFY_COMPOSE_FILE",
        "BACKUP_VERIFY_ENV_FILE",
        "VIDI_DEPLOYMENT_ENV_FILE",
        "BACKUP_AGE_IDENTITY_HOST_FILE",
        "BACKUP_SIGNING_PUBLIC_KEY_HOST_FILE",
    )
}
VERIFIER_IMAGE = {
    "VIDI_IMAGE_TAG": Input(
        "identifier", "verifier", "versioned_upgrade", "next_verification"
    ),
    "BACKUP_AGE_IDENTITY_FILE": Input(
        "path", "verifier", "versioned_upgrade", "next_verification"
    ),
    "BACKUP_SIGNING_PUBLIC_KEY_FILE": Input(
        "path", "verifier", "versioned_upgrade", "next_verification"
    ),
    "BACKUP_VERIFY_MATERIALIZE": Input(
        "boolean", "verifier", "versioned_upgrade", "next_verification"
    ),
    "RESTORE_POSTGRES_HOST": Input(
        "hostname", "verifier", "versioned_upgrade", "next_verification"
    ),
    "PGDATA": Input("path", "verifier", "versioned_upgrade", "next_verification"),
    "HOME": Input("path", "verifier", "versioned_upgrade", "next_verification"),
}


def file_metadata(path):
    if path is None:
        return {"status": "unobserved"}
    try:
        info = path.lstat()
        if not stat.S_ISREG(info.st_mode):
            return {"status": "unsupported"}
        return {
            "status": "present",
            "permissions": "unverified"
            if os.name != "posix"
            else "restricted"
            if not info.st_mode & 0o077
            else "shared",
        }
    except FileNotFoundError:
        return {"status": "absent"}
    except OSError:
        return {"status": "unavailable"}


def unique_object(pairs):
    result = {}
    for key, value in pairs:
        if key in result:
            raise ValueError("Duplicate configuration key")
        result[key] = value
    return result


def saved_file(path, *, json_file=False):
    metadata = file_metadata(path)
    if metadata["status"] != "present":
        return metadata, {}
    try:
        if path.stat().st_size > LIMIT:
            raise ValueError()
        fd = os.open(
            path,
            os.O_RDONLY | getattr(os, "O_NOFOLLOW", 0) | getattr(os, "O_NONBLOCK", 0),
        )
        with os.fdopen(fd, "rb") as source:
            if not stat.S_ISREG(os.fstat(source.fileno()).st_mode):
                raise ValueError()
            content = source.read(LIMIT + 1)
        if len(content) > LIMIT:
            raise ValueError()
        if json_file:
            values = json.loads(content, object_pairs_hook=unique_object)
            if not isinstance(values, dict):
                raise ValueError()
            entries = {
                key: {"status": "set", "raw": value} for key, value in values.items()
            }
        else:
            entries = read_file(content.decode("utf-8"))
        return metadata, entries
    except (OSError, ValueError, RecursionError):
        return {"status": "unavailable"}, {}


def project(kind, value):
    if value is None or value == "":
        return {"status": "absent"}
    if kind == "secret" and value is True:
        return {"status": "present"}
    if not isinstance(value, str) or len(value) > LIMIT:
        return {"status": "invalid"}
    if kind in {"secret", "path"}:
        return {"status": "present"}
    if kind == "role":
        clean = value if value in {"production", "verifier"} else None
    else:
        clean = public_value(kind, value)
    return (
        {"status": "set", "value": clean}
        if clean is not None
        else {"status": "invalid"}
    )


def rows(specs, entries, loaded, file_status, source):
    result = []
    for key, spec in specs.items():
        entry = entries.get(key)
        saved = {"status": file_status if file_status != "present" else "absent"}
        if entry:
            saved = (
                project(spec.kind, entry["raw"])
                if entry["status"] == "set"
                else {"status": entry["status"]}
            )
        current = (
            project(spec.kind, loaded[key])
            if key in loaded
            else {"status": "unobserved"}
        )
        comparison = "unknown"
        if "value" in saved and "value" in current:
            comparison = "same" if saved["value"] == current["value"] else "different"
        elif spec.kind == "path" and saved["status"] == current["status"] == "present":
            # Compare configured strings without exposing paths or reading their
            # targets. Different spellings do not establish different file data.
            comparison = "same" if entry["raw"] == loaded[key] else "different"
        result.append(
            {
                "key": key,
                "type": "protected" if spec.kind == "secret" else spec.kind,
                "owner": spec.owner,
                "source": source,
                "workflow": "deferred"
                if spec.workflow == "credential_deferred"
                else spec.workflow,
                "restart": spec.restart,
                "dependencies": list(spec.dependencies),
                "sensitive": spec.kind == "secret",
                "saved": saved,
                "loaded": current,
                "comparison": comparison,
            }
        )
    return result


def manager(store, origin, static_dir, vault, config_file=None):
    metadata, entries = saved_file(config_file)
    inputs = rows(
        MANAGER,
        entries,
        {
            "OPS_ORIGIN": origin,
            "OPS_DATABASE": store.path,
            "OPS_STATIC_DIR": str(static_dir) if static_dir is not None else None,
        },
        metadata["status"],
        "manager_file",
    )
    # These use their existing dashboard workflow. Their state is loaded directly
    # from the manager's private store, without returning provider credentials.
    settings = {
        "PUBLIC_PROBES": Input("integer", "manager", "monitoring", "none"),
        "OUTAGE_WEBHOOK": Input("secret", "manager", "monitoring", "none"),
    }
    values = {}
    try:
        probes = json.loads(vault.get("public_probes") or "[]")
        if isinstance(probes, list) and len(probes) <= 5:
            values["PUBLIC_PROBES"] = str(len(probes))
        values["OUTAGE_WEBHOOK"] = bool(vault.get("outage_webhook")) or None
    except (ValueError, TypeError, InvalidToken):
        pass
    stored = {key: {"status": "set", "raw": value} for key, value in values.items()}
    inputs.extend(rows(settings, stored, values, "unobserved", "manager_store"))
    return {
        "format": 1,
        "scope": "manager",
        "observed_at": time.time(),
        "inputs": inputs,
        "sources": [{"name": "manager_file", **metadata}],
        "assets": [
            {
                "name": "management_encryption_key",
                **file_metadata(Path(store.path).with_suffix(".key")),
            }
        ],
        "unrecognized_count": len(set(entries) - MANAGER.keys()),
    }


def executor(adapter):
    metadata, entries = saved_file(getattr(adapter, "input_file", None), json_file=True)
    loaded = {
        "role": adapter.role,
        "root": str(adapter.root),
        "state": str(adapter.state),
        **getattr(adapter, "loaded_inputs", {}),
    }
    inputs = rows(EXECUTOR, entries, loaded, metadata["status"], "executor_file")
    sources, assets = [{"name": "executor_file", **metadata}], []
    unknown = len(set(entries) - EXECUTOR.keys())
    if adapter.role == "verifier":
        metadata, entries = saved_file(VERIFIER_FILE)
        inputs.extend(
            rows(VERIFIER, entries, {}, metadata["status"], "standard_verifier_file")
        )
        inputs.extend(rows(VERIFIER_SERVICE, {}, {}, "unobserved", "verifier_service"))
        inputs.extend(rows(VERIFIER_IMAGE, {}, {}, "unobserved", "verifier_image"))
        sources.append({"name": "standard_verifier_file", **metadata})
        assets.extend(
            {"name": key, **file_metadata(path)}
            for key, path in VERIFIER_ASSETS.items()
        )
        unknown += len(set(entries) - VERIFIER.keys())
    return {
        "format": 1,
        "scope": adapter.role,
        "observed_at": time.time(),
        "inputs": inputs,
        "sources": sources,
        "assets": assets,
        "unrecognized_count": unknown,
    }
