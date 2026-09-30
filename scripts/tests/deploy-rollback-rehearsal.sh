#!/usr/bin/env bash
# Stateful fake Docker runs the real deploy script, including rollback traps.
set -euo pipefail
source_root="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
work_dir="$(mktemp -d)"
trap 'rm -rf "$work_dir"' EXIT
fake_bin="$work_dir/bin"
mkdir -p "$fake_bin"

cat >"$fake_bin/flock" <<'EOF'
#!/usr/bin/env bash
exit 0
EOF
cat >"$fake_bin/timeout" <<'EOF'
#!/usr/bin/env bash
set -euo pipefail
[[ "$1" == --signal=TERM && "$2" == --kill-after=10s ]]
[[ "$3" == 180s || "$3" == 60s ]]
shift 3
exec "$@"
EOF
cat >"$fake_bin/sudo" <<'EOF'
#!/usr/bin/env bash
exit 1
EOF
cat >"$fake_bin/docker" <<'EOF'
#!/usr/bin/env bash
set -euo pipefail
s=${REHEARSAL_STATE:?}
tag=${VIDI_IMAGE_TAG:-unset}
printf '%s|docker %s\n' "$tag" "$*" >>"$s/commands"
if [[ "$*" =~ (jsonb_each|system_settings|ANDROID_LATEST|TRUNCATE|DELETE|DROP|down\ --volumes) ]]; then
  echo "Unexpected data/Android mutation" >&2
  exit 91
fi
fail_at() {
  if [[ ${REHEARSAL_FAILURE:-} == "$1" && ! -f "$s/failure-used" ]]; then
    touch "$s/failure-used"
    exit 42
  fi
}
case "${1:-}" in
  image)
    if [[ ${REHEARSAL_UNMARKED:-} != target && ( "$*" == *:2.0.0 || ${REHEARSAL_UNMARKED:-} != previous ) ]]; then
      echo observation-v1
    fi
    exit 0 ;;
  pull|rm) exit 0 ;;
  container) exit 1 ;;
  create) echo fake-backup-runtime-container; exit 0 ;;
  cp)
    if [[ "$2" == *install-certbot-hooks* && ${REHEARSAL_OLD_BACKUP_IMAGE:-} == true ]]; then
      exit 1
    fi
    if [[ "$2" == *install-production-backup-runtime* ]]; then
      cat >"$3" <<'INSTALLER'
#!/usr/bin/env bash
set -Eeuo pipefail
if [[ -n ${REHEARSAL_INSTALLER_MARKER:-} ]]; then
  printf 'old-installer:%s\n' "$1" >"$REHEARSAL_INSTALLER_MARKER"
fi
exit 0
INSTALLER
    else
      printf '#!/usr/bin/env bash\nexit 0\n' >"$3"
    fi
    exit 0 ;;
  run)
    [[ "$*" == *"--entrypoint /usr/bin/nsenter"* ]]
    exit 0 ;;
esac
if [[ " $* " == *" -f deploy/relay.compose.yml "* ]]; then
  # Releases before the merge ran Relay as its own Compose project. The
  # production .env must be passed explicitly: Compose resolves .env from
  # the first -f file's directory, not the deployment root.
  [[ " $* " == *" --env-file .env "* ]] || {
    echo "Relay Compose call does not load the production .env" >&2
    exit 93
  }
  relay_args=("$@")
  relay_index=0
  while [[ ${relay_args[$relay_index]} != "-f" ]]; do
    relay_index=$((relay_index + 1))
  done
  relay_command=("${relay_args[@]:relay_index+2}")
  case "${relay_command[*]}" in
    'pull relay') ;;
    'up -d --no-deps --force-recreate --wait --wait-timeout 180 relay')
      [[ "$tag" != 2.0.0 ]] # Only a restored pre-merge release uses this project.
      touch "$s/legacy-relay-ready" ;;
    ps|'logs --no-color --tail=150 relay') ;;
    *) echo "Unexpected fake Relay Compose call: ${relay_command[*]}" >&2; exit 92 ;;
  esac
  exit 0
