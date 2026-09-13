"""Exercise configuration recovery with real Linux bundle pointers and locks."""

import importlib.util
import json
import os
from pathlib import Path

import pytest
from vidi_ops import pool_budget
from vidi_ops.executor import Adapter, Runner
from vidi_ops.release_reporting import read_releases


@pytest.mark.skipif(os.name != "posix", reason="Real Linux bundle/lock integration")
@pytest.mark.parametrize("action", ["apply_configuration", "apply_pool_budget"])
def test_restore_configuration_after_interrupted_bundled_apply(
    tmp_path, monkeypatch, action
):
    key = "ADMIN_DB_POOL_SIZE" if action == "apply_pool_budget" else "ACCESS_TOKEN_EXPIRE_MINUTES"
    changed_value = "6" if action == "apply_pool_budget" else "20160"
    repository = Path(__file__).resolve().parents[3]
    spec = importlib.util.spec_from_file_location(
        "bundle_fixture", repository / "deploy/production/release-bundle.py"
    )
    bundle = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(bundle)
    runtime, source = tmp_path / "runtime", tmp_path / "source"
    for root in (runtime, source):
        for name in bundle.FILES:
            destination = root / name
            destination.parent.mkdir(parents=True, exist_ok=True)
            destination.write_bytes((repository / name).read_bytes())
        # Real lock-adoption prologue; Docker work is modeled by durable state.
        deploy = root / "deploy/production/deploy.sh"
        prologue = deploy.read_text().split('previous_release=""', 1)[0]
        deploy.write_text(
            prologue
            + f"""
# Fixture deployment includes the reviewed capacity-gate marker.
# stage=database-capacity app.database_capacity
if grep -q '^{key}={changed_value}$' .env; then
  printf '%s\\n' "$release" >.deploy/recovery-required
  exit 42
fi
printf '%s\\n' "$release" >.deploy/active-release
printf 'VIDI_IMAGE_TAG=%s\\n' "${{release#v}}" >.deploy/image-tag.env
rm -f .deploy/recovery-required
"""
        )
    (runtime / ".deploy").mkdir()
    (runtime / ".deploy/active-release").write_text("v1.4.1")
    (runtime / ".env").write_text(f"{key}=5\n")
    archive = tmp_path / "bundle.tar"
    identity = bundle.pack(source, archive, "v1.4.2", "a" * 40)
    assert bundle.activate(runtime, archive, identity, "v1.4.2") == 0

    class InterruptAfterFailure(Runner):
        def run(self, argv, **kwargs):
            if "vidi_ops.configuration_preflight" in argv:
                # This fixture covers bundle recovery and inherited locks;
                # candidate service execution has its own native rehearsal.
                return 0, "candidate-configuration-valid-v1"
            if argv[0] == "docker":
                assert argv[-2:] == ["config", "--quiet"]
                return 0, ""
            code, output = super().run(argv, **kwargs)
            if code:
                raise OSError(
                    "Executor lost after failed apply, before config recovery"
                )
            return code, output

    adapter = Adapter(
        runtime, "production", tmp_path / "executor", InterruptAfterFailure(runtime)
    )
    consumed = []

    def consume(_adapter, identity):
        consumed.append(identity)
        return {key: changed_value}

    monkeypatch.setattr(pool_budget, "consume", consume)
    arguments = (
        {"inspection_id": "a" * 32}
        if action == "apply_pool_budget"
        else {"changes": {key: changed_value}}
    )
    with pytest.raises(OSError):
        adapter.execute(
            action,
            arguments,
            adapter.revision(),
        )
    assert (runtime / ".env").read_text() == f"{key}={changed_value}\n"
    assert read_releases(runtime)["state"] == "recovery_required"
    with pytest.raises(ValueError, match="Recover the deployment"):
        adapter.execute(
            action,
            arguments,
            adapter.revision(),
        )
    assert consumed == (["a" * 32] if action == "apply_pool_budget" else [])
    result = adapter.execute("restore_configuration", {}, adapter.revision())
    assert result["exit_code"] == 0
    assert (runtime / ".env").read_text() == f"{key}=5\n"
    report = read_releases(runtime)
    assert report["state"] == "idle" and report["current"]["identity"] == identity
    assert (
        report["latest"]["kind"] == "reconcile"
        and report["latest"]["status"] == "succeeded"
    )


@pytest.mark.skipif(os.name != "posix", reason="First deployment Linux recovery")
def test_first_deployment_recovery_is_available_and_runs_without_active_release(tmp_path, monkeypatch):
    repository = Path(__file__).resolve().parents[3]
    spec = importlib.util.spec_from_file_location("first_bundle", repository / "deploy/production/release-bundle.py")
    bundle = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(bundle)
    runtime, source = tmp_path / "runtime", tmp_path / "source"
    runtime.mkdir()
    (runtime / ".env").write_text("FIXTURE=true\n")
    for name in bundle.FILES:
        path = source / name
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_bytes((repository / name).read_bytes())
    deploy = source / "deploy/production/deploy.sh"
    prologue = deploy.read_text().split('previous_release=""', 1)[0]
    deploy.write_text(prologue + """
test "$VIDI_RECONCILING_INTERRUPTED" = 1
test -n "$VIDI_INITIAL_RECOVERY_BUNDLE"
printf '%s\\n' "$release" > .deploy/active-release
printf 'VIDI_IMAGE_TAG=%s\\n' "${release#v}" > .deploy/image-tag.env
rm -f .deploy/recovery-required
""")
    archive = tmp_path / "first.tar"
    identity = bundle.pack(source, archive, "v1.4.2", "a" * 40)
    with monkeypatch.context() as patcher:
        patcher.setattr(bundle, "run_deployment", lambda *args, **kwargs: (_ for _ in ()).throw(OSError("initial interruption")))
        with pytest.raises(OSError):
            bundle.activate(runtime, archive, identity, "v1.4.2")
    adapter = Adapter(runtime, "production", tmp_path / "executor")
    assert adapter.release() is None
    assert "reconcile" in adapter.capabilities()
    assert not {"apply_configuration", "reboot_host", "backup"} & set(adapter.capabilities())
    initial = adapter.revision()
    attempt_path = runtime / ".deploy/bundle-attempt.json"
    attempt = json.loads(attempt_path.read_bytes())
    attempt_path.write_text(json.dumps({**attempt, "previous_release": "v1.4.1"}))
    assert "reconcile" not in adapter.capabilities()
    attempt_path.write_text(json.dumps(attempt, sort_keys=True, separators=(",", ":")))
    result = adapter.execute("reconcile", {}, initial)
    assert result["exit_code"] == 0, result
    assert adapter.release() == "v1.4.2"
    report = read_releases(runtime)
    assert report["state"] == "idle" and report["latest"]["initial_recovery"] is True
