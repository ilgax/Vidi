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
if [[ ${VIDI_OPERATIONS_RELEASE_MANAGED:-0} == 1 ]]; then
  # Keep a small identity ledger even after release retention removes runtime bytes.
  # A tag name must never be reused with different reviewed inputs.
  python3 - "$source_root/manifest.json" "$target" "$version" "${VIDI_OPERATIONS_COMMIT:?}" <<'PYTHON'
import hashlib, json, os, pathlib, sys, tempfile
source, root = map(pathlib.Path, sys.argv[1:3])
data = source.read_bytes()
manifest = json.loads(data)
assert manifest["release"] == sys.argv[3] and manifest["commit"] == sys.argv[4]
identities = root / "release-identities"
identities.mkdir(exist_ok=True, mode=0o700)
marker = identities / sys.argv[3]
digest = hashlib.sha256(data).hexdigest().encode()
if marker.exists():
    if marker.read_bytes() != digest:
        raise SystemExit("Operations release identity was reused")
else:
    fd, temporary = tempfile.mkstemp(dir=identities)
    with os.fdopen(fd, "wb") as handle:
        handle.write(digest)
        handle.flush()
        os.fsync(handle.fileno())
    os.replace(temporary, marker)
PYTHON
fi
if [[ -e $release_dir || -L $release_dir ]]; then
  # A workflow retry may recheck the identical active release, never overwrite it.
  if [[ ${VIDI_OPERATIONS_RELEASE_MANAGED:-0} == 1 && $(readlink "$target/current") == "$release_dir" ]] && cmp -s "$source_root/manifest.json" "$release_dir/manifest.json"; then
    systemctl is-active --quiet "vidi-operations$([[ $mode == executor ]] && echo -executor).service"
    exec "$release_dir/venv/bin/python" "$release_dir/services/operations/vidi_ops/operations_release.py" "$mode" \
      --release "$version" --commit "${VIDI_OPERATIONS_COMMIT:?}" --origin "${VIDI_OPERATIONS_ORIGIN:?}" --host-id "${VIDI_OPERATIONS_HOST_ID:-}"
  fi
  echo 'Installation version already exists' >&2
  exit 65
fi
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
  # Exercise real service-account access before changing any active links/unit.
  (
    cd "$release_dir/services/operations"
    runuser -u vidi-operations -- env PYTHONDONTWRITEBYTECODE=1 \
      "$release_dir/venv/bin/python" -c 'import vidi_ops.server'
  )
  runuser -u vidi-operations -- "$release_dir/venv/bin/python" - "$release_dir/dashboard" <<'PYTHON'
from pathlib import Path
import sys
root = Path(sys.argv[1])
assert (root / "index.html").is_file()
for path in root.rglob("*"):
    if path.is_file():
        with path.open("rb") as handle:
            handle.read(1)
PYTHON
  unit=vidi-operations.service
  install -d -o vidi-operations -g vidi-operations -m 0700 /var/lib/vidi-operations
else
  chown root:root /etc/vidi/operations-executor.json
  chmod 0600 /etc/vidi/operations-executor.json
  unit=vidi-operations-executor.service
fi
# Keep rollback metadata outside immutable releases.
previous=$(readlink "$target/current" || true)
previous_venv=$(readlink "$target/venv" || true)
transaction=$(mktemp -d "$target/.install-XXXXXX")
chmod 0700 "$transaction"
if [[ -n $previous ]]; then
  [[ $previous == "$target/releases/"* && -d $previous && -d $previous/venv && -n $previous_venv ]] || { echo 'Previous installation identity is invalid' >&2; exit 65; }
  python3 - "$target" "$previous" "$previous_venv" <<'PYTHON'
import pathlib, sys
root, previous, venv = map(pathlib.Path, sys.argv[1:])
assert previous.resolve().parent == (root / "releases").resolve()
assert venv.resolve() == previous.resolve() / "venv"
PYTHON
  install -m 0600 "/etc/systemd/system/$unit" "$transaction/previous-unit"
fi
if [[ -f $target/previous-release ]]; then
  install -m 0600 "$target/previous-release" "$transaction/previous-release"
fi
if [[ -f $source_root/manifest.json ]]; then
  python3 - "$source_root/manifest.json" "$release_dir/operations-release.json" "$version" <<'PYTHON'
import json, pathlib, re, sys
manifest = json.loads(pathlib.Path(sys.argv[1]).read_bytes())
assert manifest["release"] == sys.argv[3]
assert re.fullmatch(r"[a-f0-9]{40}", manifest["commit"])
path = pathlib.Path(sys.argv[2])
path.write_text(json.dumps({key: manifest[key] for key in ("release", "commit")}, sort_keys=True))
path.chmod(0o644)
PYTHON
  install -m 0644 "$source_root/manifest.json" "$release_dir/manifest.json"
