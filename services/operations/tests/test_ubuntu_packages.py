import json
from types import SimpleNamespace

import pytest
from vidi_ops import ubuntu_packages as packages


def package(**changes):
    value = SimpleNamespace(
        name="libexample",
        installed=SimpleNamespace(version="1.0"),
        candidate=SimpleNamespace(
            version="1.1",
            record={"SHA256": "a" * 64},
            origins=[
                SimpleNamespace(trusted=True, origin="Ubuntu", archive="noble-security")
            ],
        ),
        marked_delete=False,
        marked_downgrade=False,
        marked_reinstall=False,
    )
    for key, item in changes.items():
        setattr(value, key, item)
    return value


def describe(value):
    native = SimpleNamespace(
        apt_pkg=SimpleNamespace(version_compare=lambda a, b: (a > b) - (a < b))
    )
    return packages.describe_package(value, native)


def test_package_metadata_requires_trusted_security_origin_and_exact_checksum():
    value = package()
    assert describe(value) == {
        "name": "libexample",
        "installed": "1.0",
        "candidate": "1.1",
        "sha256": "a" * 64,
        "security": True,
    }
    for trusted, origin, archive in (
        (False, "Ubuntu", "noble-security"),
        (True, "ThirdParty", "noble-security"),
        (True, "Ubuntu", "noble-updates"),
        (True, "Ubuntu", "other-security"),
    ):
        value.candidate.origins = [
            SimpleNamespace(trusted=trusted, origin=origin, archive=archive)
        ]
        with pytest.raises(ValueError, match="trusted Ubuntu security origin"):
            describe(value)
    value = package()
    value.candidate.record = {"SHA256": "missing"}
    with pytest.raises(ValueError, match="checksum"):
        describe(value)


@pytest.mark.parametrize(
    "field", ["marked_delete", "marked_downgrade", "marked_reinstall"]
)
def test_security_inspection_rejects_destructive_package_plan(field):
    with pytest.raises(ValueError):
        describe(package(**{field: True}))


def test_release_dependencies_are_labelled_separately_from_security_updates():
    value = package(installed=None)
    value.candidate.origins[0].archive = "noble"
    assert describe(value)["security"] is False
    value.installed = SimpleNamespace(version="1.1")
    with pytest.raises(ValueError, match="downgrade or reinstall"):
        describe(value)


def test_package_report_is_bounded_json_without_long_log_lines():
    rows = [describe(package(name=f"libexample{i}")) for i in range(300)]
    report = {"format": 1, "packages": rows, "available": True}
    result = packages.report_json(report)
    assert json.loads(result) == report
    assert len(result.splitlines()) < 500 and max(map(len, result.splitlines())) < 4096
    with pytest.raises(ValueError, match="output bound"):
        packages.report_json({"packages": [{"oversized": "x" * 60000}]})


def test_native_inspection_failure_never_publishes_repository_credentials(
    monkeypatch, capsys
):
    def unavailable(*args, **kwargs):
        raise ValueError("https://private:password@example.test/repository")

    monkeypatch.setattr(packages, "inspect_packages", unavailable)
    monkeypatch.setattr(packages.sys, "argv", ["helper", "inspect"])
    assert packages.main() == 1
    output = capsys.readouterr()
    assert json.loads(output.out)["available"] is False
    assert "password" not in output.out + output.err


def test_index_evidence_expires_and_binds_sources_and_index_contents(tmp_path):
    path = tmp_path / "index.json"
    receipt = {
        "format": 1,
        "status": "succeeded",
        "completed_at": 1000.0,
        "sources": "a",
        "indexes": "b",
    }
    packages.write_index_receipt(path, receipt)
    assert packages.index_evidence(path, "a", "b", 1001)["index_freshness"] == "fresh"
    for sources, indexes, now in [
        ("changed", "b", 1001),
        ("a", "changed", 1001),
        ("a", "b", 999),
        ("a", "b", 22601),
    ]:
        assert (
            packages.index_evidence(path, sources, indexes, now)["index_freshness"]
            == "unverified"
        )
    for malformed in ["null", "[]", "invalid", "{}"]:
        path.write_text(malformed)
        assert (
            packages.index_evidence(path, "a", "b", 1001)["index_freshness"]
            == "unverified"
        )


def test_private_index_digest_detects_content_not_only_modification_time(tmp_path):
    import os

    path = tmp_path / "private-user-password-index"
    path.write_text("original")
    stat = path.stat()
    before = packages.private_digest([path])
    path.write_text("modified")
    os.utime(path, ns=(stat.st_atime_ns, stat.st_mtime_ns))
    assert packages.private_digest([path]) != before
    assert len(before) == 64 and "password" not in before
    with pytest.raises(ValueError, match="bound"):
        packages.private_digest([path] * 513)


def test_partial_refresh_errors_are_not_accepted_or_disclosed(monkeypatch):
    def run(command, **kwargs):
        assert command[0] == "/usr/bin/apt-get" and command[-1] == "update"
        assert "APT::Update::Error-Mode=any" in command
        assert "Acquire::AllowInsecureRepositories=false" in command
        assert "Acquire::https::Verify-Peer=true" in command
        assert kwargs["stdout"] == kwargs["stderr"] == packages.subprocess.DEVNULL
        return SimpleNamespace(returncode=100)

    monkeypatch.setattr(packages.subprocess, "run", run)
    with pytest.raises(ValueError, match="completely"):
        packages.refresh_indexes()


def test_failed_refresh_invalidates_previous_freshness_before_native_lock(
    tmp_path, monkeypatch
):
    path = tmp_path / "index.json"
    packages.write_index_receipt(
        path,
        {
            "format": 1,
            "status": "succeeded",
            "completed_at": 1000.0,
            "sources": "a",
            "indexes": "b",
        },
    )
    config = SimpleNamespace(
        find_dir=lambda key: (
            str(packages.LISTS) + "/"
            if key == "Dir::State::lists"
            else str(packages.SOURCES / "sources.list.d") + "/"
        ),
        find_file=lambda _: str(packages.SOURCES / "sources.list"),
    )

    def locked():
        raise ValueError("APT is locked")

    native = SimpleNamespace(apt_pkg=SimpleNamespace(config=config, SystemLock=locked))
    monkeypatch.setattr(packages, "native_tools", lambda: native)
    monkeypatch.setattr(packages, "set_policy", lambda _: None)
    with pytest.raises(ValueError, match="locked"):
        packages.inspect_packages(path, refresh=True)
    assert (
        packages.index_evidence(path, "a", "b", 1001)["index_freshness"] == "unverified"
    )


@pytest.mark.parametrize(
    "setting",
    [
        "Trusted: yes",
        "Trusted:\n yes",
        "Allow-Insecure: true",
        "Check-Valid-Until: no",
        "deb [trusted=yes] https://example.test noble main",
    ],
)
def test_source_options_cannot_bypass_repository_verification(
    tmp_path, monkeypatch, setting
):
    source_dir = tmp_path / "sources.list.d"
    source_dir.mkdir()
    (source_dir / "ubuntu.sources").write_text(setting)
    monkeypatch.setattr(packages, "SOURCES", tmp_path)
    with pytest.raises(ValueError, match="Insecure APT source"):
        packages.source_digest()
