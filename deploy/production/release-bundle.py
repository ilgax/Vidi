#!/usr/bin/env python3
"""Package and atomically activate the bounded production deployment bundle.

The protected release workflow supplies the archive digest. The host additionally
checks that digest and every file before touching its active bundle. Independent
artifact provenance verification is a separate release eligibility requirement.
"""

import argparse
import hashlib
import io
import json
import os
import re
import subprocess
import tarfile
import tempfile
import time
from contextlib import ExitStack, contextmanager
from pathlib import Path

FILES = (
    "docker-compose.yml",
    "deploy/relay-grants.sql",
    "deploy/operations-lock.sh",
    "deploy/production/deploy.sh",
    "deploy/production/release-bundle.py",
    "deploy/production/backup-receipt.py",
    "deploy/production/finalize-android-release.sh",
    "deploy/production/android-version-code.sh",
    "deploy/postgres/pg_hba.conf",
    "deploy/sync-proxy-certificates.sh",
    "deploy/sync-relay-certificates.sh",
    "deploy/relay-tls-generation.sh",
    "deploy/certbot-renewal-pre-hook.sh",
    "deploy/certbot-renewal-hook.sh",
    "deploy/certbot-renewal-post-hook.sh",
)
# Files earlier releases shipped and later ones dropped. New bundles never
# contain them, but a saved older bundle that does must stay a valid rollback
# target (Relay ran as its own Compose project before joining the base file).
LEGACY_FILES = ("deploy/relay.compose.yml",)
MAX_FILE = 2 * 1024 * 1024
MAX_ARCHIVE = 20 * 1024 * 1024
TAG = re.compile(r"v[0-9]+\.[0-9]+\.[0-9]+\Z")
SHA = re.compile(r"[a-f0-9]{64}\Z")
IDENTITY = re.compile(r"(?:bootstrap-)?[a-f0-9]{64}\Z")
HISTORY_LIMIT = 100


def sha(data):
    return hashlib.sha256(data).hexdigest()


def encoded(value):
    return json.dumps(value, sort_keys=True, separators=(",", ":")).encode()


def atomic(path, data, mode=0o600):
    path.parent.mkdir(parents=True, exist_ok=True)
    descriptor, name = tempfile.mkstemp(prefix=".bundle-", dir=path.parent)
    try:
        with os.fdopen(descriptor, "wb") as handle:
            if os.name == "posix":
                os.fchmod(handle.fileno(), mode)
            handle.write(data)
            handle.flush()
            os.fsync(handle.fileno())
        os.replace(name, path)
        sync_directory(path.parent)
    finally:
        if os.path.exists(name):
            os.unlink(name)


def sync_directory(path):
    if os.name == "posix":
        descriptor = os.open(path, os.O_RDONLY | os.O_DIRECTORY)
        try:
            os.fsync(descriptor)
        finally:
            os.close(descriptor)


def safe_parent(root, name):
    destination = root / name
    for directory in destination.parents:
        if directory == root:
            break
        if directory.is_symlink():
            raise ValueError("Bundle parent must not be a symbolic link")
    if destination.is_symlink():
        raise ValueError("Bundle contents must not contain symbolic links")
    return destination


def pack(source, output, release, commit):
    if not TAG.fullmatch(release) or not re.fullmatch(r"[a-f0-9]{40}", commit):
        raise ValueError("An immutable release and full Git commit are required")
    files = {}
    for name in FILES:
        path = safe_parent(source, name)
        if path.stat().st_size > MAX_FILE:
            raise ValueError("Bundle file exceeds its size limit")
        files[name] = path.read_bytes()
    manifest = {
        "format": 1,
        "release": release,
        "commit": commit,
        "files": {name: sha(data) for name, data in files.items()},
    }
    output.parent.mkdir(parents=True, exist_ok=True)
    with tarfile.open(output, "w") as archive:
        for name, data in {**files, "manifest.json": encoded(manifest)}.items():
            info = tarfile.TarInfo(name)
            info.size, info.mode, info.mtime = len(data), 0o644, 0
            archive.addfile(info, io.BytesIO(data))
    return sha(output.read_bytes())