fi
started=$(date +%s)
readiness() {
  systemctl is-active --quiet "$unit" || return 1
  if [[ ${VIDI_OPERATIONS_RELEASE_MANAGED:-0} == 1 ]]; then
    "$release_dir/venv/bin/python" "$release_dir/services/operations/vidi_ops/operations_release.py" "$mode" \
      --release "$version" --commit "${VIDI_OPERATIONS_COMMIT:?}" \
      --origin "${VIDI_OPERATIONS_ORIGIN:?}" --host-id "${VIDI_OPERATIONS_HOST_ID:-}" --since "$started" || return 1
    systemctl is-active --quiet "$unit"
  elif [[ $mode == manager ]]; then
    curl --fail --silent --max-time 2 http://127.0.0.1:8010/ops/api/health >/dev/null
  fi
}
rollback() {
  trap - ERR INT TERM
  if [[ -n $previous ]]; then
    ln -sfn "$previous" "$target/current.rollback"
    mv -Tf "$target/current.rollback" "$target/current"
    ln -sfn "$previous_venv" "$target/venv.rollback"
    mv -Tf "$target/venv.rollback" "$target/venv"
    install -m 0644 "$transaction/previous-unit" "/etc/systemd/system/$unit"
    if [[ -f $transaction/previous-release ]]; then
      install -m 0644 "$transaction/previous-release" "$target/previous-release"
    else
      rm -f "$target/previous-release"
    fi
    rollback_started=$(date +%s)
    if systemctl daemon-reload && systemctl restart "$unit" && systemctl is-active --quiet "$unit"; then
      if [[ ${VIDI_OPERATIONS_RELEASE_MANAGED:-0} == 1 ]]; then
        if ! "$release_dir/venv/bin/python" "$release_dir/services/operations/vidi_ops/operations_release.py" "$mode" \
          --origin "${VIDI_OPERATIONS_ORIGIN:?}" --since "$rollback_started"; then
          echo 'Operations rollback readiness failed; manual recovery required.' >&2
          exit 71
        fi
      elif [[ $mode == manager ]]; then
        curl --fail --silent --retry 10 --retry-connrefused --max-time 2 http://127.0.0.1:8010/ops/api/health >/dev/null || exit 71
      fi
      echo 'Operations upgrade failed; previous installation restored and checked.' >&2
    else
      echo 'Operations rollback restart failed; manual recovery required.' >&2
      exit 71
    fi
  else
    systemctl stop "$unit" || true
    rm -f "$target/current" "$target/venv"
    echo 'Initial Operations readiness failed; interactive setup remains required.' >&2
  fi
  rm -rf "$transaction"
  exit 70
}
"$release_dir/venv/bin/python" -m compileall -q "$release_dir/services/operations/vidi_ops"
trap rollback ERR INT TERM
install -m 0644 "$source_root/deploy/systemd/$unit" "/etc/systemd/system/$unit"
ln -s "$release_dir" "$target/current.next"
mv -Tf "$target/current.next" "$target/current"
ln -s "$release_dir/venv" "$target/venv.next"
mv -Tf "$target/venv.next" "$target/venv"
systemctl daemon-reload
healthy=false
if systemctl enable "$unit" && systemctl restart "$unit"; then
  for _attempt in {1..20}; do
    if readiness; then
      healthy=true
      break
    fi
    [[ ${VIDI_OPERATIONS_RELEASE_MANAGED:-0} == 1 ]] && break
    sleep 1
  done
fi
if [[ $healthy != true ]]; then
  rollback
fi
if [[ $mode == executor ]]; then
  # Install after executor readiness, so a failed bundle rollback never leaves
  # native APT units pointing at a helper absent from the previous installation.
  # The helper restores only its own drop-ins if merged systemd validation fails.
  # Existing timers and running package operations are never stopped here.
  /usr/bin/python3 "$release_dir/services/operations/vidi_ops/ubuntu_apt_guard.py" configure
fi
if [[ -n $previous ]]; then
  printf '%s\n' "$previous" >"$target/previous-release.next"
  mv -Tf "$target/previous-release.next" "$target/previous-release"
fi
trap - ERR INT TERM
rm -rf "$transaction"
# Retain current, previous, and three older immutable releases. Never follow links.
python3 - "$target" <<'PYTHON'
import pathlib, shutil, sys
root = pathlib.Path(sys.argv[1])
protected = {(root / "current").resolve()}
marker = root / "previous-release"
if marker.exists():
    protected.add(pathlib.Path(marker.read_text().strip()).resolve())
older = sorted((p for p in (root / "releases").iterdir() if p.is_dir() and not p.is_symlink() and p.resolve() not in protected), key=lambda p: p.stat().st_mtime, reverse=True)
for path in older[3:]:
    shutil.rmtree(path)
PYTHON
echo "Installed $mode $version. Verify independent HTTPS, enroll a passkey, and save/test offline recovery codes before enabling actions."
