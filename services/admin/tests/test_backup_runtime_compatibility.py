"""Cross-version backup-runtime helper contract for pre-Relay images."""

import os
import subprocess
from pathlib import Path


def _repo_root() -> Path:
    return Path(__file__).resolve().parents[3]


def _docker_stub() -> str:
    return r"""#!/usr/bin/env bash
set -Eeuo pipefail
case "${1:-}" in
  create)
    echo fake-backup-runtime-container
    exit 0
    ;;
  cp)
    source_path=$2
    destination=$3
    case "$source_path" in
      *:/usr/local/share/vidi/install-production-backup-runtime)
        cat >"$destination" <<'INSTALLER'
#!/usr/bin/env bash
set -Eeuo pipefail
if [[ ${REHEARSAL_KIND:-old} == new ]]; then
  test -s "$(dirname "$0")/install-certbot-hooks" || {
    echo "missing hook asset" >&2
    exit 66
  }
fi
printf '%s\n' "$1" >"$REHEARSAL_MARKER"
INSTALLER
        chmod +x "$destination"
        exit 0
        ;;
      *:/usr/local/share/vidi/vidi-install-backup-runtime)
        printf '#!/usr/bin/env bash\nexit 0\n' >"$destination"
        chmod +x "$destination"
        exit 0
        ;;
      *:/usr/local/share/vidi/install-certbot-hooks)
        if [[ ${REHEARSAL_ASSET_PRESENT:-0} == 1 ]]; then
          printf '#!/usr/bin/env bash\nexit 0\n' >"$destination"
          chmod +x "$destination"
          exit 0
        fi
        exit 1
        ;;
    esac
    exit 1
    ;;
  rm)
    exit 0
    ;;
esac
exit 0
"""


def _run_helper(tmp_path: Path, kind: str, asset_present: bool):
    root = tmp_path / "vidi"
    (root / ".deploy").mkdir(parents=True)
    (root / ".deploy/image-tag.env").write_text("VIDI_IMAGE_TAG=1.4.2\n")
    (root / ".deploy/active-release").write_text("v1.4.2\n")
    stub = tmp_path / "bin"
    stub.mkdir()
    docker = stub / "docker"
    docker.write_text(_docker_stub())
    os.chmod(docker, 0o755)
    marker = tmp_path / "installer-ran"
    result = subprocess.run(
        ["bash", str(_repo_root() / "scripts" / "vidi-install-backup-runtime")],
        env={
            **os.environ,
            "PATH": f"{stub}:{os.environ['PATH']}",
            "VIDI_ROOT": str(root),
            "REHEARSAL_KIND": kind,
            "REHEARSAL_ASSET_PRESENT": "1" if asset_present else "0",
            "REHEARSAL_MARKER": str(marker),
        },
        capture_output=True,
        text=True,
    check=False,
    )
    return result, marker


def test_new_helper_tolerates_old_image_without_certbot_asset(tmp_path):
    """A pre-Relay image legitimately lacks install-certbot-hooks."""
    result, marker = _run_helper(tmp_path, kind="old", asset_present=False)
    assert result.returncode == 0, result.stderr
    # The old installer embedded in the selected image actually ran.
    assert marker.read_text().strip() == "v1.4.2"
    assert "install-certbot-hooks" not in result.stderr


def test_new_helper_copies_certbot_asset_when_the_image_has_it(tmp_path):
    result, marker = _run_helper(tmp_path, kind="new", asset_present=True)
    assert result.returncode == 0, result.stderr
    assert marker.read_text().strip() == "v1.4.2"


def test_new_image_missing_certbot_asset_fails_through_its_own_installer(tmp_path):
    """Optional probing never makes the asset optional for a new release."""
    result, marker = _run_helper(tmp_path, kind="new", asset_present=False)
    assert result.returncode != 0
    assert "missing hook asset" in result.stderr
    assert not marker.exists()


def test_repo_installer_requires_the_certbot_hook_asset():
    installer = (_repo_root() / "scripts" / "install-production-backup-runtime").read_text(
        encoding="utf-8"
    )
    deploy = (_repo_root() / "deploy" / "production" / "deploy.sh").read_text(
        encoding="utf-8"
    )
    # The new installer fails closed when its own required asset is absent.
    assert '[[ -s "$hook_installer" ]]' in installer
    assert "Missing packaged Certbot hook installer" in installer
    # The host helper probes optionally; the embedded installer decides.
    helper = (_repo_root() / "scripts" / "vidi-install-backup-runtime").read_text(
        encoding="utf-8"
    )
    assert "docker cp" in helper
    assert "install-certbot-hooks" in helper
    assert "rm -f \"$tmp/install-certbot-hooks\"" in helper
    # The deploy bootstrap probes too, so re-deploying an older tag stays safe.
    assert "install-certbot-hooks" in deploy
    assert "if ! docker cp" in deploy