def verify(path, expected, release):
    if not SHA.fullmatch(expected) or not TAG.fullmatch(release):
        raise ValueError("Invalid release identity")
    with path.open("rb") as handle:
        data = handle.read(MAX_ARCHIVE + 1)
    if len(data) > MAX_ARCHIVE or sha(data) != expected:
        raise ValueError("Deployment archive checksum does not match")
    files = {}
    with tarfile.open(fileobj=io.BytesIO(data), mode="r:") as archive:
        for member in archive:
            if (
                member.name not in (*FILES, "manifest.json")
                or member.name in files
                or not member.isfile()
                or member.size > MAX_FILE
            ):
                raise ValueError("Archive contains an unsupported entry")
            stream = archive.extractfile(member)
            files[member.name] = stream.read(MAX_FILE + 1)
    if set(files) != {*FILES, "manifest.json"}:
        raise ValueError("Deployment archive is incomplete")
    manifest = json.loads(files.pop("manifest.json"))
    if (
        set(manifest) != {"format", "release", "commit", "files"}
        or manifest["format"] != 1
        or manifest["release"] != release
        or not re.fullmatch(r"[a-f0-9]{40}", manifest["commit"])
        or manifest["files"] != {name: sha(value) for name, value in files.items()}
    ):
        raise ValueError("Deployment manifest does not match its files")
    return manifest, files


def materialize(bundles, identity, manifest, files):
    target = safe_parent(bundles, identity)
    target.mkdir(exist_ok=True)
    marker = target / "manifest.json"
    if marker.exists() and marker.read_bytes() != encoded(manifest):
        raise ValueError("An immutable bundle identity was reused")
    for name, data in files.items():
        destination = safe_parent(target, name)
        if (
            not destination.exists()
            or destination.read_bytes() != data
            or (os.name == "posix" and destination.stat().st_mode & 0o777 != 0o644)
        ):
            # These explicitly allowlisted files are public runtime code/config,
            # including pg_hba.conf read by the unprivileged PostgreSQL container.
            atomic(destination, data, mode=0o644)
    atomic(marker, encoded(manifest))
    return target


def switch_link(path, target):
    path.parent.mkdir(parents=True, exist_ok=True)
    name = path.parent / (".link-" + os.urandom(8).hex())
    try:
        os.symlink(os.path.relpath(target, path.parent), name)
        os.replace(name, path)
        sync_directory(path.parent)
    finally:
        if name.is_symlink():
            name.unlink()


@contextmanager
def locks(state):
    import fcntl

    with ExitStack() as stack:
        descriptors = []
        for variable, name in (
            ("VIDI_OPERATIONS_LOCK_FD", "operations.lock"),
            ("VIDI_DEPLOYMENT_LOCK_FD", "production-deploy.lock"),
        ):
            path = safe_parent(state, name)
            inherited = os.environ.get(variable)
            if inherited is not None:
                descriptor = int(inherited)
                if descriptor < 3 or not os.path.samestat(
                    os.fstat(descriptor), path.stat()
                ):
                    raise ValueError("Invalid inherited deployment lock")
                handle = stack.enter_context(os.fdopen(os.dup(descriptor), "a"))
            else:
                handle = stack.enter_context(path.open("a"))
            # Keep both existing lock inodes throughout activation and deployment.
            fcntl.flock(handle, fcntl.LOCK_EX | fcntl.LOCK_NB)
            descriptors.append(handle.fileno())
        # Block bundle activation before changing pointers while a host reboot
        # or update owns durable maintenance admission. The marker outlives flock.
        owner_path = state / "maintenance-owner"
        if owner_path.exists() or owner_path.is_symlink():
            if (
                owner_path.is_symlink()
                or not owner_path.is_file()
                or owner_path.stat().st_size > 33
            ):
                raise ValueError("Invalid maintenance owner record")
            owner = owner_path.read_text().strip()
            if (
                not re.fullmatch(r"[a-f0-9]{32}", owner)
                or os.environ.get("VIDI_MAINTENANCE_ID") != owner
                or not os.environ.get("VIDI_OPERATIONS_LOCK_FD")
            ):
                raise ValueError("Host maintenance requires recovery before deployment")
        yield descriptors


def active_bundle(state, name="current-bundle"):
    link = state / name
    if not link.is_symlink():
        if link.exists():
            raise ValueError("Active bundle pointer is not a symbolic link")
        return None
    target = link.resolve(strict=True)
    if (
        target.parent != state / "bundles"
        or not IDENTITY.fullmatch(target.name)
        or not (target / "manifest.json").is_file()
    ):
        raise ValueError("Active bundle pointer is invalid")
    return target


