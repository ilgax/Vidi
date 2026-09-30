import importlib.util
import os
import re
import stat
import subprocess
from pathlib import Path

import pytest


def _repo_root() -> Path:
    return Path(__file__).resolve().parents[3]


def _production_bundle(root: Path):
    spec = importlib.util.spec_from_file_location(
        "production_release_bundle",
        root / "deploy" / "production" / "release-bundle.py",
    )
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module


def test_production_bundle_ships_every_documented_certbot_hook(tmp_path):
    root = _repo_root()
    runbook = (root / "docs" / "proxy-certificates.md").read_text(encoding="utf-8")
    documented = sorted(
        set(re.findall(r"(deploy/certbot-renewal-[a-z-]+\.sh)", runbook))
    )

    assert documented == [
        "deploy/certbot-renewal-hook.sh",
        "deploy/certbot-renewal-post-hook.sh",
        "deploy/certbot-renewal-pre-hook.sh",
    ]

    bundle = _production_bundle(root)
    for name in documented:
        assert name in bundle.FILES

    # The bounded bundle packs and verifies the hooks with their real bytes.
    archive = tmp_path / "runtime-bundle.tar"
    digest = bundle.pack(root, archive, "v1.4.2", "a" * 40)
    _, files = bundle.verify(archive, digest, "v1.4.2")
    for name in documented:
        assert files[name] == (root / name).read_bytes()


def test_certificate_sync_uses_env_lineage_and_propagates_cert_init_failure():
    root = _repo_root()
    sync = (root / "deploy" / "sync-proxy-certificates.sh").read_text(encoding="utf-8")

    assert "export LETSENCRYPT_LIVE_DIR=" not in sync
    assert "--abort-on-container-exit" in sync
    assert "--exit-code-from cert-init" in sync
    assert "compose ps --status running --services" in sync
    assert sync.index("--exit-code-from cert-init") < sync.index("nginx -t")


def test_standalone_certbot_hooks_free_and_restore_proxy_port():
    root = _repo_root()
    pre = (root / "deploy" / "certbot-renewal-pre-hook.sh").read_text(encoding="utf-8")
    deploy = (root / "deploy" / "certbot-renewal-hook.sh").read_text(encoding="utf-8")
    post = (root / "deploy" / "certbot-renewal-post-hook.sh").read_text(
        encoding="utf-8"
    )

    marker = "/run/vidi-certbot-proxy-was-running"
    assert marker in pre
    assert marker in post
    assert "docker inspect" in pre
    assert "docker stop --time 30 proxy" in pre
    assert "docker start proxy" in post
    assert "sync-proxy-certificates.sh" in deploy


def test_certificate_hooks_have_valid_shell_syntax_and_are_documented():
    root = _repo_root()
    scripts = [
        root / "deploy" / "sync-proxy-certificates.sh",
        root / "deploy" / "sync-relay-certificates.sh",
        root / "deploy" / "certbot-renewal-pre-hook.sh",
        root / "deploy" / "certbot-renewal-hook.sh",
        root / "deploy" / "certbot-renewal-post-hook.sh",
    ]
    subprocess.run(["bash", "-n", *map(str, scripts)], check=True)

    runbook = (root / "docs" / "proxy-certificates.md").read_text(encoding="utf-8")
    assert "/renewal-hooks/pre/vidi-proxy" in runbook
    assert "/renewal-hooks/deploy/vidi-proxy" in runbook
    assert "/renewal-hooks/post/vidi-proxy" in runbook
