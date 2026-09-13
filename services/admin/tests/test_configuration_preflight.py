import os
import subprocess
import sys
from pathlib import Path

import pytest


@pytest.mark.parametrize(
    "country,zone,display,valid",
    [
        ("TR", "", "Vidi İlkokulu", True),
        ("US", "America/New_York", "Vidi School", True),
        ("US", "", "Vidi", False),
        ("TR", "private-invalid-canary", "Vidi", False),
        ("TR", "UTC", "", False),
    ],
)
def test_actual_settings_preflight_without_database_or_workers(
    tmp_path, country, zone, display, valid
):
    env = {
        key: value
        for key, value in os.environ.items()
        # setup-python requires its own shared-library directory on Linux;
        # preserve runtime plumbing while excluding application configuration.
        if key in {"SYSTEMROOT", "SystemRoot", "PATH", "TEMP", "TMP", "LD_LIBRARY_PATH"}
    }
    env.update(
        {
            "PYTHONPATH": str(Path(__file__).resolve().parents[1]),
            "PYTHONIOENCODING": "utf-8",
            "DATABASE_URL": "postgresql://unreachable:1/no_connection",
            "SECRET_KEY": "private-critical-canary",
            "DEV_PASSWORD": "private-critical-canary",
            "NANOMDM_WEBHOOK_KEY": "private-critical-canary",
            "NANOMDM_API_KEY": "private-critical-canary",
            "EXPECTED_COUNTRY": country,
            "SCHOOL_TIMEZONE": zone,
            "RP_NAME": display,
        }
    )
    result = subprocess.run(
        [sys.executable, "-m", "app.configuration_preflight"],
        cwd=tmp_path,
        env=env,
        capture_output=True,
        timeout=10,
        check=False,
    )
    assert (result.returncode == 0) is valid
    assert b"private-" not in result.stdout + result.stderr
    assert (b"vidi-configuration-preflight-v1" in result.stdout) is valid