def read_record(path):
    with safe_parent(path.parent, path.name).open("rb") as handle:
        data = handle.read(16385)
    if len(data) > 16384:
        raise ValueError("Deployment record exceeds its size limit")
    record = json.loads(data)
    if not isinstance(record, dict):
        raise TypeError("Invalid deployment record")
    return record


def verify_materialized(target):
    manifest = read_record(target / "manifest.json")
    declared = manifest.get("files")
    legacy = [
        name for name in LEGACY_FILES if isinstance(declared, dict) and name in declared
    ]
    files = {}
    for name in (*FILES, *legacy):
        with safe_parent(target, name).open("rb") as handle:
            data = handle.read(MAX_FILE + 1)
        if len(data) > MAX_FILE:
            raise ValueError("Saved bundle exceeds its size limit")
        files[name] = sha(data)
    if (
        set(manifest) != {"format", "release", "commit", "files"}
        or manifest["format"] != 1
        or manifest["files"] != files
        or not TAG.fullmatch(manifest["release"] or "")
        or (
            manifest["commit"] is not None
            and not re.fullmatch(r"[a-f0-9]{40}", manifest["commit"])
        )
    ):
        raise ValueError("Saved bundle is damaged or has no release identity")
    return manifest


def save_attempt(state, receipt):
    # Each attempt has one stable history entry, updated at every durable stage.
    # Keep the last success independently even after it ages out of recent history.
    filename = str(int(receipt["started_at"] * 1_000_000_000)) + ".json"
    history = safe_parent(state, "bundle-history")
    atomic(safe_parent(history, filename), encoded(receipt))
    atomic(state / "bundle-attempt.json", encoded(receipt))
    if receipt["status"] == "succeeded":
        atomic(state / "bundle-last-success.json", encoded(receipt))
    entries = sorted(
        (
            path
            for path in history.iterdir()
            if re.fullmatch(r"[0-9]{1,24}\.json", path.name)
        ),
        key=lambda path: int(path.stem),
        reverse=True,
    )
    for path in entries[HISTORY_LIMIT:]:
        safe_parent(history, path.name).unlink()
    sync_directory(history)


def finish_attempt(state, receipt, code):
    current = active_bundle(state)
    receipt.update(
        status="succeeded" if code == 0 else "failed",
        exit_code=code,
        finished_at=time.time(),
        active_bundle=current.name if current else None,
    )
    backup_path = state / "predeploy-backup.json"
    if backup_path.exists():
        backup = read_record(backup_path)
        # Never attach an earlier deployment's backup to a failed preparation.
        if (
            isinstance(backup.get("completed_at"), int)
            and backup["completed_at"] >= int(receipt["started_at"])
            and backup.get("release")
            == (receipt["release"] if receipt.get("initial_recovery") else receipt["previous_release"])
        ):
            receipt["backup"] = backup
    save_attempt(state, receipt)


def run_deployment(root, descriptors, release, bundle=None, recovering=False, initial_bundle=None):
    env = dict(
        os.environ,
        VIDI_OPERATIONS_LOCK_FD=str(descriptors[0]),
        VIDI_DEPLOYMENT_LOCK_FD=str(descriptors[1]),
    )
    # A recovered migration may already have changed the schema. Do not infer an
    # automatic downgrade target from its live revision and the old release tag.
    env.pop("VIDI_BUNDLE_DIGEST", None)
    env.pop("VIDI_RECONCILING_INTERRUPTED", None)
    env.pop("VIDI_INITIAL_RECOVERY_BUNDLE", None)
    if bundle:
        env["VIDI_BUNDLE_DIGEST"] = bundle
    if recovering:
        env["VIDI_RECONCILING_INTERRUPTED"] = "1"
    if initial_bundle:
        env["VIDI_INITIAL_RECOVERY_BUNDLE"] = initial_bundle
    return subprocess.run(
        ["bash", "deploy/production/deploy.sh", release],
        cwd=root,
        env=env,
        pass_fds=descriptors,
        check=False,
    ).returncode