def _make_certbot_lineage(root: Path, domain: str, san: str | None = None):
    """Create a realistic Certbot live/archive layout with live symlinks."""
    live = root / "live" / domain
    archive = root / "archive" / domain
    live.mkdir(parents=True)
    archive.mkdir(parents=True)
    certificate = archive / "fullchain1.pem"
    private_key = archive / "privkey1.pem"
    subject_alt_name = san or domain
    subprocess.run(
        [
            "openssl",
            "req",
            "-x509",
            "-newkey",
            "rsa:2048",
            "-nodes",
            "-keyout",
            str(private_key),
            "-out",
            str(certificate),
            "-days",
            "30",
            "-subj",
            f"/CN={domain}",
            "-addext",
            f"subjectAltName=DNS:{subject_alt_name}",
        ],
        check=True,
        capture_output=True,
    )
    os.symlink(f"../../archive/{domain}/fullchain1.pem", live / "fullchain.pem")
    os.symlink(f"../../archive/{domain}/privkey1.pem", live / "privkey.pem")
    return live


def _relay_sync_harness(tmp_path: Path) -> Path:
    """A writable runtime copy so helper tests never touch the repository."""
    repo = tmp_path / "runtime"
    (repo / "deploy").mkdir(parents=True)
    for name in (
        "sync-relay-certificates.sh",
        "relay-tls-generation.sh",
        "operations-lock.sh",
    ):
        (repo / "deploy" / name).write_bytes(
            (_repo_root() / "deploy" / name).read_bytes()
        )
    (repo / ".deploy").mkdir()
    return repo


def test_relay_renewal_routes_only_to_the_relay_tls_helper():
    root = _repo_root()
    hook = (root / "deploy" / "certbot-renewal-hook.sh").read_text(encoding="utf-8")
    relay = (root / "deploy" / "sync-relay-certificates.sh").read_text(
        encoding="utf-8"
    )
    generation = (root / "deploy" / "relay-tls-generation.sh").read_text(
        encoding="utf-8"
    )
    proxy = (root / "deploy" / "sync-proxy-certificates.sh").read_text(
        encoding="utf-8"
    )

    # Lineage name wins over any domain context so a combined panel certificate
    # can never skip proxy synchronization.
    assert 'basename "$lineage"' in hook
    assert "sync-relay-certificates.sh" in hook
    assert "sync-proxy-certificates.sh" in hook
    assert "RENEWED_DOMAINS" in hook

    # Certbot live symlinks are canonicalized, then restricted to this lineage.
    assert "realpath -e" in relay
    assert "allowed_archive=" in relay
    assert "escapes the Certbot lineage" in relay
    assert '-verify_hostname "$relay_domain"' in relay
    assert "DNS:$relay_domain" not in relay
    assert "do not match" in relay

    # Pair activation is one atomic pointer switch over versioned generations.
    assert "relay_tls_switch" in relay
    assert "relay_tls_baseline" in relay
    assert "relay_tls_prune" in relay
    assert "--force-recreate relay" in relay
    assert "docker exec relay /relay --healthcheck" in relay
    assert "install -o 65532 -g 65532 -m 0440" in generation
    assert "mv -Tf" in generation
    assert "generations/" in generation

    # Relay material must never enter the proxy volume and vice versa.
    assert "proxy_tls" not in relay
    assert "cert-init" not in relay
    assert "/etc/vidi/relay" not in proxy
    assert "sync-relay-certificates.sh" not in proxy
    # Numeric ownership is the contract; no host passwd entry is required.
    assert "/etc/passwd" not in relay
    compose = (root / "docker-compose.yml").read_text(encoding="utf-8")
    relay_service = compose[compose.index("\n  relay:\n") : compose.index("\n  backup:\n")]
    assert 'user: "65532:65532"' in relay_service
    assert "/etc/passwd" not in relay_service


