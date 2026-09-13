#!/usr/bin/env python3
"""Validate fresh pre-deployment backup evidence without accepting private output."""

import argparse
import json
import re
import sys
import time
from datetime import datetime

MAX_RECEIPT = 8192
MAX_AGE = 3600
KEY = re.compile(
    r"rolling/[0-9]{4}/[0-9]{2}/vidi-[A-Za-z0-9_.-]+-sha256_[a-f0-9]{64}\.tar\.age\Z"
)
METADATA = re.compile(r"[A-Za-z0-9_.:+-]{1,100}\Z")


def validate(raw, release, revision, started, now, initial_bundle=None):
    if len(raw) > MAX_RECEIPT or not re.fullmatch(r"v[0-9]+\.[0-9]+\.[0-9]+", release):
        raise ValueError("Invalid backup receipt")
    report = json.loads(raw)
    fields = {
        "format",
        "snapshot_key",
        "snapshot_created_at",
        "completed_at",
        "release",
        "schema",
        "physical_backup_checks",
        "ciphertext_checks",
        "signature_checks",
    }
    if initial_bundle is not None:
        if not re.fullmatch(r"[a-f0-9]{64}", initial_bundle) or revision != "initial-provisioning":
            raise ValueError("Invalid initial deployment backup identity")
        fields.add("initial_deployment_bundle")
    if not isinstance(report, dict) or set(report) != fields:
        raise ValueError("Invalid backup receipt fields")
    if initial_bundle is not None and (
        report["initial_deployment_bundle"] != initial_bundle
        or report["schema"] != {"alembic": "initial-provisioning", "nanomdm": "initial-provisioning"}
    ):
        raise ValueError("Backup does not match the initial deployment")
    if type(report["format"]) is not int or report["format"] != 1:
        raise ValueError("Invalid backup receipt format")
    if not isinstance(report["snapshot_key"], str) or not KEY.fullmatch(
        report["snapshot_key"]
    ):
        raise ValueError("Invalid backup snapshot identity")
    if report["release"] != release:
        raise ValueError("Backup does not match the running release")
    schema = report["schema"]
    if (
        not isinstance(schema, dict)
        or set(schema) != {"alembic", "nanomdm"}
        or any(
            not isinstance(value, str) or not METADATA.fullmatch(value)
            for value in schema.values()
        )
        or schema["alembic"] != revision
    ):
        raise ValueError("Backup does not match the running schema")
    if any(
        report[key] != "passed"
        for key in ("physical_backup_checks", "ciphertext_checks", "signature_checks")
    ):
        raise ValueError("Backup verification is incomplete")
    timestamp = report["snapshot_created_at"]
    if not isinstance(timestamp, str) or not re.fullmatch(
        r"\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}Z", timestamp
    ):
        raise ValueError("Invalid snapshot time")
    created = int(datetime.strptime(timestamp, "%Y-%m-%dT%H:%M:%S%z").timestamp())
    completed = report["completed_at"]
    if type(completed) is not int or not (
        now - MAX_AGE <= started <= created <= completed <= now
    ):
        raise ValueError("Backup is not fresh for this deployment attempt")
    if report["snapshot_key"].split("/")[1:3] != [timestamp[:4], timestamp[5:7]]:
        raise ValueError("Snapshot time does not match its object prefix")
    return report


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--release", required=True)
    parser.add_argument("--revision", required=True)
    parser.add_argument("--started", type=int, required=True)
    parser.add_argument("--initial-bundle")
    args = parser.parse_args()
    report = validate(
        sys.stdin.buffer.read(MAX_RECEIPT + 1),
        args.release,
        args.revision,
        args.started,
        int(time.time()),
        initial_bundle=args.initial_bundle,
    )
    print(json.dumps(report, sort_keys=True, separators=(",", ":")))


if __name__ == "__main__":
    try:
        main()
    except (ValueError, TypeError, KeyError, OSError, OverflowError):
        raise SystemExit(
            "Fresh backup evidence rejected; application cutover is blocked"
        ) from None
