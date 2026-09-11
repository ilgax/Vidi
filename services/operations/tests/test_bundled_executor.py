"""Exercise configuration recovery with real Linux bundle pointers and locks."""

import importlib.util
import os
from pathlib import Path

import pytest
from vidi_ops.executor import Adapter, Runner
from vidi_ops.release_reporting import read_releases


@pytest.mark.skipif(os.name != "posix", reason="Real Linux bundle/lock integration")
def test_restore_configuration_after_interrupted_bundled_apply(tmp_path):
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
            + """
if grep -q '^ADMIN_DB_POOL_SIZE=6$' .env; then
  printf '%s\\n' "$release" >.deploy/recovery-required
  exit 42
fi
printf '%s\\n' "$release" >.deploy/active-release
printf 'VIDI_IMAGE_TAG=%s\\n' "${release#v}" >.deploy/image-tag.env
rm -f .deploy/recovery-required
"""
        )
    (runtime / ".deploy").mkdir()
    (runtime / ".deploy/active-release").write_text("v1.4.1")
    (runtime / ".env").write_text("ADMIN_DB_POOL_SIZE=5\n")
    archive = tmp_path / "bundle.tar"
    identity = bundle.pack(source, archive, "v1.4.2", "a" * 40)
    assert bundle.activate(runtime, archive, identity, "v1.4.2") == 0

    class InterruptAfterFailure(Runner):
        def run(self, argv, **kwargs):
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
    with pytest.raises(OSError):
        adapter.execute(
            "apply_configuration",
            {"changes": {"ADMIN_DB_POOL_SIZE": "6"}},
            adapter.revision(),
        )
    assert (runtime / ".env").read_text() == "ADMIN_DB_POOL_SIZE=6\n"
    assert read_releases(runtime)["state"] == "recovery_required"
    with pytest.raises(ValueError, match="Recover the deployment"):
        adapter.execute(
            "apply_configuration",
            {"changes": {"ADMIN_DB_POOL_SIZE": "7"}},
            adapter.revision(),
        )
    result = adapter.execute("restore_configuration", {}, adapter.revision())
    assert result["exit_code"] == 0
    assert (runtime / ".env").read_text() == "ADMIN_DB_POOL_SIZE=5\n"
    report = read_releases(runtime)
    assert report["state"] == "idle" and report["current"]["identity"] == identity
    assert (
        report["latest"]["kind"] == "reconcile"
        and report["latest"]["status"] == "succeeded"
    )