def test_relay_sync_accepts_real_certbot_live_symlinks(tmp_path):
    root = tmp_path / "letsencrypt"
    live = _make_certbot_lineage(root, "relay.vidi.ilgax.dev")
    repo = _relay_sync_harness(tmp_path)
    tls = tmp_path / "relay-tls"
    tls.mkdir()
    result = subprocess.run(
        ["bash", str(repo / "deploy" / "sync-relay-certificates.sh")],
        env={
            **os.environ,
            "RENEWED_LINEAGE": str(live),
            "RELAY_TLS_DIRECTORY": str(tls),
        },
        capture_output=True,
        text=True,
    check=False,
    )
    assert result.returncode == 0, result.stderr
    current = tls / "current"
    assert current.is_symlink()
    target = current.resolve(strict=True)
    assert target.parent.name == "generations"
    assert (
        (target / "fullchain.pem").read_bytes()
        == (live / "fullchain.pem").resolve().read_bytes()
    )
    assert (
        (target / "privkey.pem").read_bytes()
        == (live / "privkey.pem").resolve().read_bytes()
    )
    assert stat.S_IMODE((target / "fullchain.pem").stat().st_mode) == 0o440
    assert stat.S_IMODE((target / "privkey.pem").stat().st_mode) == 0o440


def test_relay_sync_rejects_symlinks_escaping_the_lineage(tmp_path):
    root = tmp_path / "letsencrypt"
    live = _make_certbot_lineage(root, "relay.vidi.ilgax.dev")
    _make_certbot_lineage(root, "panel.example.com")
    repo = _relay_sync_harness(tmp_path)
    tls = tmp_path / "relay-tls"
    tls.mkdir()
    outside = tmp_path / "outside.pem"
    outside.write_text("not-a-cert")

    cases = {
        "absolute escape": str(outside),
        "cross-lineage archive": "../../archive/panel.example.com/fullchain1.pem",
    }
    for target in cases.values():
        (live / "fullchain.pem").unlink()
        os.symlink(target, live / "fullchain.pem")
        result = subprocess.run(
            ["bash", str(repo / "deploy" / "sync-relay-certificates.sh")],
            env={
                **os.environ,
                "RENEWED_LINEAGE": str(live),
                "RELAY_TLS_DIRECTORY": str(tls),
            },
            capture_output=True,
            text=True,
        check=False,
        )
        assert result.returncode != 0
        assert "escapes the Certbot lineage" in result.stderr
        assert not (tls / "current").exists()


def test_relay_sync_never_accepts_the_panel_lineage(tmp_path):
    root = tmp_path / "letsencrypt"
    panel = _make_certbot_lineage(root, "panel.example.com")
    repo = _relay_sync_harness(tmp_path)
    tls = tmp_path / "relay-tls"
    tls.mkdir()
    result = subprocess.run(
        ["bash", str(repo / "deploy" / "sync-relay-certificates.sh")],
        env={
            **os.environ,
            "RENEWED_LINEAGE": str(panel),
            "RELAY_TLS_DIRECTORY": str(tls),
        },
        capture_output=True,
        text=True,
    check=False,
    )
    assert result.returncode != 0
    assert "non-Relay lineage" in result.stderr
    assert not (tls / "current").exists()


def test_relay_generations_keep_pairs_consistent_across_failed_activation(tmp_path):
    root = tmp_path / "letsencrypt"
    live = _make_certbot_lineage(root, "relay.vidi.ilgax.dev")
    repo = _relay_sync_harness(tmp_path)
    tls = tmp_path / "relay-tls"
    tls.mkdir()
    certificate = (live / "fullchain.pem").resolve()
    private_key = (live / "privkey.pem").resolve()
    script = f"""
set -Eeuo pipefail
source "{repo}/deploy/relay-tls-generation.sh"
install_dir="{tls}"
source_pair() {{ printf '%s\\n%s\\n' "{certificate}" "{private_key}"; }}
first=$(relay_tls_stage "$install_dir" "{certificate}" "{private_key}")
relay_tls_switch "$install_dir" "$first"
test "$(relay_tls_current_target "$install_dir")" = "$first"
# A failed pointer switch leaves the previous generation active.
second=$(relay_tls_stage "$install_dir" "{certificate}" "{private_key}")
rm -f "$install_dir/current"
mkdir "$install_dir/current"
if relay_tls_switch "$install_dir" "$second"; then
  echo "switch unexpectedly succeeded" >&2
  exit 9
fi
rmdir "$install_dir/current"
relay_tls_switch "$install_dir" "$first"
test "$(relay_tls_current_target "$install_dir")" = "$first"
# Every staged generation is internally consistent.
for generation in "$install_dir"/generations/*; do
  cmp -s "$generation/fullchain.pem" "{certificate}"
  cmp -s "$generation/privkey.pem" "{private_key}"
done
"""
    result = subprocess.run(
        ["bash", "-c", script], capture_output=True, text=True, check=False
    )
    assert result.returncode == 0, result.stderr
    assert (tls / "current").is_symlink()


