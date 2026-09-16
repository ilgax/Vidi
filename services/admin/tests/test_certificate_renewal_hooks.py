import subprocess
from pathlib import Path


def _repo_root() -> Path:
    return Path(__file__).resolve().parents[3]


def test_certificate_sync_uses_env_lineage_and_propagates_cert_init_failure():
    root = _repo_root()
    sync = (root / "deploy" / "sync-proxy-certificates.sh").read_text(
        encoding="utf-8"
    )

    assert "export LETSENCRYPT_LIVE_DIR=" not in sync
    assert "--abort-on-container-exit" in sync
    assert "--exit-code-from cert-init" in sync
    assert "compose ps --status running --services" in sync
    assert sync.index("--exit-code-from cert-init") < sync.index("nginx -t")


def test_standalone_certbot_hooks_free_and_restore_proxy_port():
    root = _repo_root()
    pre = (root / "deploy" / "certbot-renewal-pre-hook.sh").read_text(
        encoding="utf-8"
    )
    deploy = (root / "deploy" / "certbot-renewal-hook.sh").read_text(
        encoding="utf-8"
    )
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
        root / "deploy" / "certbot-renewal-pre-hook.sh",
        root / "deploy" / "certbot-renewal-hook.sh",
        root / "deploy" / "certbot-renewal-post-hook.sh",
    ]
    subprocess.run(["bash", "-n", *map(str, scripts)], check=True)

    runbook = (root / "docs" / "proxy-certificates.md").read_text(encoding="utf-8")
    assert "/renewal-hooks/pre/vidi-proxy" in runbook
    assert "/renewal-hooks/deploy/vidi-proxy" in runbook
    assert "/renewal-hooks/post/vidi-proxy" in runbook