fi
[[ "$1 $2 $3" == 'compose -f docker-compose.yml' ]]
shift 3
if [[ ${REHEARSAL_BUNDLE:-} == true ]]; then
  if [[ "$tag" == 2.0.0 ]]; then expected_compose=new-runtime; else expected_compose=old-runtime; fi
  # The saved Compose must switch before any previous-image startup.
  [[ $(cat docker-compose.yml) == "$expected_compose" ]] || {
    echo 'Image release and runtime bundle do not match' >&2; exit 94;
  }
fi
case "$*" in
  'config --quiet') fail_at config ;;
  'config --services')
    # The new release declares Relay in the base file; the modeled previous
    # release predates that merge.
    printf 'postgres\nadmin\ncore\ndns\nmdm-init\nmdm\ncert-init\nproxy\n'
    if [[ "$tag" == 2.0.0 ]]; then echo relay; fi ;;
  'config --format json')
    # Resolved configuration (secrets in production) is only ever streamed.
    if [[ ${REHEARSAL_FAILURE:-} == relay-config ]]; then
      printf '{"services":{"relay":{"environment":{"DATABASE_URL":""},"ports":[{"host_ip":"127.0.0.1","target":8443,"protocol":"udp"}],"volumes":[{"type":"volume","target":"/run/relay-tls"},{"type":"volume","target":"/run/relay-auth"}]}}}\n'
    else
      printf '{"services":{"relay":{"environment":{"DATABASE_URL":"postgres://fixture"},"ports":[{"host_ip":"192.0.2.10","target":8443,"protocol":"udp"}],"volumes":[{"type":"bind","target":"/run/relay-tls"},{"type":"bind","target":"/run/relay-auth"}]}}}\n'
    fi ;;
  'pull relay')
    fail_at relay-pull ;;
  'up -d --no-deps --force-recreate --wait --wait-timeout 180 relay')
    [[ "$tag" == 2.0.0 ]]
    test "$(<"$s/core")" = "$tag"
    fail_at relay-start
    touch "$s/relay-ready" ;;
  'run -T --rm --no-deps --name vidi-capacity-preflight admin python -m app.database_capacity')
    cat >/dev/null
    if [[ ${VIDI_RECONCILING_INTERRUPTED:-} != 1 ]]; then test -f "$s/core" && test -f "$s/mdm"; fi
    fail_at capacity
    touch "$s/capacity-ready" ;;
  'pull admin core dns mdm proxy backup')
    fail_at pull
    touch "$s/pulled-$tag" ;;
  'exec -T postgres '*)
    test -f "$s/postgres-running"
    if [[ "$*" == *'SELECT version_num'* ]]; then
      fail_at revision
      cat "$s/db-revision"
    else
      cat >/dev/null
      if [[ ${REHEARSAL_EMPTY_DB:-} == true && ! -f "$s/stopped" ]]; then echo t; else echo f; fi
    fi ;;
  '--profile backup run '*)
    if [[ ${VIDI_RECONCILING_INTERRUPTED:-} != 1 ]]; then test -f "$s/core" && test -f "$s/mdm"; fi
    fail_at backup
    if [[ ${REHEARSAL_FAILURE:-} == backup-report ]]; then echo 'private-invalid-output'; exit 0; fi
    current=''
    initial_bundle=''
    for value in "$@"; do
      if [[ "$value" == VIDI_RELEASE=* ]]; then current=${value#VIDI_RELEASE=}; fi
      if [[ "$value" == BACKUP_INITIAL_DEPLOYMENT_BUNDLE=* ]]; then initial_bundle=${value#BACKUP_INITIAL_DEPLOYMENT_BUNDLE=}; fi
    done
    [[ -n "$current" ]]
    revision=$(cat "$s/db-revision")
    mdm_revision=1
    extra=''
    if [[ -n "$initial_bundle" ]]; then
      revision=initial-provisioning
      mdm_revision=initial-provisioning
      if [[ ${REHEARSAL_FAILURE:-} == initial-backup-identity ]]; then initial_bundle=$(printf '%064d' 0); fi
      extra=",\"initial_deployment_bundle\":\"$initial_bundle\""
    fi
    if [[ ${REHEARSAL_FAILURE:-} == backup-schema ]]; then revision=wrongrev; fi
    created=$(date -u +%Y-%m-%dT%H:%M:%SZ)
    if [[ ${REHEARSAL_FAILURE:-} == backup-stale ]]; then created=2020-01-01T00:00:00Z; fi
    printf '{"format":1,"snapshot_key":"rolling/%s/vidi-test-sha256_%064d.tar.age","snapshot_created_at":"%s","completed_at":%s,"release":"%s","schema":{"alembic":"%s","nanomdm":"%s"},"physical_backup_checks":"passed","ciphertext_checks":"passed","signature_checks":"passed"%s}\n' \
      "$(date -u +%Y/%m)" 0 "$created" "$(date -u +%s)" "$current" "$revision" "$mdm_revision" "$extra"
    fail_at backup-exit
    touch "$s/backup-ready" ;;
  'run --rm --no-deps --name vidi-deploy-preflight core ./vidi-core --compliance-preflight')
    test -f "$s/pulled-$tag"
    fail_at preflight
    touch "$s/preflight" ;;
  'up --no-deps --force-recreate --abort-on-container-exit --exit-code-from cert-init cert-init')
    fail_at cert
    touch "$s/cert-ready" ;;
  'up -d --no-deps --no-recreate --pull never --wait --wait-timeout 180 postgres')
    fail_at database-start
    touch "$s/postgres-running" ;;
  'stop --timeout 30 core mdm')
    test -f "$s/capacity-ready"
    [[ ${REHEARSAL_EMPTY_DB:-} == true ]] || test -f "$s/backup-ready"
    test -f "$s/pulled-$tag" && test -f "$s/preflight" && test -f "$s/cert-ready"
    rm -f "$s/core" "$s/mdm" "$s/init-ready"
    touch "$s/stopped" ;;
  'stop --timeout 30 admin core dns mdm mdm-init cert-init')
    rm -f "$s/core" "$s/mdm" "$s/init-ready" ;;
  'stop --timeout 30 cert-init'|'stop --timeout 30 mdm-init') ;;
  'up -d --no-deps --force-recreate --wait --wait-timeout 180 admin')
    test -f "$s/stopped"
    if [[ "$tag" == 2.0.0 ]]; then
      printf 'newrev\n' >"$s/db-revision"
      if [[ ${REHEARSAL_TAMPER:-} == true ]]; then
        printf 'tampered-runtime\n' >.deploy/previous-bundle/docker-compose.yml
      fi
      fail_at admin
    else
      test "$(<"$s/db-revision")" = oldrev
      fail_at rollback-admin
    fi
    touch "$s/admin-ready" ;;
  'up --no-deps --force-recreate --abort-on-container-exit --exit-code-from mdm-init mdm-init')
    test -f "$s/stopped" && test ! -f "$s/core" && test ! -f "$s/mdm"
    [[ "$tag" == 2.0.0 ]] # Rollback must also use the NEW initializer.
    # Model partially committed initialization and immutable reruns.
    if [[ ! -f "$s/clock" ]]; then printf 'original-clock\n' >"$s/clock"; fi
    fail_at mdm-init
    if [[ ${REHEARSAL_FAILURE:-} == persistent-init ]]; then exit 42; fi
    touch "$s/init-ready" ;;
  'up -d --no-deps --force-recreate --wait --wait-timeout 180 mdm')
    test -f "$s/init-ready"
    test ! -f "$s/core"
    if [[ "$tag" == 2.0.0 ]]; then fail_at mdm; fi
    printf '%s\n' "$tag" >"$s/mdm" ;;
  'up -d --no-deps --force-recreate --wait --wait-timeout 180 core')
    test "$(<"$s/mdm")" = "$tag"
    test -f "$s/admin-ready"
    if [[ "$tag" == 2.0.0 ]]; then fail_at core; fi
    printf '%s\n' "$tag" >"$s/core" ;;
  'up -d --no-deps --remove-orphans --wait --wait-timeout 180 admin mdm core dns proxy')
    test "$(<"$s/mdm")" = "$tag" && test "$(<"$s/core")" = "$tag"
    if [[ "$tag" == 2.0.0 ]]; then
      fail_at stack
      if [[ ${REHEARSAL_FAILURE:-} == rollback-admin ]]; then exit 42; fi
    fi ;;
  'run --rm --no-deps admin alembic downgrade oldrev')
    test ! -f "$s/core" && test ! -f "$s/mdm"
    printf 'oldrev\n' >"$s/db-revision" ;;
  ps|'logs --no-color --tail=150 '*) ;;
  *) echo "Unexpected fake Compose call: $*" >&2; exit 92 ;;
