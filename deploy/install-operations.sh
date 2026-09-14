#!/usr/bin/env bash
# Run once on the management host or a managed host with a reviewed source bundle.
set -Eeuo pipefail
# Runtime creation, including the virtualenv, must not depend on caller umask.
umask 022
mode=${1:?usage: install-operations.sh manager|executor VERSION}
version=${2:?supply an immutable installation version}
[[ $mode == manager || $mode == executor ]] || exit 64
[[ $version =~ ^[a-zA-Z0-9][a-zA-Z0-9._-]{0,79}$ ]] || exit 64
[[ ${EUID:-$(id -u)} == 0 ]] || { echo 'Run the installer as root' >&2; exit 77; }
source_root=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)
target=/opt/vidi-operations
install -d -m 0755 "$target"
exec 9>"$target/install.lock"
flock -n 9 || { echo 'Another Operations installation is running' >&2; exit 75; }
release_dir="$target/releases/$version"
[[ ! -e $release_dir ]] || { echo 'Installation version already exists' >&2; exit 65; }
[[ -s $source_root/services/operations/requirements.txt ]] || exit 66
if [[ $mode == manager ]]; then
  [[ -s $source_root/dashboard/dist/index.html ]] || { echo 'Build the dashboard before provisioning' >&2; exit 66; }
  [[ -s /etc/vidi/operations.env ]] || { echo 'Provision /etc/vidi/operations.env first' >&2; exit 66; }
  id vidi-operations >/dev/null 2>&1 || useradd --system --home-dir /var/lib/vidi-operations --shell /usr/sbin/nologin vidi-operations
else
  [[ -s /etc/vidi/operations-executor.json ]] || { echo 'Provision the registered host identity first' >&2; exit 66; }
fi
install -d -m 0755 "$target/releases" "$release_dir/services/operations" "$release_dir/deploy/systemd"
copy_runtime() {
  python3 - "$1" "$2" <<'PYTHON'
import os
import pathlib
import shutil
import sys
source, target = map(pathlib.Path, sys.argv[1:])
for root, dirs, files in os.walk(source, followlinks=False):
    dirs[:] = [name for name in dirs if name != "__pycache__"]
    relative = pathlib.Path(root).relative_to(source)
    destination = target / relative
    destination.mkdir(parents=True, exist_ok=True)
    destination.chmod(0o755)
    for name in dirs + files:
        if (pathlib.Path(root) / name).is_symlink():
            raise SystemExit("Runtime symbolic links are forbidden")
    for name in files:
        if name.endswith(".pyc"):
            continue
        src = pathlib.Path(root) / name
        if not src.is_file():
            raise SystemExit("Runtime special files are forbidden")
        shutil.copyfile(src, destination / name)
        (destination / name).chmod(0o644)
PYTHON
}
copy_runtime "$source_root/services/operations/vidi_ops" "$release_dir/services/operations/vidi_ops"
# Retain the fixed schedule definitions in each immutable Operations version.
for timer in vidi-backup vidi-backup-request vidi-backup-watchdog vidi-backup-verify; do
  for extension in service timer; do
    install -m 0644 "$source_root/deploy/systemd/$timer.$extension" "$release_dir/deploy/systemd/$timer.$extension"
  done
done
install -m 0644 "$source_root/services/operations/requirements.txt" "$release_dir/services/operations/requirements.txt"
python3 -m venv "$release_dir/venv"
"$release_dir/venv/bin/python" -m pip install --disable-pip-version-check -r "$release_dir/services/operations/requirements.txt"
if [[ $mode == manager ]]; then
  copy_runtime "$source_root/dashboard/dist" "$release_dir/dashboard"
  unit=vidi-operations.service
  install -d -o vidi-operations -g vidi-operations -m 0700 /var/lib/vidi-operations
else
  chown root:root /etc/vidi/operations-executor.json
  chmod 0600 /etc/vidi/operations-executor.json
  unit=vidi-operations-executor.service
fi
previous=$(readlink "$target/current" || true)
if [[ -n $previous ]]; then
  [[ $previous == "$target/releases/"* && -d $previous && -d $previous/venv ]] || { echo 'Previous installation identity is invalid' >&2; exit 65; }
  install -m 0644 "/etc/systemd/system/$unit" "$release_dir/previous-unit"
fi
"$release_dir/venv/bin/python" -m compileall -q "$release_dir/services/operations/vidi_ops"
install -m 0644 "$source_root/deploy/systemd/$unit" "/etc/systemd/system/$unit"
ln -s "$release_dir" "$target/current.next"
mv -Tf "$target/current.next" "$target/current"
ln -s "$release_dir/venv" "$target/venv.next"
mv -Tf "$target/venv.next" "$target/venv"
if [[ -n $previous ]]; then
  printf '%s\n' "$previous" >"$target/previous-release"
fi
systemctl daemon-reload
healthy=false
if systemctl enable "$unit" && systemctl restart "$unit"; then
  for _attempt in {1..20}; do
    if systemctl is-active --quiet "$unit"; then
      if [[ $mode == executor ]] || curl --fail --silent --max-time 2 http://127.0.0.1:8010/ops/api/health >/dev/null; then
        healthy=true
        break
      fi
    fi
    sleep 1
  done
fi
if [[ $healthy != true ]]; then
  if [[ -n $previous ]]; then
    ln -s "$previous" "$target/current.rollback"
    mv -Tf "$target/current.rollback" "$target/current"
    ln -s "$previous/venv" "$target/venv.rollback"
    mv -Tf "$target/venv.rollback" "$target/venv"
    install -m 0644 "$release_dir/previous-unit" "/etc/systemd/system/$unit"
    systemctl daemon-reload
    systemctl restart "$unit"
    echo 'New Operations bundle failed readiness; restored the previous installation.' >&2
  else
    echo 'Initial Operations installation did not pass readiness.' >&2
  fi
  exit 70
fi
if [[ $mode == executor ]]; then
  # Install after executor readiness, so a failed bundle rollback never leaves
  # native APT units pointing at a helper absent from the previous installation.
  # The helper restores only its own drop-ins if merged systemd validation fails.
  # Existing timers and running package operations are never stopped here.
  /usr/bin/python3 "$release_dir/services/operations/vidi_ops/ubuntu_apt_guard.py" configure
fi
echo "Installed $mode $version. Verify independent HTTPS, enroll a passkey, and save/test offline recovery codes before enabling actions."
