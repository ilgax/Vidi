#!/usr/bin/env python3
"""Write the real executor projection for the Core PostgreSQL contract test."""

import json
import os
import sys
import tempfile
import time
import uuid
from pathlib import Path

ROOT = Path(__file__).resolve().parents[2]
sys.path.insert(0, str(ROOT / "services/operations"))

from vidi_ops.contracts import SERVICES, TIMERS
from vidi_ops.health_projection import project_health, publish_projection


class FixtureStore:
    def __init__(self):
        self.now = time.time()

    def clock(self):
        return self.now

    def hosts(self):
        return [
            {
                "id": str(uuid.uuid4()),
                "role": role,
                "active": True,
                "last_seen": self.now,
                "observation": {
                    "observed_at": self.now,
                    "disk": {
                        "total": 1000,
                        "used": 950 if role == "production" else 500,
                        "free": 50 if role == "production" else 500,
                    },
                    "service_probe": "ok",
                    "services": [
                        {
                            "Service": service,
                            "State": "running",
                            "Health": "unhealthy" if service == "core" else "healthy",
                        }
                        for service in SERVICES
                    ],
                    "timers": [
                        {
                            "name": timer,
                            "available": True,
                            "ready": True,
                            "service_state": "failed"
                            if role == "verifier"
                            else "inactive",
                        }
                        for timer in TIMERS
                    ],
                },
            }
            for role in ("production", "verifier")
        ]


def main():
    output = Path(sys.argv[1])
    with tempfile.TemporaryDirectory(prefix="vidi-health-contract-") as temporary:
        root = Path(temporary)
        old = os.umask(0o077)
        try:
            publish_projection(root, project_health(FixtureStore()))
        finally:
            os.umask(old)
        report = root / ".operations-health/current.json"
        assert len(json.loads(report.read_text())["hosts"]) == 2
        output.write_bytes(report.read_bytes())


if __name__ == "__main__":
    main()