esac
EOF
chmod +x "$fake_bin/"*

require_command() {
  grep -Fq -- "$1" "$state/commands" || {
    echo "Missing command: $1" >&2; cat "$state/commands" >&2; exit 1;
  }
}
before() {
  local first second
  first=$(grep -nF -- "$1" "$state/commands" | head -1 | cut -d: -f1)
  second=$(grep -nF -- "$2" "$state/commands" | head -1 | cut -d: -f1)
  [[ -n "$first" && -n "$second" && "$first" -lt "$second" ]]
}
run_deploy() {
  local expected=$1 status=0
  local -a command=(bash "$repo_dir/deploy/production/deploy.sh" v2.0.0)
  if [[ "$bundled" == true ]]; then
    command=(python3 "$work_dir/bundled-deploy.py" "$source_root" "$repo_dir")
  fi
  PATH="$fake_bin:$PATH" REHEARSAL_STATE="$state" \
    REHEARSAL_FAILURE="$failure" REHEARSAL_UNMARKED="$unmarked" \
    REHEARSAL_EMPTY_DB="$empty_database" BACKUP_WORK_HOST_DIR="$state" \
    REHEARSAL_BUNDLE="$bundled" REHEARSAL_TAMPER="$tampered" \
    REHEARSAL_RECOVERY="$recovery" VIDI_CERTBOT_HOOKS_ROOT="$state/certbot" \
    "${command[@]}" \
    >"$state/stdout" 2>"$state/stderr" || status=$?
  if [[ "$status" != "$expected" ]]; then
    echo "$scenario: expected $expected, got $status" >&2
    cat "$state/stderr" "$state/commands" >&2
    exit 1
  fi
}

