"""Offline artifact and native installer regressions; all host paths are isolated."""

import hashlib
import importlib.util
import io
import os
import shutil
import subprocess
import sys
import tarfile
from pathlib import Path

import pytest
import yaml

ROOT = Path(__file__).resolve().parents[2]
spec = importlib.util.spec_from_file_location(
    "operations_bundle", ROOT / "deploy/operations/release-bundle.py"
)
bundle = importlib.util.module_from_spec(spec)
spec.loader.exec_module(bundle)


@pytest.fixture
def artifact(tmp_path):
    source = tmp_path / "source"
    source.mkdir()
    for name in bundle.REQUIRED:
        path = source / name
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_text("reviewed input\n")

    def git(*args):
        return (
            subprocess.check_output(
                ["git", "-C", str(source), *args], stderr=subprocess.DEVNULL
            )
            .decode()
            .strip()
        )

    git("init")
    git("add", ".")
    git(
        "-c",
        "user.name=Fixture",
        "-c",
        "user.email=fixture@example.test",
        "commit",
        "-m",
        "fixture",
    )
    commit = git("rev-parse", "HEAD")
    git("tag", "v1.2.3")
    archive = tmp_path / "operations.tar"
    digest = bundle.pack(source, archive, "v1.2.3", commit)
    return source, archive, digest, commit


def test_exact_git_inputs_and_deterministic_bundle(artifact, tmp_path):
    source, archive, digest, commit = artifact
    (source / "services/operations/vidi_ops/server.py").write_text("dirty checkout")
    second = tmp_path / "second.tar"
    assert bundle.pack(source, second, "v1.2.3", commit) == digest
    assert archive.read_bytes() == second.read_bytes()
    with pytest.raises(ValueError):
        bundle.pack(source, second, "v1.2.3", "0" * 40)


def test_unpack_explicit_permissions_under_restrictive_umask(artifact, tmp_path):
    _, archive, digest, commit = artifact
    destination = tmp_path / "unpacked"
    old = os.umask(0o077)
    try:
        bundle.unpack(archive, digest, "v1.2.3", commit, destination)
    finally:
        os.umask(old)
    for path in destination.rglob("*"):
        assert path.stat().st_mode & 0o777 == (0o755 if path.is_dir() else 0o644)
    with pytest.raises(ValueError):
        bundle.unpack(archive, digest, "v1.2.3", commit, destination)


@pytest.mark.parametrize(
    "mutation",
    [
        "digest",
        "missing",
        "duplicate",
        "unexpected",
        "symlink",
        "hardlink",
        "traversal",
        "absolute",
        "oversized",
        "bytes",
        "manifest",
        "trailing",
        "mode",
        "commit",
    ],
)
def test_reject_invalid_artifact_before_materializing(artifact, tmp_path, mutation):
    _, archive, digest, commit = artifact
    if mutation == "digest":
        digest = "0" * 64
    elif mutation == "commit":
        commit = "0" * 40
    elif mutation == "trailing":
        archive.write_bytes(archive.read_bytes() + b"hidden")
        digest = bundle.sha(archive.read_bytes())
    else:
        entries = []
        with tarfile.open(archive) as source:
            for member in source:
                entries.append((member, source.extractfile(member).read()))
        if mutation == "missing":
            entries.pop()
        elif mutation == "duplicate":
            entries.append(entries[0])
        elif mutation in {
            "unexpected",
            "symlink",
            "hardlink",
            "traversal",
            "absolute",
            "oversized",
        }:
            name = {"traversal": "../escape", "absolute": "/escape"}.get(
                mutation, "secrets.env"
            )
            info = tarfile.TarInfo(name)
            info.mode = 0o644
            data = b"bad"
            if mutation in {"symlink", "hardlink"}:
                info.name = "services/operations/vidi_ops/extra.py"
                info.type = (
                    tarfile.SYMTYPE if mutation == "symlink" else tarfile.LNKTYPE
                )
                info.linkname = "../../escape"
                data = b""
            if mutation == "oversized":
                info.name = "dashboard/dist/large.js"
                data = b"x" * (bundle.MAX_FILE + 1)
            info.size = len(data)
            entries.append((info, data))
        else:
            index = next(
                i
                for i, (info, _) in enumerate(entries)
                if (info.name == "manifest.json") == (mutation == "manifest")
            )
            info, data = entries[index]
            if mutation == "mode":
                info.mode = 0o600
            else:
                data = (
                    data.replace(b'"format":1', b'"format":2')
                    if mutation == "manifest"
                    else b"mutated"
                )
                info.size = len(data)
            entries[index] = info, data
        with tarfile.open(archive, "w", format=tarfile.USTAR_FORMAT) as target:
            for info, data in entries:
                target.addfile(info, io.BytesIO(data))
        digest = bundle.sha(archive.read_bytes())
    destination = tmp_path / "never-installed"
    with pytest.raises((ValueError, KeyError)):
        bundle.unpack(archive, digest, "v1.2.3", commit, destination)
    assert not destination.exists()


