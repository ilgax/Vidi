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
    printf '#!/usr/bin/env bash\nexit 0\n' >"$3"
    exit 0 ;;
  run)
    [[ "$*" == *"--entrypoint /usr/bin/nsenter"* ]]
    exit 0 ;;
esac
[[ "$1 $2 $3" == 'compose -f docker-compose.yml' ]]
shift 3
case "$*" in
  'config --quiet') fail_at config ;;
  'config --format json') printf '{}\n' ;;
  'run -T --rm --no-deps --name vidi-capacity-preflight admin python -m app.database_capacity')
    cat >/dev/null
    test -f "$s/core" && test -f "$s/mdm"
    fail_at capacity
    touch "$s/capacity-ready" ;;
  'pull admin core dns mdm proxy backup')
    fail_at pull
    touch "$s/pulled-$tag" ;;
  'exec -T postgres '*) cat "$s/db-revision" ;;
  'run --rm --no-deps --name vidi-deploy-preflight core ./vidi-core --compliance-preflight')
    test -f "$s/pulled-$tag"
    fail_at preflight
    touch "$s/preflight" ;;
  'up --no-deps --force-recreate --abort-on-container-exit --exit-code-from cert-init cert-init')
    fail_at cert
    touch "$s/cert-ready" ;;
  'up -d --no-deps --no-recreate --pull never --wait --wait-timeout 180 postgres') ;;
  'stop --timeout 30 core mdm')
    test -f "$s/capacity-ready"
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
  PATH="$fake_bin:$PATH" REHEARSAL_STATE="$state" \
    REHEARSAL_FAILURE="$failure" REHEARSAL_UNMARKED="$unmarked" \
    bash "$repo_dir/deploy/production/deploy.sh" v2.0.0 \
    >"$state/stdout" 2>"$state/stderr" || status=$?
  if [[ "$status" != "$expected" ]]; then
    echo "$scenario: expected $expected, got $status" >&2
    cat "$state/stderr" "$state/commands" >&2
    exit 1
  fi
}

for scenario in success repeat config pull preflight capacity cert unmarked-target \
  admin mdm-init mdm core stack persistent-init rollback-admin \
  unsafe-admin unsafe-mdm-init unsafe-mdm unsafe-core first-install first-failure; do
  state="$work_dir/$scenario"
  repo_dir="$state/repo"
  mkdir -p "$repo_dir/deploy/production" "$repo_dir/.deploy"
  cp "$source_root/deploy/production/deploy.sh" "$repo_dir/deploy/production/deploy.sh"
  : >"$repo_dir/.env"
  : >"$repo_dir/docker-compose.yml"
  printf 'v1.2.3\n' >"$repo_dir/.deploy/active-release"
  printf 'stale-persisted-revision\n' >"$repo_dir/.deploy/db-revision"
  printf 'VIDI_IMAGE_TAG=1.2.3\n' >"$repo_dir/.deploy/image-tag.env"
  printf 'oldrev\n' >"$state/db-revision"
  printf 'old-writer\n' >"$state/core"
  printf 'old-writer\n' >"$state/mdm"
  # Opaque persisted data must survive every success/failure/retry.
  printf 'generations seeds observations incidents deliveries queues keys android-policy\n' >"$state/data"
  cp "$state/data" "$state/data-before"
  failure=$scenario
  unmarked=''
  expected=42
  case "$scenario" in
    success|repeat|first-install) failure=''; expected=0 ;;
    unmarked-target) unmarked=target; expected=70 ;;
    unsafe-*) failure=${scenario#unsafe-}; unmarked=previous; expected=70 ;;
    persistent-init|rollback-admin) expected=70 ;;
    first-failure) failure=core; expected=70 ;;
  esac
  if [[ "$scenario" == first-install || "$scenario" == first-failure ]]; then rm -f "$repo_dir/.deploy/active-release"; fi
  if [[ "$scenario" == repeat ]]; then printf 'existing-clock\n' >"$state/clock"; fi
  run_deploy "$expected"
  cmp "$state/data" "$state/data-before"
  case "$scenario" in
    config|pull|preflight|capacity|cert|unmarked-target)
      test ! -f "$state/stopped"
      test "$(<"$state/core")" = old-writer
      test "$(<"$repo_dir/.deploy/active-release")" = v1.2.3
      test "$(<"$repo_dir/.deploy/db-revision")" = stale-persisted-revision
      test ! -f "$repo_dir/.deploy/recovery-required"
      if [[ "$scenario" == unmarked-target ]]; then test ! -f "$state/preflight"; fi ;;
    *)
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
        grep -q 'manual recovery required' "$state/stderr"
      elif [[ "$expected" == 42 ]]; then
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
      else
        before '--exit-code-from mdm-init mdm-init' '--wait-timeout 180 mdm'
        before '--wait-timeout 180 mdm' '--wait-timeout 180 core'
        test "$(<"$repo_dir/.deploy/active-release")" = v2.0.0
        test "$(<"$repo_dir/.deploy/db-revision")" = newrev
        grep -Fxq 'VIDI_IMAGE_TAG=2.0.0' "$repo_dir/.deploy/image-tag.env"
        test ! -f "$repo_dir/.deploy/recovery-required"
      fi ;;
  esac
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
echo 'Deployment rollback/order rehearsal passed (21 scenarios, no production contact).'