def _installed_hook_fixture(hooks_root: Path):
    hooks = hooks_root / "renewal-hooks"
    for phase in ("pre", "deploy", "post"):
        directory = hooks / phase
        directory.mkdir(parents=True)
        hook = directory / "vidi-proxy"
        hook.write_text(
            "#!/usr/bin/env bash\n"
            "exec bash /opt/vidi/deploy/sync-proxy-certificates.sh\n"
        )
        os.chmod(hook, 0o755)
    return hooks


def test_old_installed_certbot_hooks_are_upgraded_to_stable_wrappers(tmp_path):
    hooks_root = tmp_path / "letsencrypt"
    hooks = _installed_hook_fixture(hooks_root)
    environment = {
        **os.environ,
        "VIDI_CERTBOT_HOOKS_ROOT": str(hooks_root),
        "VIDI_ROOT": "/opt/vidi",
    }
    for _ in range(2):
        result = subprocess.run(
            ["bash", str(_repo_root() / "scripts" / "install-certbot-hooks")],
            env=environment,
            capture_output=True,
            text=True,
        check=False,
        )
        assert result.returncode == 0, result.stderr
    for phase in ("pre", "deploy", "post"):
        hook = hooks / phase / "vidi-proxy"
        content = hook.read_text(encoding="utf-8")
        assert f"certbot-renewal-{phase}-hook.sh" in content
        assert "sync-proxy-certificates.sh" not in content
        assert stat.S_IMODE(hook.stat().st_mode) == 0o755


def test_production_installer_ships_and_refreshes_certbot_hooks():
    root = _repo_root()
    installer = (root / "scripts" / "install-production-backup-runtime").read_text(
        encoding="utf-8"
    )
    helper = (root / "scripts" / "vidi-install-backup-runtime").read_text(
        encoding="utf-8"
    )
    dockerfile = (root / "scripts" / "Dockerfile").read_text(encoding="utf-8")
    deploy = (root / "deploy" / "production" / "deploy.sh").read_text(
        encoding="utf-8"
    )
    assert "install-certbot-hooks" in installer
    assert "install-certbot-hooks" in helper
    assert "install-certbot-hooks" in dockerfile
    assert "verify_certbot_hooks" in deploy
    assert "helper_supports_hooks" in deploy
    assert "install-certbot-hooks" in deploy


def test_relay_certificate_sync_is_in_the_bounded_bundle():
    root = _repo_root()
    bundle = _production_bundle(root)
    assert "deploy/sync-relay-certificates.sh" in bundle.FILES
    assert "deploy/relay-tls-generation.sh" in bundle.FILES
    assert "deploy/relay-control.compose.yml" not in bundle.FILES
    runbook = (root / "docs" / "proxy-certificates.md").read_text(encoding="utf-8")
    assert "sync-relay-certificates.sh" in runbook