class NativeFixture:
    def __init__(self, root):
        self.root = root
        self.source = root / "source"
        self.target = root / "opt/vidi-operations"
        self.bin = root / "bin"
        self.bin.mkdir(parents=True)
        for directory in (
            "etc/vidi",
            "etc/systemd/system",
            "var/lib",
            "source/deploy",
            "source/dashboard/dist/assets",
        ):
            (root / directory).mkdir(parents=True)
        shutil.copytree(
            ROOT / "services/operations",
            self.source / "services/operations",
            ignore=shutil.ignore_patterns("__pycache__", "tests"),
        )
        shutil.copytree(ROOT / "deploy/systemd", self.source / "deploy/systemd")
        (self.source / "dashboard/dist/index.html").write_text(
            '<html><script src="/assets/app.js"></script></html>'
        )
        (self.source / "dashboard/dist/assets/app.js").write_text(
            "console.log('usable')"
        )
        self.secret = root / "etc/vidi/operations.env"
        self.secret.write_text("SECRET=never-in-runtime\n")
        self.secret.chmod(0o600)
        self.identity = root / "etc/vidi/operations-executor.json"
        self.identity.write_text('{"token":"never-in-runtime"}')
        self.identity.chmod(0o600)
        script = (ROOT / "deploy/install-operations.sh").read_text()
        script = script.replace("[[ ${EUID:-$(id -u)} == 0 ]]", "[[ 0 == 0 ]]")
        for prefix in (
            "/opt/vidi-operations",
            "/etc/vidi",
            "/etc/systemd/system",
            "/var/lib",
        ):
            script = script.replace(prefix, str(root) + prefix)
        script = script.replace(
            '/usr/bin/python3 "$release_dir/services/operations/vidi_ops/ubuntu_apt_guard.py" configure',
            "apt-guard-fixture",
        )
        (self.source / "deploy/install-operations.sh").write_text(script)
        self.command(
            "install",
            """args = sys.argv[1:]
for flag in ("-o", "-g"):
    while flag in args:
        index = args.index(flag)
        del args[index:index+2]
os.execv("/usr/bin/install", ["install", *args])""",
        )
        self.command(
            "python3",
            """args = sys.argv[1:]
if args[:2] == ["-m", "venv"]:
    path = pathlib.Path(args[2]) / "bin"
    path.mkdir(parents=True)
    shutil.copyfile(__file__, path / "python")
    (path / "python").chmod(0o755)
elif args[:2] == ["-m", "pip"]:
    pass
else:
    os.execv(sys.executable, [sys.executable, *args])""",
        )
        self.command("runuser", "os.execvp(sys.argv[4], sys.argv[4:])")
        self.command(
            "systemctl",
            """args = sys.argv[1:]
with open(os.environ["FIXTURE_LOG"], "a") as log:
    log.write(" ".join(args) + "\\n")
current = pathlib.Path(os.environ["FIXTURE_TARGET"]) / "current"
if args[0] in {"restart", "is-active"} and current.is_symlink() and current.resolve().name == os.environ.get("BAD_VERSION"):
    sys.exit(1)""",
        )
        for command in ("useradd", "chown", "curl", "sleep", "apt-guard-fixture"):
            self.command(command, "pass")
        self.env = {
            **os.environ,
            "PATH": str(self.bin) + ":" + os.environ["PATH"],
            "FIXTURE_LOG": str(root / "systemctl.log"),
            "FIXTURE_TARGET": str(self.target),
        }
        for path in self.source.rglob("*"):
            path.chmod(0o700 if path.is_dir() else 0o600)

    def command(self, name, body):
        path = self.bin / name
        path.write_text(
            f"#!{sys.executable}\nimport os, pathlib, shutil, sys\n" + body + "\n"
        )
        path.chmod(0o755)

    def install(self, mode, version, bad=None):
        env = dict(self.env)
        if bad:
            env["BAD_VERSION"] = bad
        return subprocess.run(
            ["bash", str(self.source / "deploy/install-operations.sh"), mode, version],
            env=env,
            capture_output=True,
            text=True,
            umask=0o077,
            timeout=60,
            check=False,
        )

    def boot(self, version, dashboard=False):
        release = self.target / "releases" / version
        # The real interpreter imports installed code and serves installed static
        # assets. Platform commands alone are mocked; no host service is changed.
        code = "import vidi_ops.server"
        if dashboard:
            code += f"""
from pathlib import Path
from vidi_ops.store import Store
from fastapi.testclient import TestClient
app = vidi_ops.server.create_app(Store(Path({str(self.root / "boot.sqlite")!r})), 'https://ops.example.test', Path({str(release / "dashboard")!r}))
with TestClient(app) as client:
    assert client.get('/assets/app.js').text == "console.log('usable')"
"""
        result = subprocess.run(
            [sys.executable, "-c", code],
            cwd=release / "services/operations",
            env={**os.environ, "PYTHONDONTWRITEBYTECODE": "1"},
            capture_output=True,
            text=True,
            timeout=30,
            check=False,
        )
        assert result.returncode == 0, result.stderr
        for path in (release / "services/operations/vidi_ops").rglob("*"):
            assert path.stat().st_mode & 0o005 == (0o005 if path.is_dir() else 0o004)
        if dashboard:
            for path in (release / "dashboard").rglob("*"):
                assert path.stat().st_mode & 0o777 == (
                    0o755 if path.is_dir() else 0o644
                )


