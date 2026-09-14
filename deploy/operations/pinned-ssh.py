#!/usr/bin/env python3
"""Operations release transport: select only the independently pinned host key."""

import argparse
import base64
import hashlib
import os
import re
import shlex
import subprocess
import sys
import tempfile
from pathlib import Path

ALGORITHMS = {
    "ssh-ed25519": "ssh-ed25519",
    "ecdsa-sha2-nistp256": "ecdsa-sha2-nistp256",
    "ecdsa-sha2-nistp384": "ecdsa-sha2-nistp384",
    "ecdsa-sha2-nistp521": "ecdsa-sha2-nistp521",
    "ssh-rsa": "rsa-sha2-512,rsa-sha2-256",
}


def select_key(scan, expected):
    if not re.fullmatch(r"SHA256:[A-Za-z0-9+/]{43}", expected):
        raise ValueError("An exact SSH SHA-256 fingerprint is required")
    if len(scan) > 65536:
        raise ValueError("Host-key response exceeds its limit")
    matches = set()
    for line in scan.splitlines():
        fields = line.split()
        if len(fields) != 3 or fields[1] not in ALGORITHMS:
            continue
        try:
            blob = base64.b64decode(fields[2], validate=True)
            length = int.from_bytes(blob[:4], "big")
            if blob[4 : 4 + length] != fields[1].encode():
                continue
        except ValueError:
            continue
        digest = "SHA256:" + base64.b64encode(
            hashlib.sha256(blob).digest()
        ).decode().rstrip("=")
        if digest == expected:
            matches.add((fields[1], fields[2]))
    if len(matches) != 1:
        raise ValueError(
            "No unique host key matches the configured fingerprint; verify it on the host console"
        )
    return matches.pop()


def transport(directory, uploads, script):
    host = os.environ.get("OPS_SSH_HOST", "")
    user = os.environ.get("OPS_SSH_USER", "")
    key = os.environ.get("OPS_SSH_KEY", "")
    fingerprint = os.environ.get("OPS_SSH_FINGERPRINT", "")
    if not re.fullmatch(r"[A-Za-z0-9][A-Za-z0-9.-]{0,252}", host):
        raise ValueError("Invalid Operations SSH hostname or IPv4 address")
    if not re.fullmatch(r"[a-zA-Z_][a-zA-Z0-9_.-]{0,63}", user) or not key:
        raise ValueError("Missing Operations SSH identity")
    if directory and not re.fullmatch(
        r"/tmp/vidi-operations-[0-9]+-[0-9]+-(manager|executor)", directory
    ):
        raise ValueError("Invalid private Operations staging directory")
    if uploads and not directory:
        raise ValueError("Uploads require a private staging directory")
    for path in uploads:
        if (
            path.name not in {"operations.tar", "operations-bundle.py"}
            or path.is_symlink()
            or not path.is_file()
        ):
            raise ValueError("Unsupported Operations upload")
    # Do not pass workflow secret environment values to subprocesses.
    environment = {
        name: value for name, value in os.environ.items() if not name.startswith("OPS_")
    }

    def run(command, stage, *, data=None, timeout=60):
        try:
            result = subprocess.run(
                command,
                input=data,
                capture_output=True,
                text=True,
                env=environment,
                timeout=timeout,
                check=False,
            )
        except (OSError, subprocess.TimeoutExpired):
            raise ValueError(f"Operations {stage} could not complete") from None
        if result.returncode:
            # Never echo commands, remote output, or authentication diagnostics
            # containing workflow/host credentials into Actions logs.
            raise ValueError(f"Operations {stage} failed (exit {result.returncode})")
        return result.stdout

    scan = run(
        ["ssh-keyscan", "-T", "10", "-t", "ed25519,ecdsa,rsa", host],
        "host-key lookup",
        timeout=35,
    )
    kind, public = select_key(scan, fingerprint)
    with tempfile.TemporaryDirectory(prefix="vidi-pinned-ssh-") as temporary:
        root = Path(temporary)
        identity = root / "identity"
        identity.write_text(key.rstrip() + "\n")
        identity.chmod(0o600)
        known = root / "known_hosts"
        # Alias supplied locally, never trust hostnames returned by keyscan.
        known.write_text(f"vidi-operations-pinned {kind} {public}\n")
        known.chmod(0o600)
        options = [
            "-F",
            "/dev/null",
            "-i",
            str(identity),
            "-o",
            "BatchMode=yes",
            "-o",
            "IdentitiesOnly=yes",
            "-o",
            "IdentityAgent=none",
            "-o",
            "StrictHostKeyChecking=yes",
            "-o",
            f"UserKnownHostsFile={known}",
            "-o",
            "GlobalKnownHostsFile=/dev/null",
            "-o",
            "HostKeyAlias=vidi-operations-pinned",
            "-o",
            f"HostKeyAlgorithms={ALGORITHMS[kind]}",
            "-o",
            "UpdateHostKeys=no",
            "-o",
            "ConnectTimeout=15",
            "-o",
            "ServerAliveInterval=15",
            "-o",
            "ServerAliveCountMax=3",
            "-o",
            "LogLevel=ERROR",
        ]
        destination = f"{user}@{host}"
        if directory:
            run(
                ["ssh", *options, destination, "sh -s"],
                "private staging",
                data=f"set -eu\numask 077\nmkdir -m 0700 {shlex.quote(directory)}\n",
            )
        for path in uploads:
            run(
                [
                    "scp",
                    *options,
                    str(path.resolve()),
                    f"{destination}:{directory}/{path.name}",
                ],
                "artifact upload",
                timeout=180,
            )
        prefix = "set -eu\n" + "".join(
            f"export {name}={shlex.quote(os.environ.get(name, ''))}\n"
            for name in ("OPS_ORIGIN", "OPS_HOST_ID")
        )
        run(
            ["ssh", *options, destination, "sh -s"],
            "remote readiness/install",
            data=prefix + script,
            timeout=900,
        )
    print("Operations fingerprint-pinned transport completed")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--directory")
    parser.add_argument("--upload", type=Path, action="append", default=[])
    args = parser.parse_args()
    try:
        transport(args.directory, args.upload, sys.stdin.read())
    except ValueError as error:
        raise SystemExit(str(error)) from None


if __name__ == "__main__":
    main()