@pytest.mark.parametrize(
    ("project", "content"),
    [
        # Current releases: Relay is a service of the base Compose project.
        ("docker-compose.yml", "services:\n  relay:\n    image: relay\n"),
        # A rollback may restore a release that ran Relay as its own project.
        ("deploy/relay.compose.yml", "services: {}\n"),
    ],
)
def test_failed_relay_activation_restores_the_previous_generation(
    tmp_path, project, content
):
    root = tmp_path / "letsencrypt"
    live = _make_certbot_lineage(root, "relay.vidi.ilgax.dev")
    repo = _relay_sync_harness(tmp_path)
    tls = tmp_path / "relay-tls"
    tls.mkdir()

    # A pre-generation deployment starts from the flat pair.
    previous = tmp_path / "previous"
    previous.mkdir()
    subprocess.run(
        [
            "openssl",
            "req",
            "-x509",
            "-newkey",
            "rsa:2048",
            "-nodes",
            "-keyout",
            str(previous / "privkey.pem"),
            "-out",
            str(previous / "fullchain.pem"),
            "-days",
            "30",
            "-subj",
            "/CN=relay.vidi.ilgax.dev",
            "-addext",
            "subjectAltName=DNS:relay.vidi.ilgax.dev",
        ],
        check=True,
        capture_output=True,
    )
    (tls / "fullchain.pem").write_bytes((previous / "fullchain.pem").read_bytes())
    (tls / "privkey.pem").write_bytes((previous / "privkey.pem").read_bytes())

    # Make the helper enter the restart path, then always report Relay unready.
    (repo / project).write_text(content)
    (repo / ".deploy" / "image-tag.env").write_text("VIDI_IMAGE_TAG=1.4.2\n")
    stub = tmp_path / "bin"
    stub.mkdir()
    calls = tmp_path / "docker-calls"
    (stub / "docker").write_text(
        "#!/usr/bin/env bash\n"
        f"printf '%s\\n' \"$*\" >> '{calls}'\n"
        "case \"$*\" in\n"
        "  *'ps --status running --services'*) echo relay; exit 0 ;;\n"
        "  *'exec relay /relay --healthcheck'*) exit 1 ;;\n"
        "  *) exit 0 ;;\n"
        "esac\n"
    )
    os.chmod(stub / "docker", 0o755)
    (stub / "sleep").write_text("#!/usr/bin/env bash\nexit 0\n")
    os.chmod(stub / "sleep", 0o755)

    result = subprocess.run(
        ["bash", str(repo / "deploy" / "sync-relay-certificates.sh")],
        env={
            **os.environ,
            "PATH": f"{stub}:{os.environ['PATH']}",
            "RENEWED_LINEAGE": str(live),
            "RELAY_TLS_DIRECTORY": str(tls),
        },
        capture_output=True,
        text=True,
    check=False,
    )
    assert result.returncode != 0
    assert "restored Relay TLS generation" in result.stderr
    active = (tls / "current").resolve(strict=True)
    renewed = (live / "fullchain.pem").resolve().read_bytes()
    assert (active / "fullchain.pem").read_bytes() == (previous / "fullchain.pem").read_bytes()
    assert (active / "privkey.pem").read_bytes() == (previous / "privkey.pem").read_bytes()
    assert (active / "fullchain.pem").read_bytes() != renewed
    recreated = [
        line
        for line in calls.read_text().splitlines()
        if "--force-recreate relay" in line
    ]
    assert recreated and all(f"-f {project}" in line for line in recreated)


def test_relay_sync_rejects_lookalike_san_hostnames(tmp_path):
    root = tmp_path / "letsencrypt"
    live = _make_certbot_lineage(
        root, "relay.vidi.ilgax.dev", san="relay.vidi.ilgax.dev.example.com"
    )
    repo = _relay_sync_harness(tmp_path)
    tls = tmp_path / "relay-tls"
    tls.mkdir()
    result = subprocess.run(
        ["bash", str(repo / "deploy" / "sync-relay-certificates.sh")],
        env={
            **os.environ,
            "RENEWED_LINEAGE": str(live),
            "RELAY_TLS_DIRECTORY": str(tls),
        },
        capture_output=True,
        text=True,
    check=False,
    )
    assert result.returncode != 0
    assert "does not cover relay.vidi.ilgax.dev" in result.stderr
    assert not (tls / "current").exists()