@pytest.mark.parametrize("mode", ["manager", "executor"])
def test_native_install_restrictive_source_and_umask(tmp_path, mode):
    host = NativeFixture(tmp_path)
    result = host.install(mode, "v1.2.3")
    assert result.returncode == 0, result.stderr
    host.boot("v1.2.3", mode == "manager")
    assert host.secret.stat().st_mode & 0o777 == 0o600
    assert host.identity.stat().st_mode & 0o777 == 0o600
    assert not list((host.target / "current").rglob("operations.env"))


@pytest.mark.parametrize("mode", ["manager", "executor"])
def test_readiness_failure_restores_bootable_immutable_previous(tmp_path, mode):
    host = NativeFixture(tmp_path)
    assert host.install(mode, "v1.2.2").returncode == 0
    assert host.install(mode, "v1.2.3").returncode == 0
    previous = host.target / "releases/v1.2.3"
    before = {
        str(p.relative_to(previous)): hashlib.sha256(p.read_bytes()).hexdigest()
        for p in previous.rglob("*")
        if p.is_file()
    }
    unit = host.root / (
        "etc/systemd/system/vidi-operations"
        + ("-executor" if mode == "executor" else "")
        + ".service"
    )
    original_unit = unit.read_bytes()
    result = host.install(mode, "v1.2.4", bad="v1.2.4")
    assert result.returncode == 70, result.stderr
    assert (host.target / "current").resolve() == previous
    assert (host.target / "venv").resolve() == previous / "venv"
    assert (host.target / "previous-release").read_text().strip().endswith("v1.2.2")
    assert unit.read_bytes() == original_unit
    assert before == {
        str(p.relative_to(previous)): hashlib.sha256(p.read_bytes()).hexdigest()
        for p in previous.rglob("*")
        if p.is_file()
    }
    host.boot("v1.2.3", mode == "manager")
    assert "restored and checked" in result.stderr


