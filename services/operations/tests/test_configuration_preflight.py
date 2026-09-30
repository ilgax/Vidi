import copy
import json
import os
import sys
from contextlib import nullcontext
from pathlib import Path
from types import SimpleNamespace

import pytest
from vidi_ops import configuration_preflight as preflight
from vidi_ops.configuration import inventory, stage, validate_changes
from vidi_ops.executor import Adapter, Runner


@pytest.mark.skipif(os.name != "posix", reason="uses an executable Docker stand-in")
def test_candidate_subprocess_uses_installed_package_outside_runtime(tmp_path, monkeypatch):
    runtime = tmp_path / "application"
    runtime.mkdir()
    (runtime / ".env").write_text("RP_NAME=Vidi\n")
    # An application-directory package must not replace the installed validator.
    shadow = runtime / "vidi_ops"
    shadow.mkdir()
    (shadow / "__init__.py").write_text("raise RuntimeError('wrong package')\n")
    commands = tmp_path / "bin"
    commands.mkdir()
    docker = commands / "docker"
    docker.write_text(f"#!{sys.executable}\nprint('{{}}')\n")
    docker.chmod(0o755)
    monkeypatch.setenv("PATH", str(commands) + os.pathsep + os.environ["PATH"])
    monkeypatch.delenv("PYTHONPATH", raising=False)
    monkeypatch.delenv("PYTHONSAFEPATH", raising=False)
    adapter = SimpleNamespace(
        root=runtime, state=tmp_path, revision=lambda: "baseline", runner=Runner(runtime)
    )
    # Syntax-only recovery still launches the actual subprocess and package.
    preflight.validate_candidate(adapter, b"RP_NAME=School\n")
    assert (runtime / ".env").read_bytes() == b"RP_NAME=Vidi\n"
    assert not list(tmp_path.glob("configuration-review-*"))


def compose_config():
    return {
        "services": {
            name: {
                "image": "fixture-" + name,
                "environment": {
                    "SCHOOL_TIMEZONE": "Europe/Istanbul",
                    "RP_NAME": "Vidi İlkokulu",
                },
            }
            for name in ("admin", "core", "dns")
        }
    }


def test_session_duration_only_accepts_effective_bounded_values(tmp_path):
    path = tmp_path / ".env"
    path.write_text("ACCESS_TOKEN_EXPIRE_MINUTES=120\n")
    # Legacy configuration remains inspectable and recoverable. New changes
    # cannot imply that authentication honors a value below its seven-day floor.
    field = next(row for row in inventory(path)["settings"] if row["key"] == "ACCESS_TOKEN_EXPIRE_MINUTES")
    assert field["value"] == "120"
    for value in ("5", "120", "10079", "43201"):
        with pytest.raises(ValueError):
            stage(path, {"ACCESS_TOKEN_EXPIRE_MINUTES": value})
        assert path.read_text() == "ACCESS_TOKEN_EXPIRE_MINUTES=120\n"
    for value in ("10080", "20160", "43200"):
        _, candidate = stage(path, {"ACCESS_TOKEN_EXPIRE_MINUTES": value})
        assert candidate == f"ACCESS_TOKEN_EXPIRE_MINUTES={value}\n".encode()


def test_display_name_and_resolver_roundtrip_without_dotenv_code(tmp_path):
    path = tmp_path / ".env"
    path.write_text("RP_NAME=Vidi\nSECRET_KEY=private-canary\n")
    changes = {
        "RP_NAME": "Vidi İlkokulu",
        "DNS_UPSTREAM": "https://resolver.example.test:8443/dns-query",
    }
    previous, candidate = stage(path, changes)
    assert previous == path.read_bytes()
    path.write_bytes(candidate)
    values = {row["key"]: row["value"] for row in inventory(path)["settings"]}
    assert all(values[key] == value for key, value in changes.items())
    assert "private-canary" not in json.dumps(inventory(path))
    for value in [
        "Vidi\nBAD=x",
        "Vidi'",
        "Vidi`id`",
        "Vidi $(id)",
        "  Vidi",
        "Vidi;id",
        "Vidi\u202efoo",
    ]:
        with pytest.raises(ValueError):
            validate_changes({"RP_NAME": value})
    for value in [
        "http://resolver.test/dns-query",
        "https://resolver.test/dns-query?key=private",
        "https://resolver.test/dns-query;id",
        "https://resolver.test/'x'",
        "https://resolver.test/$X",
    ]:
        with pytest.raises(ValueError):
            validate_changes({"DNS_UPSTREAM": value})


def test_resolved_configuration_rejects_override_and_timezone_disagreement():
    config = compose_config()
    preflight.validate_resolved(config, {"RP_NAME": "Vidi İlkokulu"})
    for service, key, value in [
        ("admin", "RP_NAME", "Override"),
        ("core", "SCHOOL_TIMEZONE", "UTC"),
    ]:
        invalid = copy.deepcopy(config)
        invalid["services"][service]["environment"][key] = value
        with pytest.raises(ValueError):
            preflight.validate_resolved(invalid, {"RP_NAME": "Vidi İlkokulu"})
    # An unset Core timezone uses Core's Europe/Istanbul default.
    unset = copy.deepcopy(config)
    unset["services"]["core"]["environment"]["SCHOOL_TIMEZONE"] = ""
    preflight.validate_resolved(unset, {"RP_NAME": "Vidi İlkokulu"})
    config["services"]["core"]["command"] = ["custom-worker"]
    with pytest.raises(ValueError, match="Custom"):
        preflight.validate_resolved(config, {"RP_NAME": "Vidi İlkokulu"})


