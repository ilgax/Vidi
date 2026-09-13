"""Bounded, positive-schema observations of local deployment receipts only."""

import json
import os
import re
from contextlib import contextmanager
from pathlib import Path
from typing import Annotated, Literal

from pydantic import Field, model_validator

from .backup_reporting import Record, Schema
from .contracts import SNAPSHOT_KEY

Release = Annotated[str, Field(max_length=80, pattern=r"^v[0-9]+\.[0-9]+\.[0-9]+$")]
Identity = Annotated[str, Field(pattern=r"^(?:bootstrap-)?[a-f0-9]{64}$")]
Commit = Annotated[str, Field(pattern=r"^[a-f0-9]{40}$")]


class Bundle(Record):
    identity: Identity
    # Observation serialization omits unknown metadata, including bootstrap data.
    release: Release | None = None
    commit: Commit | None = None


class Backup(Record):
    format: Literal[1]
    snapshot_key: str = Field(max_length=300)
    snapshot_created_at: str = Field(
        pattern=r"^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}Z$"
    )
    completed_at: int = Field(ge=0)
    release: Release
    schema_metadata: Schema = Field(alias="schema")
    physical_backup_checks: Literal["passed"]
    ciphertext_checks: Literal["passed"]
    signature_checks: Literal["passed"]
    initial_deployment_bundle: Annotated[str, Field(pattern=r"^[a-f0-9]{64}$")] | None = None

    @model_validator(mode="after")
    def snapshot(self):
        if not SNAPSHOT_KEY.fullmatch(self.snapshot_key):
            raise ValueError("Invalid snapshot identity")
        return self


class Attempt(Record):
    release: Release
    commit: Commit | None = None
    bundle: Identity
    previous_release: Release | None = None
    started_at: float = Field(ge=0)
    status: Literal["activating", "deploying", "succeeded", "failed", "interrupted"]
    kind: Literal["deploy", "reconcile"] = "deploy"
    resumes_started_at: float | None = Field(default=None, ge=0)
    initial_recovery: Literal[True] | None = None
    finished_at: float | None = Field(default=None, ge=0)
    exit_code: int | None = Field(default=None, ge=-255, le=255)
    active_bundle: Identity | None = None
    backup: Backup | None = None

    @model_validator(mode="after")
    def outcome(self):
        if self.initial_recovery and (self.kind != "reconcile" or self.previous_release is not None):
            raise ValueError("Initial recovery cannot have a preceding release")
        if self.status in {"activating", "deploying"}:
            if self.finished_at is not None or self.exit_code is not None:
                raise ValueError("Running deployment has a completed outcome")
        elif self.finished_at is None or self.finished_at < self.started_at:
            raise ValueError("Completed attempt needs a valid timestamp")
        if self.status == "succeeded" and (
            self.exit_code != 0 or self.active_bundle != self.bundle
        ):
            raise ValueError("Successful deployment must identify its active bundle")
        if self.status == "failed" and self.exit_code in {0, None}:
            raise ValueError("Failed deployment needs its exit code")
        if self.backup and (
            self.backup.release != (self.release if self.initial_recovery else self.previous_release)
            or self.backup.completed_at < int(self.started_at)
        ):
            raise ValueError("Backup does not belong to this deployment")
        if self.backup:
            if self.initial_recovery:
                if (
                    self.backup.initial_deployment_bundle != self.bundle
                    or self.backup.schema_metadata.model_dump(by_alias=True)
                    != {"alembic": "initial-provisioning", "nanomdm": "initial-provisioning"}
                ):
                    raise ValueError("Initial backup does not match its recovery target")
            elif self.backup.initial_deployment_bundle is not None:
                raise ValueError("Initial backup requires an initial recovery")
        return self


class Releases(Record):
    available: bool
    state: Literal[
        "idle",
        "running",
        "interrupted",
        "recovery_required",
        "inconsistent",
        "unavailable",
    ]
    current: Bundle | None = None
    previous: Bundle | None = None
    latest: Attempt | None = None
    last_success: Attempt | None = None
    history: list[Attempt] = Field(default_factory=list, max_length=20)


def record(path: Path):
    if path.is_symlink():
        raise ValueError("Deployment record is not a regular file")
    with path.open("rb") as handle:
        data = handle.read(16385)
    if len(data) > 16384:
        raise ValueError("Deployment record exceeds its size limit")
    return json.loads(data)


def bundle(state, name):
    link = state / name
    if not link.is_symlink():
        if link.exists():
            raise ValueError("Invalid deployment pointer")
        return None
    target = link.resolve(strict=True)
    if target.parent != state / "bundles":
        raise ValueError("Deployment pointer leaves the bundle store")
    manifest = record(target / "manifest.json")
    return Bundle(
        identity=target.name, release=manifest["release"], commit=manifest["commit"]
    )


@contextmanager
def observation_lock(state):
    if os.name != "posix":
        raise OSError("Deployment lock observation requires Linux")
    import fcntl

    path = state / "production-deploy.lock"
    if path.is_symlink():
        raise ValueError("Invalid deployment lock")
    with path.open("a") as handle:
        try:
            fcntl.flock(handle, fcntl.LOCK_SH | fcntl.LOCK_NB)
        except BlockingIOError:
            yield False
        else:
            yield True


def read_releases(root: Path) -> dict:
    state = root / ".deploy"
    try:
        if state.is_symlink() or (state / "bundles").is_symlink():
            raise ValueError("Deployment store is not a local directory")
        with observation_lock(state) as stable:
            # Do not report a mixture of pointers/receipts while the writer owns
            # its lock. Previously stored observations remain timestamped in Ops.
            if not stable:
                return {"available": True, "state": "running"}
            current = bundle(state, "current-bundle")
            previous = bundle(state, "previous-bundle")
            latest_path = state / "bundle-attempt.json"
            latest = (
                Attempt.model_validate(record(latest_path))
                if latest_path.exists()
                else None
            )
            success_path = state / "bundle-last-success.json"
            last_success = (
                Attempt.model_validate(record(success_path))
                if success_path.exists()
                else None
            )
            if last_success and last_success.status != "succeeded":
                raise ValueError("Invalid last successful deployment")
            history_path = state / "bundle-history"
            if history_path.is_symlink():
                raise ValueError("Invalid deployment history directory")
            entries = []
            if history_path.exists():
                # Fail closed on an unbounded directory from an older writer.
                for path in history_path.iterdir():
                    if len(entries) >= 200:
                        raise ValueError("Deployment history requires retention")
                    if re.fullmatch(r"[0-9]{1,24}\.json", path.name):
                        entries.append(path)
            history = [
                Attempt.model_validate(record(path))
                for path in sorted(
                    entries, key=lambda path: int(path.stem), reverse=True
                )[:20]
            ]
            active_path = state / "active-release"
            active = active_path.read_text().strip() if active_path.exists() else None
            status = "idle"
            if (state / "recovery-required").exists():
                status = "recovery_required"
            elif latest and latest.status in {"activating", "deploying", "interrupted"}:
                status = "interrupted"
            elif current and current.release != active:
                status = "inconsistent"
            if current is None and latest is None:
                status = "unavailable"
            return Releases(
                available=status != "unavailable",
                state=status,
                current=current,
                previous=previous,
                latest=latest,
                last_success=last_success,
                history=history,
            ).model_dump(by_alias=True, exclude_none=True)
    except (OSError, ValueError, KeyError, TypeError):
        return {"available": False, "state": "unavailable"}
