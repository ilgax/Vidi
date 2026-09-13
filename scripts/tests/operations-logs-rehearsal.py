#!/usr/bin/env python3
"""Native Compose log acceptance using one isolated, disposable container."""

import json
import os
import subprocess
import sys
import tempfile
import time
import uuid
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parents[2] / "services/operations"))
from vidi_ops.contracts import canonical, sanitize
from vidi_ops.executor import Runner
from vidi_ops.log_capture import capture


def main():
    project = "vidi-log-test-" + uuid.uuid4().hex
    with tempfile.TemporaryDirectory(prefix=project) as directory:
        root = Path(directory)
        source = root / "compose.json"
        # CI selects its already-loaded PostgreSQL/TimescaleDB service image.
        # Override its entrypoint with a finite shell fixture; no database or volumes start.
        source.write_text(
            json.dumps(
                {
                    "name": project,
                    "services": {
                        "core": {
                            "image": os.environ.get(
                                "VIDI_TEST_LOG_IMAGE", "postgres:16-alpine"
                            ),
                            "network_mode": "none",
                            "read_only": True,
                            "cap_drop": ["ALL"],
                            "pids_limit": 32,
                            "mem_limit": "64m",
                            "cpus": 0.25,
                            "entrypoint": ["/bin/sh", "-c"],
                            "command": [
                                (
                                    "i=0; while [ $$i -lt 120 ]; do "
                                    "level=info; request=req-10; "
                                    "if [ $$((i % 3)) -eq 0 ]; then level=error; request=req-1; fi; "
                                    'printf \'{"level":"%s","request_id":"%s","message":"Native line %s"}\\n\' '
                                    '"$$level" "$$request" "$$i"; i=$$((i+1)); done; '
                                    "printf '%s\\n' 'password=native-log-canary' "
                                    "'INFO: -----BEGIN PRIVATE KEY-----' 'ERROR: short-native-canary' "
                                    "'INFO: -----END PRIVATE KEY-----' 'level=error request_id=req-1 safe native end'"
                                )
                            ],
                        }
                    },
                }
            ),
            encoding="utf-8",
        )
        base = ["docker", "compose", "-f", str(source)]

        def command(*args):
            return subprocess.check_output(
                args, text=True, stderr=subprocess.PIPE, timeout=60
            ).strip()

        since = int(time.time()) - 10
        try:
            command(*base, "up", "-d", "--pull", "never", "core")
            identity = command(*base, "ps", "--all", "--quiet", "core")
            assert len(identity) == 64
            assert command("docker", "wait", identity) == "0"
            # The command accepts integer bounds; exclude no fractional final line.
            time.sleep(1.1)
            query = {
                "service": "core",
                "since": since,
                "until": int(time.time()),
                "severity": "all",
                "request_id": "",
            }
            runner = Runner(root)
            compose = lambda *args: [*base, *args]
            result = capture(runner, compose, query, "production")
            assert result["exit_code"] == 0 and result["data"]["scanned"] == 125
            assert "canary" not in canonical(sanitize(result))
            assert all(
                row["timestamp"] is not None
                for row in result["data"]["entries"]
                if row["severity"] != "unknown"
            )
            selected = capture(
                runner,
                compose,
                {**query, "severity": "error", "request_id": "req-1"},
                "production",
            )
            assert selected["exit_code"] == 0 and len(selected["data"]["entries"]) == 41
            assert all(
                row["request_id"] == "req-1" and row["severity"] == "error"
                for row in selected["data"]["entries"]
            )
            assert (
                selected["data"]["entries"][-1]["message"]
                == "level=error request_id=req-1 safe native end"
            )
            print(
                "PASS: native Compose time/timestamp capture, exact filters and redaction"
            )
        finally:
            command(*base, "down")


if __name__ == "__main__":
    main()