cat >"$work_dir/bundled-deploy.py" <<'PY'
import importlib.util
import json
import os
import sys
from pathlib import Path

source, runtime = map(Path, sys.argv[1:])
spec = importlib.util.spec_from_file_location("bundle", source / "deploy/production/release-bundle.py")
bundle = importlib.util.module_from_spec(spec)
spec.loader.exec_module(bundle)
candidate = runtime.parent / "candidate"
for name in bundle.FILES:
    data = (source / name).read_bytes()
    for root in (candidate, runtime):
        path = root / name
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_bytes(data)
(runtime / "docker-compose.yml").write_text("old-runtime\n")
(candidate / "docker-compose.yml").write_text("new-runtime\n")
# Model a pre-Relay previous release: its Relay compose file is an opt-in
# profile without a managed container name, and it predates the certificate helper.
(runtime / "deploy/relay.compose.yml").write_text("services:\n  relay:\n    profiles: [legacy-opt-in]\n")
(runtime / "deploy/sync-relay-certificates.sh").unlink()
archive = runtime.parent / "bundle.tar"
digest = bundle.pack(candidate, archive, "v2.0.0", "a" * 40)
code = bundle.activate(runtime, archive, digest, "v2.0.0")
recovery = os.environ.get("REHEARSAL_RECOVERY", "")
if recovery:
    assert code == 70, code
    state = Path(os.environ["REHEARSAL_STATE"])
    assert (runtime / ".deploy/recovery-required").read_text().strip() == "v2.0.0"
    assert (state / "db-revision").read_text().strip() == "newrev"
    before = (state / "commands").read_text()
    os.environ["REHEARSAL_FAILURE"] = ""
    initial = recovery.startswith("initial")
    if initial:
        assert not (runtime / ".deploy/active-release").exists()
        checkpoint = runtime / ".deploy/initial-deployment.json"
        assert json.loads(checkpoint.read_bytes())["bundle"] == digest
        if recovery == "initial-no-checkpoint":
            checkpoint.unlink()
        if recovery == "initial-wrong-checkpoint":
            saved = json.loads(checkpoint.read_bytes())
            checkpoint.write_text(json.dumps({**saved, "bundle": "f" * 64}))
        if recovery in {"initial-backup-failed", "initial-backup-identity"}:
            os.environ["REHEARSAL_FAILURE"] = "backup" if recovery.endswith("failed") else recovery
            (state / "failure-used").unlink()
    if recovery == "failed":
        os.environ["REHEARSAL_FAILURE"] = "core"
        (state / "failure-used").unlink()
    code = bundle.reconcile(runtime)
    after = (state / "commands").read_text()[len(before):]
    assert "alembic downgrade" not in after
    assert "1.2.3|docker compose" not in after
    receipt = json.loads((runtime / ".deploy/bundle-attempt.json").read_bytes())
    assert receipt["kind"] == "reconcile"
    if initial:
        assert receipt["initial_recovery"] is True
        if code == 0:
            assert receipt["backup"]["initial_deployment_bundle"] == digest
            assert receipt["backup"]["schema"] == {"alembic": "initial-provisioning", "nanomdm": "initial-provisioning"}
            assert after.index("--profile backup run") < after.index("stop --timeout 30 core mdm")
        else:
            assert "stop --timeout 30 core mdm" not in after
            assert "--wait-timeout 180 admin" not in after
            assert not (runtime / ".deploy/active-release").exists()
    else:
        assert receipt["backup"]["schema"]["alembic"] == "newrev"