def test_version_cannot_be_overwritten_and_retention_protects_links(tmp_path):
    host = NativeFixture(tmp_path)
    for patch in range(7):
        assert host.install("manager", f"v1.2.{patch}").returncode == 0
    assert len(list((host.target / "releases").iterdir())) == 5
    assert (host.target / "current").resolve().name == "v1.2.6"
    assert Path((host.target / "previous-release").read_text().strip()).exists()
    (host.source / "services/operations/vidi_ops/server.py").write_text(
        "different bytes"
    )
    assert host.install("manager", "v1.2.6").returncode == 65
    host.boot("v1.2.6", True)


def test_staggered_failure_leaves_manager_new_application_old(tmp_path):
    manager = NativeFixture(tmp_path / "manager")
    executor = NativeFixture(tmp_path / "executor")
    app = tmp_path / "application-release"
    app.write_text("v1.2.3")
    for host, mode in ((manager, "manager"), (executor, "executor")):
        assert host.install(mode, "v1.2.3").returncode == 0
    assert manager.install("manager", "v1.2.4").returncode == 0
    assert executor.install("executor", "v1.2.4", bad="v1.2.4").returncode == 70
    assert (manager.target / "current").resolve().name == "v1.2.4"
    assert (executor.target / "current").resolve().name == "v1.2.3"
    assert app.read_text() == "v1.2.3"


def test_workflow_order_and_transport_contracts():
    workflow = yaml.safe_load((ROOT / ".github/workflows/release.yml").read_text())
    jobs = workflow["jobs"]
    assert jobs["operations-bundle"]["needs"] == "verification"
    assert "upgrade-operations-manager" in jobs["upgrade-operations-executor"]["needs"]
    assert "upgrade-operations-executor" in jobs["deploy-production"]["needs"]
    assert "production-smoke" in jobs["operations-convergence"]["needs"]
    assert "operations-convergence" in jobs["finalize-production-release"]["needs"]
    assert workflow["concurrency"]["group"] == "vidi-release"
    for name in (
        "upgrade-operations-manager",
        "upgrade-operations-executor",
        "deploy-production",
    ):
        assert "always()" not in jobs[name].get("if", "")
    for mode in ("manager", "executor"):
        job = jobs[f"upgrade-operations-{mode}"]
        assert job["environment"] == (
            "operations-manager" if mode == "manager" else "production"
        )
        step = job["steps"][-1]
        assert "HOST_FINGERPRINT" in step["env"]["OPS_SSH_FINGERPRINT"]
        script = step["run"]
        assert "pinned-ssh.py" in script
        assert "--upload dist/operations.tar" in script
        assert (
            script.index("sha256sum --check")
            < script.index(" unpack ")
            < script.index("install-operations.sh")
        )
        assert "needs.operations-bundle.outputs.digest" in script
        assert "VIDI_OPERATIONS_RELEASE_MANAGED=1" in script
        assert "token" not in script.lower()