def verify_runtime(root, release, expected_bundle):
    """Verify recoverable runtime bytes before admitting host interruption."""
    if (
        os.name != "posix"
        or not TAG.fullmatch(release)
        or not SHA.fullmatch(expected_bundle)
    ):
        raise ValueError("Invalid runtime verification request")
    root = root.resolve(strict=True)
    state = safe_parent(root, ".deploy")
    with locks(state):
        current = active_bundle(state)
        if current is None or current.name != expected_bundle:
            raise ValueError("Current runtime bundle changed")
        manifest = verify_materialized(current)
        if (
            manifest["release"] != release
            or (state / "active-release").read_text().strip() != release
        ):
            raise ValueError("Active runtime release changed")
        for name in FILES:
            destination = root / name
            expected = os.path.relpath(
                state / "current-bundle" / name, destination.parent
            )
            if not destination.is_symlink() or os.readlink(destination) != expected:
                raise ValueError("Runtime files do not use the saved bundle")


def reconcile(root):
    """Resume the locally recorded target or reapply the consistent active bundle."""
    if os.name != "posix":
        raise ValueError("Bundle reconciliation requires Linux")
    root = root.resolve(strict=True)
    state = safe_parent(root, ".deploy")
    with locks(state) as descriptors:
        current = active_bundle(state)
        if current is None:
            raise ValueError("No saved release bundle to reconcile")
        active_path = state / "active-release"
        active = active_path.read_text().strip() if active_path.exists() else None
        if active is not None and not TAG.fullmatch(active):
            raise ValueError("No active release identity")
        attempt_path = state / "bundle-attempt.json"
        attempt = read_record(attempt_path) if attempt_path.exists() else {}
        marker = state / "recovery-required"
        interrupted = attempt.get("status") in {
            "activating",
            "deploying",
            "interrupted",
        }
        recovering = interrupted or marker.exists()
        if active is None and (
            not recovering or "previous_release" not in attempt or attempt["previous_release"] is not None
            or (state / "bundle-last-success.json").exists()
        ):
            raise ValueError("Missing active release is not a recorded initial deployment")
        candidate = current
        if recovering:
            identity, release = attempt.get("bundle", ""), attempt.get("release", "")
            if (
                not (SHA if active is None else IDENTITY).fullmatch(identity)
                or not TAG.fullmatch(release)
                or active not in {release, attempt.get("previous_release")}
            ):
                raise ValueError("Interrupted deployment has no matching local target")
            if marker.exists() and marker.read_text().strip() != release:
                raise ValueError(
                    "Recovery marker does not match the deployment attempt"
                )
            candidate = safe_parent(state / "bundles", identity)
        manifest = verify_materialized(candidate)
        release = manifest["release"]
        if (recovering and release != attempt["release"]) or (
            not recovering and release != active
        ):
            raise ValueError("Bundle and active release identities disagree")
        for name in FILES:
            destination = root / name
            expected = os.path.relpath(
                state / "current-bundle" / name, destination.parent
            )
            if not destination.is_symlink() or os.readlink(destination) != expected:
                raise ValueError("Runtime files do not use the saved bundle")
        if interrupted:
            attempt.update(
                status="interrupted",
                finished_at=time.time(),
                active_bundle=current.name,
            )
            save_attempt(state, attempt)
        receipt = {
            "release": release,
            "commit": manifest["commit"],
            "bundle": candidate.name,
            "previous_release": active,
            "started_at": time.time(),
            "status": "activating",
            "kind": "reconcile",
            "resumes_started_at": attempt.get("started_at") if recovering else None,
        }
        if active is None:
            receipt["initial_recovery"] = True
        save_attempt(state, receipt)
        if recovering:
            atomic(marker, (release + "\n").encode())
        switch_link(state / "current-bundle", candidate)
        receipt["status"] = "deploying"
        save_attempt(state, receipt)
        # Same-release repair and roll-forward recovery never use the preceding
        # bundle as an inferred rollback target. All ordered deployment gates run.
        code = run_deployment(
            root, descriptors, release, recovering=True,
            initial_bundle=candidate.name if active is None else None,
        )
        finish_attempt(state, receipt, code)
        return code