sys.exit(code)
PY

for scenario in success stopped-database database-start revision repeat config relay-config pull relay-pull preflight capacity cert unmarked-target \
  backup backup-exit backup-report backup-schema backup-stale missing-release certbot-hooks \
  bundle-admin bundle-stack bundle-tampered bundle-recover bundle-recovery-failed \
  first-bundle-admin first-bundle-core first-bundle-backup first-bundle-backup-identity first-bundle-no-checkpoint first-bundle-wrong-checkpoint \
  admin mdm-init mdm core stack relay-start legacy-relay-rollback persistent-init rollback-admin \
  unsafe-admin unsafe-mdm-init unsafe-mdm unsafe-core first-install first-failure; do
  state="$work_dir/$scenario"
  repo_dir="$state/repo"
  mkdir -p "$repo_dir/deploy/production" "$repo_dir/.deploy"
  cp "$source_root/deploy/production/deploy.sh" "$repo_dir/deploy/production/deploy.sh"
  cp "$source_root/deploy/operations-lock.sh" "$repo_dir/deploy/operations-lock.sh"
  cp "$source_root/deploy/production/backup-receipt.py" "$repo_dir/deploy/production/backup-receipt.py"
  : >"$repo_dir/.env"
  : >"$repo_dir/docker-compose.yml"
  printf 'v1.2.3\n' >"$repo_dir/.deploy/active-release"
  printf 'stale-persisted-revision\n' >"$repo_dir/.deploy/db-revision"
  printf 'VIDI_IMAGE_TAG=1.2.3\n' >"$repo_dir/.deploy/image-tag.env"
  printf 'oldrev\n' >"$state/db-revision"
  touch "$state/postgres-running"
  # Required renewal plumbing fixture: deployment verifies these wrappers.
  for phase in pre deploy post; do
    directory="$state/certbot/renewal-hooks/$phase"
    mkdir -p "$directory"
    printf '#!/usr/bin/env bash\nexec bash /opt/vidi/deploy/certbot-renewal-%s-hook.sh\n' "$phase" >"$directory/vidi-proxy"
    chmod 0755 "$directory/vidi-proxy"
  done
  if [[ "$scenario" == certbot-hooks ]]; then
    # A late plumbing failure: the release installed and verified almost
    # everything, then found the required deploy hook missing.
    rm -f "$state/certbot/renewal-hooks/deploy/vidi-proxy"
  fi
  if [[ "$scenario" == stopped-database || "$scenario" == database-start ]]; then
    rm -f "$state/postgres-running"
  fi
  printf 'old-writer\n' >"$state/core"
  printf 'old-writer\n' >"$state/mdm"
  # Opaque persisted data must survive every success/failure/retry.
  printf 'generations seeds observations incidents deliveries queues keys android-policy\n' >"$state/data"
  cp "$state/data" "$state/data-before"
  failure=$scenario
  unmarked=''
  empty_database=false
  bundled=false
  tampered=false
  recovery=''
  expected=42
  case "$scenario" in
    success|stopped-database|repeat|first-install) failure=''; expected=0 ;;
    relay-config) expected=1 ;;
    legacy-relay-rollback)
      # The previous release still ran Relay from its own Compose project.
      failure=stack
      printf 'services:\n  relay:\n    container_name: relay\n' >"$repo_dir/deploy/relay.compose.yml" ;;
    certbot-hooks) failure=''; expected=1 ;;
    unmarked-target) unmarked=target; expected=70 ;;
    unsafe-*) failure=${scenario#unsafe-}; unmarked=previous; expected=70 ;;
    persistent-init|rollback-admin) expected=70 ;;
    first-failure) failure=core; expected=70 ;;
    backup|backup-report|backup-schema|backup-stale) expected=1 ;;
    missing-release) expected=70 ;;
    bundle-admin|bundle-stack) failure=${scenario#bundle-}; bundled=true ;;
    bundle-tampered) failure="admin"; bundled=true; tampered=true; expected=70 ;;
    bundle-recover) failure="core"; bundled=true; unmarked=previous; recovery=success; expected=0 ;;
    bundle-recovery-failed) failure="core"; bundled=true; unmarked=previous; recovery=failed; expected=70 ;;
    first-bundle-admin|first-bundle-core) failure=${scenario#first-bundle-}; bundled=true; recovery=initial; expected=0 ;;
    first-bundle-backup) failure="admin"; bundled=true; recovery=initial-backup-failed; expected=1 ;;
    first-bundle-backup-identity) failure="admin"; bundled=true; recovery=initial-backup-identity; expected=1 ;;
    first-bundle-no-checkpoint) failure="admin"; bundled=true; recovery=initial-no-checkpoint; expected=1 ;;
    first-bundle-wrong-checkpoint) failure="admin"; bundled=true; recovery=initial-wrong-checkpoint; expected=1 ;;
  esac
  if [[ "$scenario" == first-install || "$scenario" == first-failure || "$scenario" == first-bundle-* ]]; then
    rm -f "$repo_dir/.deploy/active-release"
    empty_database=true
  fi
  if [[ "$scenario" == missing-release ]]; then rm -f "$repo_dir/.deploy/active-release"; fi
  if [[ "$scenario" == repeat ]]; then printf 'existing-clock\n' >"$state/clock"; fi
  run_deploy "$expected"
  cmp "$state/data" "$state/data-before"
  if [[ "$bundled" == true ]]; then
    if [[ "$tampered" == true || -n "$recovery" ]]; then
      test "$(cat "$repo_dir/docker-compose.yml")" = new-runtime
    else
      test "$(cat "$repo_dir/docker-compose.yml")" = old-runtime
    fi
  fi
  case "$scenario" in
    first-bundle-*)
      if [[ "$expected" == 0 ]]; then
        test "$(<"$repo_dir/.deploy/active-release")" = v2.0.0
        test ! -f "$repo_dir/.deploy/recovery-required"
      else
        test ! -f "$repo_dir/.deploy/active-release"
        test -f "$repo_dir/.deploy/recovery-required"
        test ! -f "$state/core" && test ! -f "$state/mdm"
      fi ;;
    database-start|revision|config|relay-config|pull|relay-pull|preflight|capacity|cert|unmarked-target|backup|backup-*|missing-release)
      test ! -f "$state/stopped"
      test "$(<"$state/core")" = old-writer
      if [[ "$scenario" != missing-release ]]; then test "$(<"$repo_dir/.deploy/active-release")" = v1.2.3; fi
      test "$(<"$repo_dir/.deploy/db-revision")" = stale-persisted-revision
      test ! -f "$repo_dir/.deploy/recovery-required"
      test ! -f "$repo_dir/.deploy/predeploy-backup.pending.json"
      test ! -f "$repo_dir/.deploy/predeploy-backup.json"
      if [[ "$scenario" == unmarked-target ]]; then test ! -f "$state/preflight"; fi
      if [[ "$scenario" == relay-config ]]; then
        grep -q 'Missing Relay configuration: RELAY_PUBLIC_IP' "$state/stderr"
        if grep -q 'postgres://' "$state/stderr"; then echo 'Relay check leaked configuration' >&2; exit 1; fi
      fi ;;
    *)
      if [[ "$scenario" != first-install && "$scenario" != first-failure ]]; then
        before '--no-recreate --pull never --wait --wait-timeout 180 postgres' 'SELECT version_num'
        before 'SELECT version_num' 'stop --timeout 30 core mdm'
      fi
      before 'config --quiet' 'stop --timeout 30 core mdm'
      before 'pull admin core dns mdm proxy backup' 'stop --timeout 30 core mdm'
      before '--compliance-preflight' 'stop --timeout 30 core mdm'
      before 'stop --timeout 30 core mdm' '--wait-timeout 180 admin'
      if [[ "$scenario" != unsafe-admin ]]; then
        before 'stop --timeout 30 core mdm' '--exit-code-from mdm-init mdm-init'
      fi
      if [[ "$expected" == 70 ]]; then
        test ! -f "$state/core" && test ! -f "$state/mdm"
        test -f "$repo_dir/.deploy/recovery-required"
        # Failed automatic rollback still removes the newer-release Relay
        # container so it cannot stay orphaned outside the restored topology.
        require_command 'docker rm -f relay'
        if [[ "$scenario" == bundle-recovery-failed ]]; then
          grep -q 'Recovery failed; retain the recorded target' "$state/stderr"
        else
          grep -q 'manual recovery required' "$state/stderr"
        fi
      elif [[ "$expected" == 42 ]]; then
        if [[ "$scenario" == legacy-relay-rollback ]]; then
          # A pre-merge release gets its own Relay project back.
          require_command '1.2.3|docker compose --env-file .env -f deploy/relay.compose.yml pull relay'
          require_command '1.2.3|docker compose --env-file .env -f deploy/relay.compose.yml up -d --no-deps --force-recreate'
          test -f "$state/legacy-relay-ready"
        else
          # Rolling back to a release that never managed Relay removes the
          # container only; Relay data and keys are never touched.
          require_command 'docker rm -f relay'
        fi
        require_command '2.0.0|docker compose -f docker-compose.yml ps'
        for service in proxy dns core admin mdm mdm-init cert-init; do
          require_command "logs --no-color --tail=150 $service"
        done
        before 'alembic downgrade oldrev' '1.2.3|docker compose -f docker-compose.yml pull'
        test "$(<"$state/db-revision")" = oldrev
        test "$(<"$repo_dir/.deploy/db-revision")" = oldrev
        test "$(<"$repo_dir/.deploy/active-release")" = v1.2.3
        grep -Fxq 'VIDI_IMAGE_TAG=1.2.3' "$repo_dir/.deploy/image-tag.env"
        test "$(<"$state/core")" = 1.2.3
        test ! -f "$repo_dir/.deploy/recovery-required"
      elif [[ "$expected" == 1 ]]; then
        # The late Certbot-hook verification failure rolled back to the
        # pre-Relay release instead of reporting a healthy rollout.
        grep -q 'Missing installed Certbot deploy hook' "$state/stderr"
        grep -q 'Deployment failed; restoring v1.2.3' "$state/stderr"
        test "$(<"$repo_dir/.deploy/active-release")" = v1.2.3
        grep -Fxq 'VIDI_IMAGE_TAG=1.2.3' "$repo_dir/.deploy/image-tag.env"
        test "$(<"$state/core")" = 1.2.3 && test "$(<"$state/mdm")" = 1.2.3
        test ! -f "$repo_dir/.deploy/recovery-required"
        require_command 'docker rm -f relay'
      else
        before '--exit-code-from mdm-init mdm-init' '--wait-timeout 180 mdm'
        before '--wait-timeout 180 mdm' '--wait-timeout 180 core'
        # A successful normal deployment starts and health-gates Relay from
        # the base Compose project, after the rest of the stack.
        require_command '2.0.0|docker compose -f docker-compose.yml up -d --no-deps --force-recreate --wait --wait-timeout 180 relay'
        before '--wait-timeout 180 admin mdm core dns proxy' '--wait-timeout 180 relay'
        test -f "$state/relay-ready"
        if grep -Fq 'deploy/relay.compose.yml' "$state/commands"; then
          echo 'New release used the pre-merge Relay project' >&2; exit 1
        fi
        test "$(<"$repo_dir/.deploy/active-release")" = v2.0.0
        test "$(<"$repo_dir/.deploy/db-revision")" = newrev
        grep -Fxq 'VIDI_IMAGE_TAG=2.0.0' "$repo_dir/.deploy/image-tag.env"
        test ! -f "$repo_dir/.deploy/recovery-required"
      fi ;;
  esac
  if [[ "$scenario" == certbot-hooks ]]; then
    # The new host backup helper stays installed after rollback. Invoking it
    # against the old release image (which lacks install-certbot-hooks) must
    # reconcile successfully through that image's own installer.
    marker="$state/old-installer-ran"
    PATH="$fake_bin:$PATH" REHEARSAL_STATE="$state" \
      REHEARSAL_OLD_BACKUP_IMAGE=true REHEARSAL_INSTALLER_MARKER="$marker" \
      VIDI_ROOT="$repo_dir" \
      bash "$source_root/scripts/vidi-install-backup-runtime"
    test "$(<"$marker")" = "old-installer:v1.2.3"
  fi
  if [[ "$scenario" == repeat ]]; then
    run_deploy 0
    test "$(<"$state/clock")" = existing-clock
    cmp "$state/data" "$state/data-before"
  fi
  if [[ "$scenario" == mdm-init || "$scenario" == unsafe-mdm-init || "$scenario" == persistent-init ]]; then
    if grep -Fq '2.0.0|docker compose -f docker-compose.yml up -d --no-deps --force-recreate --wait --wait-timeout 180 core' "$state/commands"; then
      echo 'Core started after failed mdm-init' >&2; exit 1
    fi
  fi
  echo "PASS: $scenario"
done
echo 'Deployment rollback/order rehearsal passed (46 scenarios, no production contact).'