@pytest.mark.parametrize("mode", ["manager", "executor"])
def test_managed_readiness_failure_and_same_active_release_retry(tmp_path, mode):
    import json

    host = NativeFixture(tmp_path)
    # Simulate only the remote readiness response, preserving the installer's
    # real transaction and its distinct expected-version / rollback invocations.
    shim = host.bin / "python3"
    text = shim.read_text().replace(
        'if args[:2] == ["-m", "venv"]:',
        """if args and args[0].endswith("/operations_release.py"):
    with open(os.environ["FIXTURE_LOG"], "a") as log:
        log.write("readiness " + " ".join(args[1:]) + "\\n")
    if "--release" in args and args[args.index("--release") + 1] == os.environ.get("BAD_READY"):
        sys.exit(1)
elif args[:2] == ["-m", "venv"]:""",
    )
    shim.write_text(text)
    host.env.update(
        VIDI_OPERATIONS_RELEASE_MANAGED="1",
        VIDI_OPERATIONS_COMMIT="a" * 40,
        VIDI_OPERATIONS_ORIGIN="https://ops.example.test",
        VIDI_OPERATIONS_HOST_ID="fixture-host",
    )

    def manifest(version, commit="a" * 40):
        (host.source / "manifest.json").write_text(
            json.dumps({"format": 1, "release": version, "commit": commit, "files": {}})
        )

    manifest("v1.2.3")
    assert host.install(mode, "v1.2.3").returncode == 0
    assert host.install(mode, "v1.2.3").returncode == 0
    manifest("v1.2.4")
    host.env["BAD_READY"] = "v1.2.4"
    result = host.install(mode, "v1.2.4")
    assert result.returncode == 70, result.stderr
    assert (host.target / "current").resolve().name == "v1.2.3"
    checks = [
        line
        for line in (host.root / "systemctl.log").read_text().splitlines()
        if line.startswith("readiness ")
    ]
    assert "--release v1.2.4" in checks[-2]
    assert "--release" not in checks[-1]
    assert "--since" in checks[-1]
    # Even after retention, the name-to-input identity binding survives.
    shutil.rmtree(host.target / "releases/v1.2.4")
    manifest("v1.2.4", "b" * 40)
    host.env["VIDI_OPERATIONS_COMMIT"] = "b" * 40
    result = host.install(mode, "v1.2.4")
    assert result.returncode != 0
    assert "identity was reused" in result.stderr
    assert (host.target / "current").resolve().name == "v1.2.3"


@pytest.mark.parametrize(
    "failure", ["upgrade-operations-manager", "upgrade-operations-executor"]
)
def test_workflow_failure_propagates_to_application_gate(failure):
    jobs = yaml.safe_load((ROOT / ".github/workflows/release.yml").read_text())["jobs"]
    results = {
        "verification": "success",
        "release": "success",
        "operations-bundle": "success",
    }
    for name in (
        "upgrade-operations-manager",
        "upgrade-operations-executor",
        "deploy-production",
    ):
        dependencies = jobs[name]["needs"]
        if any(results[dependency] != "success" for dependency in dependencies):
            results[name] = "skipped"
        else:
            results[name] = "failure" if name == failure else "success"
    assert results["deploy-production"] == "skipped"
    assert results["upgrade-operations-manager"] == (
        "failure" if failure.endswith("manager") else "success"
    )
    assert results["upgrade-operations-executor"] == (
        "skipped" if failure.endswith("manager") else "failure"
    )


@pytest.fixture
def pinned_transport():
    specification = importlib.util.spec_from_file_location(
        "pinned_transport", ROOT / "deploy/operations/pinned-ssh.py"
    )
    module = importlib.util.module_from_spec(specification)
    specification.loader.exec_module(module)
    return module


def offered_key(kind, marker):
    import base64

    raw = len(kind).to_bytes(4, "big") + kind.encode() + marker.encode()
    encoded = base64.b64encode(raw).decode()
    fingerprint = "SHA256:" + base64.b64encode(
        hashlib.sha256(raw).digest()
    ).decode().rstrip("=")
    return f"ignored-host {kind} {encoded}", fingerprint


def test_select_exact_pinned_ed25519_despite_server_ecdsa_preference(pinned_transport):
    ecdsa, _ = offered_key("ecdsa-sha2-nistp256", "server-first-key")
    ed25519, expected = offered_key("ssh-ed25519", "independently-verified-key")
    assert pinned_transport.select_key(ecdsa + "\n" + ed25519, expected) == tuple(
        ed25519.split()[1:]
    )
    with pytest.raises(ValueError, match="No unique host key"):
        pinned_transport.select_key(ecdsa, expected)
    with pytest.raises(ValueError, match="fingerprint is required"):
        pinned_transport.select_key(ed25519, "")
    with pytest.raises(ValueError, match="exceeds its limit"):
        pinned_transport.select_key("x" * 65537, expected)