def initial_database(root, release, expected_bundle, *, record=False):
    """Bind first-install admission to the retained target, never a missing marker.

    The deployment script records this only after its read-only empty-database
    proof. Recovery uses it to require a fresh physical backup of any data that
    the first attempt has since initialized. It never authorizes skipping backup.
    """
    if not TAG.fullmatch(release) or not SHA.fullmatch(expected_bundle):
        raise ValueError("Invalid initial deployment identity")
    root = root.resolve(strict=True)
    state = safe_parent(root, ".deploy")
    if not all(os.environ.get(key) for key in ("VIDI_OPERATIONS_LOCK_FD", "VIDI_DEPLOYMENT_LOCK_FD")):
        raise ValueError("Initial database admission requires the deployment locks")
    with locks(state):
        attempt = read_record(state / "bundle-attempt.json")
        current = active_bundle(state)
        if (
            (state / "active-release").exists()
            or (state / "bundle-last-success.json").exists()
            or attempt.get("status") != "deploying"
            or "previous_release" not in attempt
            or attempt["previous_release"] is not None
            or attempt.get("release") != release
            or attempt.get("bundle") != expected_bundle
            or current is None or current.name != expected_bundle
            or verify_materialized(current)["release"] != release
        ):
            raise ValueError("Initial database admission does not match the deployment")
        expected = {"format": 1, "release": release, "bundle": expected_bundle, "empty_database_verified": True}
        path = safe_parent(state, "initial-deployment.json")
        if path.exists():
            if read_record(path) != expected:
                raise ValueError("Initial database admission changed identity")
        elif record:
            atomic(path, encoded(expected))
        else:
            raise ValueError("No retained empty-database admission for this target")


def rollback_files(root, release, expected_bundle):
    """Restore the preceding files inside an already locked, failed cutover."""
    import fcntl

    root = root.resolve(strict=True)
    state = safe_parent(root, ".deploy")
    if not TAG.fullmatch(release) or not SHA.fullmatch(expected_bundle):
        raise ValueError("Invalid rollback identity")
    for variable, name in (
        ("VIDI_OPERATIONS_LOCK_FD", "operations.lock"),
        ("VIDI_DEPLOYMENT_LOCK_FD", "production-deploy.lock"),
    ):
        descriptor = int(os.environ.get(variable, "-1"))
        if descriptor < 3 or not os.path.samestat(
            os.fstat(descriptor), safe_parent(state, name).stat()
        ):
            raise ValueError("Rollback requires inherited deployment locks")
        fcntl.flock(descriptor, fcntl.LOCK_EX | fcntl.LOCK_NB)
    current = active_bundle(state)
    previous = active_bundle(state, "previous-bundle")
    if current is None or previous is None or current.name != expected_bundle:
        raise ValueError("Active bundle changed before rollback")
    attempt = json.loads((state / "bundle-attempt.json").read_bytes())
    if (
        attempt.get("status") != "deploying"
        or attempt.get("bundle") != expected_bundle
        or attempt.get("previous_release") != release
        or (state / "recovery-required").read_text().strip() != attempt.get("release")
    ):
        raise ValueError("Rollback does not match the in-progress cutover")
    manifest_path = safe_parent(previous, "manifest.json")
    manifest = json.loads(manifest_path.read_bytes())
    previous_files = manifest.get("files")
    if not isinstance(previous_files, dict) or not previous_files:
        raise ValueError("Previous bundle has no file manifest")
    files = {}
    for name in previous_files:
        # Validate exactly what the preceding bundle declared. A release that
        # predates a newly added bundle file (for example the Relay certificate
        # helper) must still be a valid rollback target.
        if name not in FILES and name not in LEGACY_FILES:
            raise ValueError("Previous bundle contains an unsupported entry")
        with safe_parent(previous, name).open("rb") as handle:
            data = handle.read(MAX_FILE + 1)
        if len(data) > MAX_FILE:
            raise ValueError("Previous bundle exceeds its size limit")
        files[name] = sha(data)
    if manifest.get("release") != release or previous_files != files:
        raise ValueError("Previous bundle is damaged or belongs to another release")
    switch_link(state / "current-bundle", previous)