@pytest.mark.parametrize("action", ["apply_configuration", "restore_configuration"])
def test_failed_candidate_never_replaces_live_or_saved_recovery_material(
    tmp_path, action
):
    root = tmp_path
    (root / ".deploy").mkdir()
    (root / ".deploy/active-release").write_text("v1.4.2")
    (root / ".deploy/image-tag.env").write_text("VIDI_IMAGE_TAG=1.4.2")
    (root / "deploy/production").mkdir(parents=True)
    (root / "deploy/production/deploy.sh").write_text("# fixture")
    (root / "deploy/operations-lock.sh").write_text("# fixture")
    original = b"RP_NAME=Vidi\nSECRET_KEY=private-canary\n"
    (root / ".env").write_bytes(original)
    calls = []

    class FailPreflight:
        def run(self, args, **kwargs):
            calls.append(args)
            assert args[2] == "vidi_ops.configuration_preflight"
            assert (root / ".env").read_bytes() == original
            candidate = Path(args[3])
            assert candidate.exists() and candidate.parent != root
            return 1, "private-failure-canary"

    adapter = Adapter(root, "production", root / "state", FailPreflight())
    adapter.lock = lambda: nullcontext(8)
    saved = adapter.state / "previous.env"
    saved.write_bytes(b"RP_NAME=Previous\n")
    arguments = (
        {"changes": {"RP_NAME": "Vidi School"}}
        if action == "apply_configuration"
        else {}
    )
    with pytest.raises(ValueError, match="live file retained") as failure:
        adapter.execute(action, arguments, adapter.revision())
    assert "private" not in str(failure.value)
    assert (root / ".env").read_bytes() == original
    assert saved.read_bytes() == b"RP_NAME=Previous\n"
    assert len(calls) == 1 and not Path(calls[0][3]).exists()
    assert not (adapter.state / "before-restore.env").exists()


@pytest.mark.parametrize("failure", [None, "images", "core", "dependencies"])
def test_helper_pins_images_and_withholds_raw_output(tmp_path, monkeypatch, failure):
    candidate = tmp_path / "candidate.env"
    candidate.write_text("RP_NAME='Vidi İlkokulu'\n", encoding="utf-8")
    config, calls = compose_config(), []
    if failure == "dependencies":
        config["services"]["core"]["environment"]["SCHOOL_TIMEZONE"] = "UTC"

    def bounded(command, **kwargs):
        calls.append(command)
        if command[-3:] == ["config", "--format", "json"]:
            return json.dumps(config)
        if command[:3] == ["docker", "image", "inspect"]:
            return (
                "sha256:"
                + "a" * 64
                + (" unsupported" if failure == "images" else " v1")
            )
        if "run" in command:
            override = json.loads((tmp_path / "images.json").read_text())
            assert all(
                row["image"] == "sha256:" + "a" * 64
                and row["logging"]["driver"] == "none"
                for row in override["services"].values()
            )
            assert "--no-deps" in command and "--pull" in command and "never" in command
            if failure == "core" and "core" in command:
                raise ValueError("private-error-canary")
            return preflight.SERVICE_SUCCESS
        if command[:2] == ["docker", "inspect"]:
            raise ValueError("Already removed by --rm")
        pytest.fail("Unexpected command")

    monkeypatch.setattr(preflight, "bounded", bounded)
    assert preflight.probe(candidate, {"RP_NAME": "Vidi İlkokulu"}) == (
        failure or preflight.SUCCESS
    )
    if failure in {"images", "dependencies"}:
        assert not any("run" in command for command in calls)


def test_cleanup_requires_owned_container_identity(monkeypatch):
    calls = []
    ownership = ["foreign"]

    def bounded(command, **kwargs):
        calls.append(command)
        return "a" * 64 + " " + ownership[0]

    monkeypatch.setattr(preflight, "bounded", bounded)
    preflight.remove_probe("fixture", "ours", {})
    assert len(calls) == 1
    ownership[0] = "ours"
    preflight.remove_probe("fixture", "ours", {})
    assert calls[-1] == ["docker", "rm", "--force", "a" * 64]


@pytest.mark.parametrize("drift", ["environment", "compose_revision"])
def test_configuration_drift_during_successful_preflight_requires_new_review(
    tmp_path, drift
):
    live = tmp_path / ".env"
    live.write_bytes(b"RP_NAME=Vidi\n")
    revision = ["reviewed"]

    class Runner:
        def run(self, args, **kwargs):
            assert Path(args[3]).read_bytes() == b"RP_NAME=School\n"
            if drift == "environment":
                live.write_bytes(b"RP_NAME=Concurrent\n")
            else:
                revision[0] = "different-compose-files"
            return 0, preflight.SUCCESS

    adapter = SimpleNamespace(
        root=tmp_path, state=tmp_path, revision=lambda: revision[0], runner=Runner()
    )
    with pytest.raises(ValueError, match="changed during candidate validation"):
        preflight.validate_candidate(
            adapter, b"RP_NAME=School\n", {"RP_NAME": "School"}
        )
    assert not list(tmp_path.glob("configuration-review-*"))
    assert live.read_bytes() != b"RP_NAME=School\n"