@pytest.mark.parametrize("kind", ["ssh-ed25519", "ecdsa-sha2-nistp256", "ssh-rsa"])
@pytest.mark.parametrize("failure", [False, True])
def test_pinned_transport_retains_verification_and_cleans_credentials(
    tmp_path, monkeypatch, capsys, pinned_transport, kind, failure
):
    import subprocess

    offered, expected = offered_key(kind, "public-key-fixture")
    secret = "PRIVATE-KEY-CANARY"
    for name, value in {
        "OPS_SSH_HOST": "manager.example.test",
        "OPS_SSH_USER": "deployer",
        "OPS_SSH_KEY": secret,
        "OPS_SSH_FINGERPRINT": expected,
        "OPS_ORIGIN": "https://ops.example.test",
        "OPS_HOST_ID": "registered-host",
    }.items():
        monkeypatch.setenv(name, value)
    uploads = [tmp_path / "operations.tar", tmp_path / "operations-bundle.py"]
    for upload in uploads:
        upload.write_bytes(b"reviewed fixture")
    calls, temporary_paths = [], []

    def execute(command, **kwargs):
        calls.append(command)
        assert "OPS_SSH_KEY" not in kwargs["env"]
        assert secret not in repr(command)
        if command[0] == "ssh-keyscan":
            return subprocess.CompletedProcess(command, 0, offered, "")
        identity = Path(command[command.index("-i") + 1])
        assert identity.read_text() == secret + "\n"
        assert identity.stat().st_mode & 0o777 == 0o600
        assert identity.parent.stat().st_mode & 0o777 == 0o700
        temporary_paths.append(identity)
        assert "StrictHostKeyChecking=yes" in command
        assert "GlobalKnownHostsFile=/dev/null" in command
        assert "UpdateHostKeys=no" in command
        assert "IdentityAgent=none" in command
        assert f"HostKeyAlgorithms={pinned_transport.ALGORITHMS[kind]}" in command
        known = Path(
            next(
                arg.split("=", 1)[1]
                for arg in command
                if arg.startswith("UserKnownHostsFile=")
            )
        )
        assert known.read_text().strip() == "vidi-operations-pinned " + " ".join(
            offered.split()[1:]
        )
        return subprocess.CompletedProcess(
            command, 23 if failure else 0, secret, secret
        )

    monkeypatch.setattr(pinned_transport.subprocess, "run", execute)
    if failure:
        with pytest.raises(ValueError, match="private staging failed") as error:
            pinned_transport.transport(
                "/tmp/vidi-operations-123-1-manager", uploads, "true\n"
            )
        assert secret not in str(error.value)
        assert len(calls) == 2
    else:
        pinned_transport.transport(
            "/tmp/vidi-operations-123-1-manager", uploads, "true\n"
        )
        assert [call[0] for call in calls] == [
            "ssh-keyscan",
            "ssh",
            "scp",
            "scp",
            "ssh",
        ]
    assert all(not path.exists() for path in temporary_paths)
    output = capsys.readouterr()
    assert secret not in output.out + output.err


def test_unmatched_pin_never_authenticates_or_uploads(monkeypatch, pinned_transport):
    import subprocess

    offered, _ = offered_key("ssh-ed25519", "untrusted")
    _, expected = offered_key("ssh-ed25519", "trusted")
    for name, value in {
        "OPS_SSH_HOST": "manager.example.test",
        "OPS_SSH_USER": "deployer",
        "OPS_SSH_KEY": "secret",
        "OPS_SSH_FINGERPRINT": expected,
    }.items():
        monkeypatch.setenv(name, value)
    calls = []

    def execute(command, **kwargs):
        calls.append(command[0])
        return subprocess.CompletedProcess(command, 0, offered, "")

    monkeypatch.setattr(pinned_transport.subprocess, "run", execute)
    with pytest.raises(ValueError, match="No unique host key"):
        pinned_transport.transport(None, [], "true\n")
    assert calls == ["ssh-keyscan"]


def test_operations_recovery_guidance_uses_the_migrated_operations_origin():
    guide = (ROOT / "docs" / "operations-recovery.md").read_text(encoding="utf-8")

    assert "https://vidi.ilgax.dev" not in guide
    assert "OPERATIONS_ORIGIN=https://ops.vidi.ilgax.dev" in guide
    assert "VIDI_OPERATIONS_ORIGIN=https://ops.vidi.ilgax.dev" in guide
    assert "--origin https://ops.vidi.ilgax.dev --host-id" in guide