def activate(root, archive, digest, release, expected_release=None):
    if os.name != "posix":
        raise ValueError("Bundle activation requires Linux")
    root = root.resolve(strict=True)
    if root == Path("/") or not (root / ".env").is_file():
        raise ValueError("A provisioned Vidi runtime is required")
    manifest, files = verify(archive, digest, release)
    state = safe_parent(root, ".deploy")
    state.mkdir(exist_ok=True)
    bundles = safe_parent(state, "bundles")
    bundles.mkdir(exist_ok=True)
    with locks(state) as descriptors:
        active = (
            (state / "active-release").read_text().strip()
            if (state / "active-release").exists()
            else None
        )
        if expected_release is not None and active != expected_release:
            raise ValueError("The active release changed since confirmation")
        attempt_path = state / "bundle-attempt.json"
        if (state / "recovery-required").exists() or (
            attempt_path.exists()
            and read_record(attempt_path).get("status")
            in {"activating", "deploying", "interrupted"}
        ):
            raise ValueError(
                "Reconcile the interrupted deployment before activating another bundle"
            )
        candidate = materialize(bundles, digest, manifest, files)
        previous = active_bundle(state)
        if previous is None:
            # Bootstrap links against a snapshot of the current files first.
            # An interruption during this conversion still serves those same bytes.
            before = {
                name: safe_parent(root, name).read_bytes()
                if (root / name).is_file()
                else files[name]
                for name in FILES
            }
            prior = {
                "format": 1,
                "release": active,
                "commit": None,
                "files": {name: sha(data) for name, data in before.items()},
            }
            previous = materialize(
                bundles, "bootstrap-" + sha(encoded(prior)), prior, before
            )
            switch_link(state / "current-bundle", previous)
        for name in FILES:
            destination = root / name
            expected = state / "current-bundle" / name
            if destination.is_symlink():
                if os.readlink(destination) != os.path.relpath(
                    expected, destination.parent
                ):
                    raise ValueError("Unexpected runtime symbolic link")
            else:
                # A resumed first conversion must still match the saved snapshot.
                if (
                    destination.exists()
                    and destination.read_bytes() != (previous / name).read_bytes()
                ):
                    raise ValueError("Runtime file changed during bundle conversion")
                safe_parent(root, name)
                switch_link(destination, expected)
        receipt = {
            "release": release,
            "commit": manifest["commit"],
            "bundle": digest,
            "previous_release": active,
            "started_at": time.time(),
            "status": "activating",
            "kind": "deploy",
        }
        save_attempt(state, receipt)
        switch_link(state / "previous-bundle", previous)
        switch_link(state / "current-bundle", candidate)
        receipt["status"] = "deploying"
        save_attempt(state, receipt)
        code = run_deployment(root, descriptors, release, bundle=digest)
        if code and not (state / "recovery-required").exists():
            switch_link(state / "current-bundle", previous)
        finish_attempt(state, receipt, code)
        return code


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    commands = parser.add_subparsers(dest="command", required=True)
    build = commands.add_parser("pack")
    build.add_argument("--source", type=Path, required=True)
    build.add_argument("--output", type=Path, required=True)
    build.add_argument("--release", required=True)
    build.add_argument("--commit", required=True)
    apply = commands.add_parser("activate")
    apply.add_argument("--root", type=Path, required=True)
    apply.add_argument("--archive", type=Path, required=True)
    apply.add_argument("--digest", required=True)
    apply.add_argument("--release", required=True)
    apply.add_argument("--expected-release")
    rollback = commands.add_parser("rollback-files")
    rollback.add_argument("--root", type=Path, required=True)
    rollback.add_argument("--release", required=True)
    rollback.add_argument("--expected-bundle", required=True)
    repair = commands.add_parser("reconcile")
    repair.add_argument("--root", type=Path, required=True)
    verify = commands.add_parser("verify-runtime")
    verify.add_argument("--root", type=Path, required=True)
    verify.add_argument("--release", required=True)
    verify.add_argument("--expected-bundle", required=True)
    initial = commands.add_parser("initial-database")
    initial.add_argument("--root", type=Path, required=True)
    initial.add_argument("--release", required=True)
    initial.add_argument("--expected-bundle", required=True)
    initial.add_argument("--record", action="store_true")
    arguments = parser.parse_args()
    if arguments.command == "pack":
        print(
            pack(
                arguments.source, arguments.output, arguments.release, arguments.commit
            )
        )
        return 0
    if arguments.command == "rollback-files":
        rollback_files(arguments.root, arguments.release, arguments.expected_bundle)
        return 0
    if arguments.command == "reconcile":
        return reconcile(arguments.root)
    if arguments.command == "verify-runtime":
        verify_runtime(arguments.root, arguments.release, arguments.expected_bundle)
        return 0
    if arguments.command == "initial-database":
        initial_database(arguments.root, arguments.release, arguments.expected_bundle, record=arguments.record)
        return 0
    return activate(
        arguments.root,
        arguments.archive,
        arguments.digest,
        arguments.release,
        arguments.expected_release,
    )


if __name__ == "__main__":
    try:
        raise SystemExit(main())
    except (ValueError, OSError, KeyError, TypeError, tarfile.TarError) as error:
        raise SystemExit(
            "Deployment bundle rejected; active host state must be inspected before retry"
            f" ({type(error).__name__}: {error})"
        ) from None
