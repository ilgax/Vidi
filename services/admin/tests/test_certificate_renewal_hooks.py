import importlib.util
import re
import subprocess
from pathlib import Path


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


def test_relay_renewal_routes_only_to_the_relay_tls_helper():
    root = _repo_root()
    hook = (root / "deploy" / "certbot-renewal-hook.sh").read_text(encoding="utf-8")
    relay = (root / "deploy" / "sync-relay-certificates.sh").read_text(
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

    # Relay helper validates and installs only into the Relay directory.
    assert 'relay_domain="${RELAY_DOMAIN:-relay.vidi.ilgax.dev}"' in relay
    assert 'install_dir="${RELAY_TLS_DIRECTORY:-/etc/vidi/relay/tls}"' in relay
    assert "DNS:$relay_domain" in relay
    assert "do not match" in relay
    assert "install -o 65532 -g 65532 -m 0440" in relay
    assert "mv -f" in relay
    assert "mktemp -d" in relay
    assert "--force-recreate relay" in relay
    assert "docker exec relay /relay --healthcheck" in relay
    # Relay material must never enter the proxy volume and vice versa.
    assert "proxy_tls" not in relay
    assert "cert-init" not in relay
    assert "/etc/vidi/relay" not in proxy
    assert "sync-relay-certificates.sh" not in proxy
    # Numeric ownership is the contract; no host passwd entry is required.
    assert "/etc/passwd" not in relay
    compose = (root / "deploy" / "relay.compose.yml").read_text(encoding="utf-8")
    assert 'user: "65532:65532"' in compose
    assert "/etc/passwd" not in compose


def test_relay_certificate_sync_is_in_the_bounded_bundle():
    root = _repo_root()
    bundle = _production_bundle(root)
    assert "deploy/sync-relay-certificates.sh" in bundle.FILES
    assert "deploy/relay-control.compose.yml" not in bundle.FILES
    runbook = (root / "docs" / "proxy-certificates.md").read_text(encoding="utf-8")
    assert "sync-relay-certificates.sh" in runbook
