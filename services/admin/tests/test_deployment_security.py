import os
import re
import subprocess
import tempfile
from pathlib import Path

import pytest


def _repo_root() -> Path:
    for parent in Path(__file__).resolve().parents:
        if (parent / "docker-compose.yml").is_file() and (parent / "services").is_dir():
            return parent
    pytest.skip(
        "Deployment security checks require the full repository checkout",
        allow_module_level=True,
    )


REPO_ROOT = _repo_root()
COMPOSE_FILE = REPO_ROOT / "docker-compose.yml"
DOCKERIGNORE = REPO_ROOT / ".dockerignore"
PROXY_CONFIG = REPO_ROOT / "services" / "proxy" / "vidi.conf"
DEV_PROXY_CONFIG = REPO_ROOT / "services" / "proxy" / "vidi.dev.conf"
PROXY_DOCKERFILE = REPO_ROOT / "services" / "proxy" / "Dockerfile"
PROXY_CI_DOCKERFILE = REPO_ROOT / "services" / "proxy" / "Dockerfile.ci"
CERT_INIT_SCRIPT = REPO_ROOT / "services" / "proxy" / "cert-init.sh"
ADMIN_ENTRYPOINT = REPO_ROOT / "services" / "admin" / "entrypoint.sh"
CORE_DB = REPO_ROOT / "services" / "core" / "internal" / "db" / "migrate.go"
CORE_HEALTH = REPO_ROOT / "services" / "core" / "internal" / "api" / "health.go"
CI_WORKFLOW = REPO_ROOT / ".github" / "workflows" / "ci.yml"
RELEASE_WORKFLOW = REPO_ROOT / ".github" / "workflows" / "release.yml"
BACKUP_DOCKERFILE = REPO_ROOT / "scripts" / "Dockerfile"
BACKUPCTL = REPO_ROOT / "scripts" / "backupctl"
SYSTEMD_DIR = REPO_ROOT / "deploy" / "systemd"
R2_POLICY_SCRIPT = REPO_ROOT / "scripts" / "configure-r2-retention.sh"
BACKUP_VERIFIER_COMPOSE = REPO_ROOT / "deploy" / "backup-verifier.compose.yml"
BACKUP_RECOVERY_COMPOSE = REPO_ROOT / "deploy" / "backup-recovery.compose.yml"
BACKUP_INTEGRATION_COMPOSE = REPO_ROOT / "scripts" / "tests" / "backup-compose.yml"
BACKUP_VERIFY_SCRIPT = REPO_ROOT / "deploy" / "verify-backup.sh"
IMAGE_TAG_LOADER = REPO_ROOT / "deploy" / "load-deployed-image-tag.sh"
BACKUP_WATCHDOG_SCRIPT = REPO_ROOT / "deploy" / "backup-watchdog.sh"
POSTGRES_HBA = REPO_ROOT / "deploy" / "postgres" / "pg_hba.conf"
BACKUP_RUNBOOK = REPO_ROOT / "docs" / "backup-recovery.md"
CERT_SYNC_SCRIPT = REPO_ROOT / "deploy" / "sync-proxy-certificates.sh"
PRODUCTION_DEPLOY_SCRIPT = REPO_ROOT / "deploy" / "production" / "deploy.sh"
ADMIN_CONFIG = REPO_ROOT / "services" / "admin" / "app" / "config.py"
ADMIN_MAIN = REPO_ROOT / "services" / "admin" / "app" / "main.py"
DEV_SCRIPT = REPO_ROOT / "scripts" / "dev.ps1"
PRODUCTION_RUNBOOK = REPO_ROOT / "docs" / "production-deployment.md"
PROXY_CERT_RUNBOOK = REPO_ROOT / "docs" / "proxy-certificates.md"


def test_ca_private_key_is_mounted_only_into_core_and_encrypted_backup_job():
    compose = COMPOSE_FILE.read_text(encoding="utf-8")
    mdm_block = compose.split("\n  mdm:\n", 1)[1].split("\n  proxy:\n", 1)[0]
    proxy_block = compose.split("\n  proxy:\n", 1)[1].split("\n  backup:\n", 1)[0]

    assert compose.count("./certs/vidi_ca.key:") == 2
    assert "./certs:/app/certs" not in compose
    assert "./certs:/etc/nginx/certs" not in compose
    assert "./certs/vidi_ca.crt:/app/certs/vidi_ca.crt:ro" in compose
    assert "./certs/vidi_ca.crt:/etc/nginx/certs/vidi_ca.crt:ro" in compose
    assert "vidi_ca.key" not in mdm_block
    assert "vidi_ca.key" not in proxy_block


def test_admin_shares_database_network_with_postgres():
    compose = COMPOSE_FILE.read_text(encoding="utf-8")
    admin_block = compose.split("\n  admin:\n", 1)[1].split("\n  core:\n", 1)[0]

    assert "      - backend\n      - data\n" in admin_block


def test_postgres_retains_only_the_entrypoint_capabilities_proven_by_day2():
    compose = COMPOSE_FILE.read_text(encoding="utf-8")
    postgres_block = compose.split("\n  postgres:\n", 1)[1].split("\n  admin:\n", 1)[0]

    assert "    cap_drop:\n      - ALL\n" in postgres_block
    for capability in ("CHOWN", "DAC_READ_SEARCH", "FOWNER", "SETGID", "SETUID"):
        assert f"      - {capability}\n" in postgres_block
    assert "DAC_OVERRIDE" not in postgres_block


def test_nanomdm_command_values_are_expanded_by_compose():
    compose = COMPOSE_FILE.read_text(encoding="utf-8")
    mdm_block = compose.split("\n  mdm:\n", 1)[1].split("\n  proxy:\n", 1)[0]

    assert "$${" not in mdm_block
    assert "-webhook-hmac-key ${NANOMDM_WEBHOOK_KEY}" in mdm_block
    assert "-api ${NANOMDM_API_KEY}" in mdm_block
    # Certificate authorization associations must be created at Authenticate
    # time only; retroactive association widens the spoofing surface for
    # existing enrollments and is not needed for fresh Vidi enrollments.
    assert "-retro" not in mdm_block


def test_nanomdm_receives_url_escaped_client_certificate():
    proxy = render_proxy()

    assert "X-Ssl-Client-Cert $ssl_client_escaped_cert" in proxy
    assert "X-Ssl-Client-Cert $ssl_client_raw_cert" not in proxy


def test_proxy_uses_production_domains_and_certificate_paths():
    proxy = render_proxy()
    source = PROXY_CONFIG.read_text(encoding="utf-8")

    assert "${VIDI_DOMAIN}" in source
    assert "${PANEL_DOMAIN}" in source
    assert "${MDM_DOMAIN}" in source
    assert "server_name vidi.example.com panel.example.com;" in proxy
    assert "server_name mdm.example.com;" in proxy
    assert "wss://vidi.example.com" in proxy
    assert "https://vidi.example.com" in proxy
    assert "proxy_cache off;" in proxy
    assert "map $request_uri $cache_control" in proxy
    assert 'default "";' in proxy
    assert "~^/api(?:/|\\?|$)" in proxy
    assert "~^/dns-query(?:/|\\?|$)" in proxy
    assert "~^/health(?:/|\\?|$)" in proxy
    assert "~^/healthz(?:/|\\?|$)" in proxy
    assert proxy.count("add_header Cache-Control $cache_control always;") == 2
    assert "add_header Cache-Control 'no-store" not in proxy
    assert "ssl_certificate /etc/nginx/tls/fullchain.pem;" in proxy
    assert "ssl_certificate_key /etc/nginx/tls/privkey.pem;" in proxy
    assert "/etc/letsencrypt" not in proxy


def test_proxy_serves_both_frontend_hostnames_without_cross_redirects():
    proxy = render_proxy()
    https_server = proxy.split("server_name vidi.example.com panel.example.com;", 1)[
        1
    ].split("server_name mdm.example.com;", 1)[0]
    http_server = proxy.split("listen 8080;", 1)[1].split("listen 8443 ssl;", 1)[0]

    assert "server_name vidi.example.com panel.example.com;" in proxy
    assert (
        "server_name vidi.example.com panel.example.com mdm.example.com;" in http_server
    )
    # Both HTTP hosts redirect only to HTTPS on the same incoming host.
    assert "return 301 https://$host$request_uri;" in http_server
    assert "return 301 https://vidi.example.com" not in proxy
    assert "return 301 https://panel.example.com" not in proxy
    assert "return 302" not in proxy
    assert "proxy_set_header Host $host;" in https_server
    # No catch-all host is introduced and both servers are explicit.
    assert "default_server" not in proxy
    assert "server_name _" not in proxy


def test_proxy_csp_allows_canonical_api_and_websocket_origin_only():
    proxy = render_proxy()

    assert (
        "connect-src 'self' https://vidi.example.com wss://vidi.example.com "
        "https://*.googleapis.com;" in proxy
    )
    assert "connect-src 'self' wss://panel.example.com" not in proxy
    assert "connect-src *" not in proxy
    assert "connect-src https:" not in proxy
    assert "connect-src wss:" not in proxy


def test_dashboard_source_html_has_no_csp_meta_element():
    html = (COMPOSE_FILE.parent / "dashboard" / "index.html").read_text(encoding="utf-8")

    assert "http-equiv" not in html
    assert "content-security-policy" not in html.lower()
    assert '<div id="app"></div>' in html


def test_proxy_worker_script_allowance_is_exact_and_worker_only():
    proxy = render_proxy()
    worker = (
        COMPOSE_FILE.parent / "dashboard" / "public" / "firebase-messaging-sw.js"
    ).read_text(encoding="utf-8")
    imports = re.findall(r"importScripts\('([^']+)'\)", worker)

    assert len(imports) == 2
    assert all("firebasejs/12.11.0/" in url for url in imports)
    assert "map $uri $vidi_firebase_worker_script_sources" in proxy
    assert (
        '    /firebase-messaging-sw.js "'
        + " ".join(imports)
        + '";'
        in proxy
    )
    # Only the exact worker map carries the third-party script sources.
    assert proxy.count("firebasejs/12.11.0") == 2
    assert proxy.count("https://www.gstatic.com") == 2

    dashboard = proxy.split("    server_name vidi.example.com panel.example.com;", 1)[
        1
    ].split("    server_name mdm.example.com;", 1)[0]
    mdm = proxy.split("    server_name mdm.example.com;", 1)[1]
    assert (
        "script-src 'self' https://*.firebaseio.com https://apis.google.com "
        "$vidi_firebase_worker_script_sources;" in dashboard
    )
    assert "worker-src 'self';" in dashboard
    assert "gstatic" not in mdm
    assert "$vidi_firebase_worker_script_sources" not in mdm
    assert "worker-src" not in mdm
    # One enforced policy per server block: no second, more restrictive policy
    # is added alongside the mapped one.
    assert dashboard.count("add_header Content-Security-Policy") == 1

    worker_location = re.search(
        r"location = /firebase-messaging-sw\.js\s*\{(.*?)\n\s*\}", dashboard, re.DOTALL
    )
    assert worker_location is not None
    assert "try_files $uri =404;" in worker_location.group(1)
    assert "add_header" not in worker_location.group(1)
    assert "proxy_pass" not in worker_location.group(1)


def test_proxy_worker_map_defaults_to_no_script_allowance():
    proxy = render_proxy()
    block = proxy.split("map $uri $vidi_firebase_worker_script_sources {", 1)[1].split(
        "}", 1
    )[0]

    assert block.count('default "";') == 1
    assert "~" not in block
    assert "*" not in block


def test_proxy_keeps_mdm_and_dns_blocks_unchanged():
    proxy = render_proxy()
    mdm = proxy.split("server_name mdm.example.com;", 1)[1].split(
        "server_name ${DNS_PUBLIC_HOST};", 1
    )[0]

    assert "ssl_client_certificate /etc/nginx/certs/vidi_ca.crt;" in mdm
    assert "ssl_verify_client optional;" in mdm
    assert "proxy_pass http://mdm:9000;" in mdm
    assert "proxy_set_header X-Ssl-Client-Cert $ssl_client_escaped_cert;" in mdm
    assert "location = /dns-query" in mdm
    dns = proxy.rsplit("server_name ${DNS_PUBLIC_HOST};", 1)[1]
    assert "ssl_verify_client" not in dns
    assert "ssl_client_certificate" not in dns


def test_specialized_service_domains_are_not_merged_into_vidi():
    compose = COMPOSE_FILE.read_text(encoding="utf-8")
    proxy = render_proxy()
    env_example = (REPO_ROOT / "docs" / ".env.example").read_text(encoding="utf-8")

    # MDM and DNS keep their own identities and default variables.
    assert "MDM_DOMAIN: ${MDM_DOMAIN:-mdm.example.com}" in compose
    assert (
        "MDM_SERVER_URL: ${MDM_SERVER_URL:-https://${MDM_DOMAIN:-mdm.example.com}}"
        in compose
    )
    assert "DNS_PUBLIC_HOST: ${DNS_PUBLIC_HOST:-dns.example.com}" in compose
    assert "DNS_PUBLIC_URL: ${DNS_PUBLIC_URL:-}" in compose
    assert "MDM_DOMAIN=mdm.example.com" in env_example
    assert "DNS_PUBLIC_HOST=dns.example.com" in env_example
    # No api subdomain is introduced and VIDI_DOMAIN is not substituted into
    # the MDM/DNS server blocks.
    assert "api.vidi" not in proxy
    assert "api.${VIDI_DOMAIN}" not in proxy
    mdm_block = proxy.split("server_name mdm.example.com;", 1)[1].split(
        "server_name ${DNS_PUBLIC_HOST};", 1
    )[0]
    assert "MDM_DOMAIN" not in mdm_block
    dns_block = proxy.rsplit("server_name ${DNS_PUBLIC_HOST};", 1)[1]
    assert "VIDI_DOMAIN" not in dns_block


def test_live_public_examples_use_the_canonical_vidi_identity():
    enrollment_smoke = (
        REPO_ROOT / "scripts" / "tests" / "test_enrollment.py"
    ).read_text(encoding="utf-8")

    assert "python test_enrollment.py https://vidi.example.com" in enrollment_smoke
    assert "panel.example.com" not in enrollment_smoke


def test_webauthn_rp_identity_is_deployment_config_only():
    source = (
        REPO_ROOT / "services" / "admin" / "app" / "routers" / "passkey.py"
    ).read_text(encoding="utf-8")

    assert "def _get_rp_params() -> tuple[str, str]:" in source
    rp_function = source.split("def _get_rp_params()", 1)[1].split("\ndef ", 1)[0]
    assert "request.headers" not in rp_function
    rp_params = source.split("def _get_rp_params()", 1)[1].split("\n    return ", 1)[1]
    assert rp_params.split("\n", 1)[0] == "settings.RP_ID, settings.RP_ORIGIN"


def test_dns_certificate_assertions_require_authenticated_proxy_provenance():
    compose = COMPOSE_FILE.read_text(encoding="utf-8")
    proxy = render_proxy()
    env_example = (REPO_ROOT / "docs" / ".env.example").read_text(encoding="utf-8")
    dns = compose.split("\n  dns:\n", 1)[1].split("\n  mdm-init:\n", 1)[0]
    panel = proxy.split("    server_name vidi.example.com panel.example.com;", 1)[
        1
    ].split("    server_name mdm.example.com;", 1)[0]
    mdm = proxy.split("    server_name mdm.example.com;", 1)[1]

    assert (
        "DNS_PROXY_AUTH_KEY: ${DNS_PROXY_AUTH_KEY:?DNS_PROXY_AUTH_KEY is required}"
        in dns
    )
    assert "ports:" not in dns
    assert 'proxy_set_header X-Vidi-Proxy-Auth "${DNS_PROXY_AUTH_KEY}";' in mdm
    assert 'proxy_set_header X-Vidi-Proxy-Auth "";' in panel
    assert 'proxy_set_header X-Vidi-Client-Cert "";' in panel
    assert "DNS_PROXY_AUTH_KEY=" in env_example


def test_core_websocket_origin_contract_has_production_default_and_dev_override():
    compose = COMPOSE_FILE.read_text(encoding="utf-8")
    dev_script = (COMPOSE_FILE.parent / "scripts" / "dev.ps1").read_text(
        encoding="utf-8"
    )
    core = compose.split("\n  core:\n", 1)[1].split("\n  dns:\n", 1)[0]

    assert (
        "WS_ALLOWED_ORIGINS: ${WS_ALLOWED_ORIGINS:-https://${VIDI_DOMAIN:-vidi.example.com},https://${PANEL_DOMAIN:-panel.example.com}}"
        in core
    )
    assert (
        "CORS_ORIGINS: ${CORS_ORIGINS:-https://${VIDI_DOMAIN:-vidi.example.com},https://${PANEL_DOMAIN:-panel.example.com}}"
        in core
    )
    assert (
        'WS_ALLOWED_ORIGINS = "http://localhost:5173,http://127.0.0.1:5173"'
        in dev_script
    )


def test_proxy_runs_unprivileged_with_isolated_tls_material():
    compose = COMPOSE_FILE.read_text(encoding="utf-8")
    dockerfile = PROXY_DOCKERFILE.read_text(encoding="utf-8")
    ci_dockerfile = PROXY_CI_DOCKERFILE.read_text(encoding="utf-8")
    dockerignore = DOCKERIGNORE.read_text(encoding="utf-8")
    cert_init = compose.split("\n  cert-init:\n", 1)[1].split("\n  proxy:\n", 1)[0]
    proxy_service = compose.split("\n  proxy:\n", 1)[1].split("\n  backup:\n", 1)[0]

    assert "nginxinc/nginx-unprivileged:1.27.5-alpine" in dockerfile
    assert "**/node_modules/" in dockerignore
    assert "**/dist/" in dockerignore
    assert "!dashboard/dist/" in dockerignore
    assert "!dashboard/dist/**" in dockerignore
    assert "USER 101:101" in dockerfile
    assert "EXPOSE 8080 8443" in dockerfile
    assert "nginxinc/nginx-unprivileged:1.27.5-alpine" in ci_dockerfile
    assert (
        "COPY services/proxy/cert-init.sh /usr/local/bin/vidi-cert-init"
        in ci_dockerfile
    )
    assert "USER 101:101" in ci_dockerfile
    assert "EXPOSE 8080 8443" in ci_dockerfile
    assert 'user: "101:101"' in proxy_service
    assert "read_only: true" in proxy_service
    assert "/etc/nginx/conf.d:size=1m,mode=0755,uid=101,gid=101" in proxy_service
    assert "/etc/nginx/templates/default.conf.template" in dockerfile
    assert "/etc/nginx/conf.d" not in dockerfile
    assert '      - "80:8080"' in proxy_service
    assert '      - "443:8443"' in proxy_service
    assert "      - ALL" in proxy_service
    assert "cap_add:" not in proxy_service
    assert "proxy_tls:/etc/nginx/tls:ro" in proxy_service
    assert "/etc/letsencrypt" not in proxy_service
    assert "condition: service_completed_successfully" in proxy_service

    assert 'user: "0:0"' in cert_init
    assert "network_mode: none" in cert_init
    assert "read_only: true" in cert_init
    assert "      - DAC_READ_SEARCH" in cert_init
    assert "      - CHOWN" in cert_init
    assert "/etc/letsencrypt:/etc/letsencrypt:ro" in cert_init
    assert "proxy_tls:/etc/nginx/tls" in cert_init


def test_core_reads_profile_signer_from_readonly_tls_volume_only():
    compose = COMPOSE_FILE.read_text(encoding="utf-8")
    core = compose.split("\n  core:\n", 1)[1].split("\n  dns:\n", 1)[0]

    assert "MDM_PROFILE_SIGN_CERT_PATH: /app/profile-signer/fullchain.pem" in core
    assert "MDM_PROFILE_SIGN_KEY_PATH: /app/profile-signer/privkey.pem" in core
    assert 'MDM_PROFILE_SIGNING_REQUIRED: "true"' in core
    assert "proxy_tls:/app/profile-signer:ro" in core
    assert compose.count("proxy_tls:/app/profile-signer:ro") == 1
    for service in ("admin", "dns", "mdm", "proxy", "backup"):
        block = compose.split(f"\n  {service}:\n", 1)[1]
        next_service = block.find("\n  ")
        if next_service >= 0:
            block = block[:next_service]
        assert "/app/profile-signer" not in block


def test_certificate_sync_validates_key_pair_before_atomic_replacement_and_reload():
    cert_init = CERT_INIT_SCRIPT.read_text(encoding="utf-8")
    sync = CERT_SYNC_SCRIPT.read_text(encoding="utf-8")
    production_deploy = PRODUCTION_DEPLOY_SCRIPT.read_text(encoding="utf-8")
    release_workflow = RELEASE_WORKFLOW.read_text(encoding="utf-8")

    assert "openssl x509" in cert_init
    assert "openssl pkey" in cert_init
    assert "cmp -s" in cert_init
    assert cert_init.index("cmp -s") < cert_init.index('mv -f "$fullchain_tmp"')
    assert cert_init.index("chmod 0440") < cert_init.index("chown 101:65534")
    assert "up --no-deps --force-recreate cert-init" in sync
    assert 'tag_file=".deploy/image-tag.env"' in sync
    assert '--env-file "$tag_file"' in sync
    assert sync.index("nginx -t") < sync.index("nginx -s reload")
    assert production_deploy.count("initialize_service cert-init") == 2
    assert "bash -n services/proxy/cert-init.sh" in release_workflow
    assert "bash -n deploy/sync-proxy-certificates.sh" in release_workflow
    assert "deploy/sync-proxy-certificates.sh" in release_workflow
    assert "deploy/certbot-renewal-hook.sh" in release_workflow
    assert "/etc/letsencrypt/live/panel.example.com" in cert_init
    assert "/etc/letsencrypt/live/panel.example.com" in sync
    assert (
        "MDM_SERVER_URL: ${MDM_SERVER_URL:-https://${MDM_DOMAIN:-mdm.example.com}}"
        in (COMPOSE_FILE.read_text(encoding="utf-8"))
    )


def test_backup_integration_uses_a_deterministic_minio_console_port():
    integration = BACKUP_INTEGRATION_COMPOSE.read_text(encoding="utf-8")
    minio = integration.split("\n  minio:\n", 1)[1].split("\n  backup-test:\n", 1)[0]

    assert 'command: ["server", "/data", "--console-address", ":9001"]' in minio


def test_admin_migration_failure_prevents_server_start():
    entrypoint = ADMIN_ENTRYPOINT.read_text(encoding="utf-8")

    assert "while ! alembic upgrade head" in entrypoint
    assert "exit 1" in entrypoint
    assert "exec uvicorn" in entrypoint
    assert entrypoint.index("exit 1") < entrypoint.index("exec uvicorn")


def test_core_waits_for_admin_migrations_and_checks_required_schema():
    compose = COMPOSE_FILE.read_text(encoding="utf-8")
    core = compose.split("\n  core:\n", 1)[1].split("\n  dns:\n", 1)[0]
    core_db = CORE_DB.read_text(encoding="utf-8")
    core_health = CORE_HEALTH.read_text(encoding="utf-8")

    assert "      admin:\n        condition: service_healthy" in core
    assert "      postgres:\n        condition: service_healthy" in core
    assert "      mdm-init:\n        condition: service_completed_successfully" in core
    assert "func CheckRequiredSchema" in core_db
    assert "column_name = 'removed_at'" in core_db
    assert "CheckRequiredSchema" in core_health


def test_production_rollback_downgrades_before_old_images_start():
    deploy = PRODUCTION_DEPLOY_SCRIPT.read_text(encoding="utf-8")
    rollback = deploy.split("rollback() {", 1)[1].split("\n}\n", 1)[0]

    assert "previous_db_revision" in rollback
    assert 'alembic downgrade "$previous_db_revision"' in rollback
    assert rollback.index(
        "compose stop --timeout 30 admin core dns mdm"
    ) < rollback.index("alembic downgrade")
    assert rollback.index("alembic downgrade") < rollback.index(
        "compose pull admin core dns mdm proxy backup"
    )
    assert rollback.index(
        "compose pull admin core dns mdm proxy backup"
    ) < rollback.index("health_gate")
    assert rollback.index('"$rollback_compatible" != true') < rollback.index(
        "alembic downgrade"
    )
    assert rollback.index("initialize_service mdm-init") < rollback.index(
        "start_writers"
    )


def test_compliance_deployment_contract_keeps_preflight_worker_free():
    main = (REPO_ROOT / "services/core/main.go").read_text(encoding="utf-8")
    dockerfile = (REPO_ROOT / "services/core/Dockerfile").read_text(encoding="utf-8")
    assert main.index("api.ValidateIOSComplianceConfiguration()") < main.index(
        "db.Init()"
    )
    assert main.index("api.ValidateIOSComplianceConfiguration()") < main.index(
        "sentry.Init("
    )
    assert "api.StartIOSComplianceWorker(bgCtx)" in main
    assert 'io.vidi.compliance-deployment-contract="observation-v1"' in dockerfile
    for workflow in (CI_WORKFLOW, RELEASE_WORKFLOW):
        assert "bash scripts/tests/deploy-rollback-rehearsal.sh" in workflow.read_text(
            encoding="utf-8"
        )


def test_proxy_overwrites_untrusted_forwarded_for_and_waits_for_core():
    proxy = render_proxy()
    compose = COMPOSE_FILE.read_text(encoding="utf-8")
    proxy_service = compose.split("\n  proxy:\n", 1)[1].split("\n  backup:\n", 1)[0]

    assert "$proxy_add_x_forwarded_for" not in proxy
    assert "proxy_set_header X-Forwarded-For $remote_addr;" in proxy
    # Two server blocks, two /dns-query locations each restating the header
    # so the DNS service still receives the real client IP.
    assert proxy.count("X-Forwarded-For $remote_addr") == 5
    assert "      core:\n        condition: service_healthy" in proxy_service


def test_proxy_limits_lock_image_uploads_before_admin_parses_them():
    for proxy_path in (PROXY_CONFIG, DEV_PROXY_CONFIG):
        proxy = proxy_path.read_text(encoding="utf-8")
        lock_image = proxy.split("location = /api/teacher/lock-image", 1)[1].split(
            "}", 1
        )[0]
        assert "client_max_body_size 6m" in lock_image
        assert (
            "proxy_pass http://day2_admin" in lock_image
            if proxy_path == DEV_PROXY_CONFIG
            else "proxy_pass http://admin:8000" in lock_image
        )


def test_critical_container_vulnerabilities_fail_build_workflow():
    workflow = CI_WORKFLOW.read_text(encoding="utf-8")

    assert "exit-code: '1'" in workflow
    assert "severity: CRITICAL" in workflow
    assert (
        "aquasecurity/trivy-action@ed142fd0673e97e23eac54620cfb913e5ce36c25" in workflow
    )
    assert "aquasecurity/trivy-action@master" not in workflow


def test_nanomdm_uses_separate_initialized_database():
    compose = COMPOSE_FILE.read_text(encoding="utf-8")
    core = compose.split("\n  core:\n", 1)[1].split("\n  dns:\n", 1)[0]
    mdm_init = compose.split("\n  mdm-init:\n", 1)[1].split("\n  mdm:\n", 1)[0]
    mdm = compose.split("\n  mdm:\n", 1)[1].split("\n  proxy:\n", 1)[0]
    dockerfile = (COMPOSE_FILE.parent / "services" / "mdm" / "Dockerfile").read_text(
        encoding="utf-8"
    )
    init_script = (COMPOSE_FILE.parent / "services" / "mdm" / "init-db.sh").read_text(
        encoding="utf-8"
    )

    assert "NANOMDM_POSTGRES_DB" in mdm_init
    assert "      context: ." in mdm_init
    assert "      dockerfile: services/mdm/Dockerfile" in mdm_init
    assert "service_completed_successfully" in mdm
    assert "dbname=${NANOMDM_POSTGRES_DB:-nanomdm}" in mdm
    assert "user=${NANOMDM_POSTGRES_USER:-nanomdm}" in mdm
    assert "password=${NANOMDM_POSTGRES_PASSWORD:" in mdm
    assert "user=${POSTGRES_USER}" not in mdm
    assert "NANOMDM_DATABASE_URL" in core
    assert "NANOMDM_READER_USER" in core
    assert "NANOMDM_READER_PASSWORD" in core
    assert "/build/storage/pgsql/schema.sql" in dockerfile
    assert "until pg_isready --dbname=postgres --quiet" in init_script
    assert 'ready_attempt" -ge 60' in init_script
    assert "within 120 seconds" in init_script
    assert "--single-transaction" in init_script
    assert "nanomdm_schema_meta" in init_script
    assert (
        "ALTER ROLE %I WITH LOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE NOREPLICATION"
        in init_script
    )
    assert "GRANT SELECT (id, identity_cert) ON TABLE devices" in init_script
    assert 'installed_version" != "$expected_version' in init_script


def test_nanomdm_image_and_health_are_immutable_and_storage_aware():
    compose = COMPOSE_FILE.read_text(encoding="utf-8")
    mdm = compose.split("\n  mdm:\n", 1)[1].split("\n  proxy:\n", 1)[0]
    dockerfile = (COMPOSE_FILE.parent / "services" / "mdm" / "Dockerfile").read_text(
        encoding="utf-8"
    )

    commit = "54b9eaf13b03e5f5b64965469964717347660fa5"
    assert dockerfile.count(commit) >= 2
    assert "git fetch --depth 1 origin" in dockerfile
    assert "git checkout --detach FETCH_HEAD" in dockerfile
    assert "git clone --depth 1 --branch" not in dockerfile
    assert "-X main.version=${NANOMDM_VERSION}" in dockerfile
    assert "http://localhost:9000/version" in mdm
    assert "SELECT version FROM nanomdm_schema_meta" in mdm
    assert "nc -z localhost 9000" not in mdm


def test_nanomdm_clients_use_compose_service_hostname():
    compose = COMPOSE_FILE.read_text(encoding="utf-8")
    core = compose.split("\n  core:\n", 1)[1].split("\n  dns:\n", 1)[0]
    client_sources = [
        COMPOSE_FILE.parent / "services" / "core" / "internal" / "api" / "mdm.go",
        COMPOSE_FILE.parent
        / "services"
        / "core"
        / "internal"
        / "monitor"
        / "monitor.go",
        COMPOSE_FILE.parent / "services" / "admin" / "app" / "config.py",
    ]

    assert "NANOMDM_API_URL: http://mdm:9000" in core
    assert "http://nanomdm:9000" not in compose
    for source in client_sources:
        text = source.read_text(encoding="utf-8")
        assert "http://mdm:9000" in text
        assert "http://nanomdm:9000" not in text


def test_proxy_routes_monitored_doh_and_waits_for_dns():
    proxy = render_proxy()
    compose = COMPOSE_FILE.read_text(encoding="utf-8")
    proxy_service = compose.split("\n  proxy:\n", 1)[1].split("\n  backup:\n", 1)[0]

    assert "location = /dns-query" in proxy
    assert "proxy_pass http://dns:8053" in proxy
    assert "      dns:\n        condition: service_healthy" in proxy_service


def test_proxy_routes_dev_portal_to_core():
    proxy = render_proxy()
    block = proxy.split("location /api/mdm/devportal/ {", 1)[1].split("}", 1)[0]
    assert "proxy_pass http://core:8002" in block
    internal = proxy.split("location ^~ /api/auth/passkey/internal/ {", 1)[1].split("}", 1)[0]
    assert "return 404" in internal
    # Both the panel and the MDM hostname forward /api to Admin.
    assert proxy.count("location ^~ /api/auth/passkey/internal/ {\n        return 404;") == 2
    policy = proxy.split("location /api/teacher/dev-controls/ {", 1)[1].split("}", 1)[0]
    assert "proxy_pass http://core:8002" in policy


def test_proxy_routes_android_play_apis_to_core_before_generic_admin_api():
    proxy = render_proxy()
    for route in (
        "/api/device/update-policy",
        "/api/mdm/update-policy",
        "/api/mdm/integrity/challenge",
        "/api/mdm/integrity/verify",
    ):
        blocks = re.findall(
            rf"location = {re.escape(route)}\s*\{{(.*?)\n\s*\}}",
            proxy,
            flags=re.DOTALL,
        )
        assert len(blocks) == 2
        assert all("limit_req zone=api burst=20 nodelay;" in block for block in blocks)
        assert all("proxy_pass http://core:8002" in block for block in blocks)

    admin_api = proxy.split("location /api {", 1)[1].split("}", 1)[0]
    assert "proxy_pass http://admin:8000" in admin_api


def test_proxy_doh_does_not_use_panel_ip_rate_limit():
    proxy = render_proxy()
    doh = proxy.split("location = /dns-query", 1)[1].split("}", 1)[0]

    assert "limit_req zone=api" not in doh
    assert "proxy_pass http://dns:8053" in doh


def test_proxy_mdm_doh_uses_mtls_and_panel_doh_clears_certificate_headers():
    proxy = render_proxy()
    panel = proxy.split("server_name vidi.example.com panel.example.com;", 1)[1].split(
        "server_name mdm.example.com;", 1
    )[0]
    mdm = proxy.split("server_name mdm.example.com;", 1)[1]
    panel_doh = re.search(r"location = /dns-query\s*\{(.*?)\n\s*\}", panel, re.DOTALL)
    mdm_doh = re.search(r"location = /dns-query\s*\{(.*?)\n\s*\}", mdm, re.DOTALL)
    assert panel_doh is not None
    assert mdm_doh is not None

    assert 'proxy_set_header X-Vidi-Client-Verify "";' in panel_doh.group(1)
    assert 'proxy_set_header X-Vidi-Client-Cert "";' in panel_doh.group(1)
    assert 'proxy_set_header X-Vidi-MTLS-Required "";' in panel_doh.group(1)
    assert "limit_req" not in panel_doh.group(1)
    assert "proxy_pass http://dns:8053" in mdm_doh.group(1)
    assert 'proxy_set_header X-Vidi-MTLS-Required "1";' in mdm_doh.group(1)
    assert "proxy_set_header X-Vidi-Client-Verify $ssl_client_verify;" in mdm_doh.group(
        1
    )
    assert (
        "proxy_set_header X-Vidi-Client-Cert $ssl_client_escaped_cert;"
        in mdm_doh.group(1)
    )
    assert "limit_req" not in mdm_doh.group(1)


def test_proxy_doh_locations_forward_the_real_client_ip():
    # A location-level proxy_set_header directive replaces the server-level
    # forwarding headers entirely (no inheritance), so both /dns-query routes
    # must repeat Host/X-Real-IP/X-Forwarded-For/X-Forwarded-Proto. Without
    # these, the DNS service would log the proxy's private address and the
    # device's last_ip telemetry would stay blank.
    proxy = render_proxy()
    panel = proxy.split("server_name vidi.example.com panel.example.com;", 1)[1].split(
        "server_name mdm.example.com;", 1
    )[0]
    mdm = proxy.split("server_name mdm.example.com;", 1)[1]
    panel_doh = re.search(r"location = /dns-query\s*\{(.*?)\n\s*\}", panel, re.DOTALL)
    mdm_doh = re.search(r"location = /dns-query\s*\{(.*?)\n\s*\}", mdm, re.DOTALL)
    assert panel_doh is not None
    assert mdm_doh is not None

    forwarding = [
        "proxy_set_header Host $host;",
        "proxy_set_header X-Real-IP $remote_addr;",
        "proxy_set_header X-Forwarded-For $remote_addr;",
        "proxy_set_header X-Forwarded-Proto $scheme;",
    ]
    for name, block in (("panel", panel_doh.group(1)), ("mdm", mdm_doh.group(1))):
        for directive in forwarding:
            assert directive in block, f"{name} /dns-query missing {directive}"


def test_proxy_doh_forwarding_headers_do_not_leak_client_headers():
    # Both routes must keep resisting caller-supplied forwarded headers: the
    # header is overwritten wholesale with the proxy's own RemoteAddr, never
    # appended to a caller-controlled chain, and never built from the
    # caller-supplied X-Forwarded-For. Each of the two server blocks and two
    # /dns-query locations restates X-Forwarded-For for a total of four.
    proxy = render_proxy()
    assert "$proxy_add_x_forwarded_for" not in proxy
    assert "$http_x_forwarded_for" not in proxy.split("\n  proxy_set_header Upgrade")[0]
    assert proxy.count("X-Forwarded-For $remote_addr") == 5


def test_proxy_mdm_rate_limit_is_certificate_scoped_and_preserves_admin_api():
    proxy = render_proxy()
    assert "map $ssl_client_fingerprint $mdm_limit_key" in proxy
    assert '""      $binary_remote_addr;' in proxy
    assert "default $ssl_client_fingerprint;" in proxy
    assert "limit_req_zone $mdm_limit_key zone=mdm:10m rate=10r/s;" in proxy

    mdm = proxy.split("server_name mdm.example.com;", 1)[1]
    mdm_path = re.search(r"location /mdm\s*\{(.*?)\n\s*\}", mdm, re.DOTALL)
    assert mdm_path is not None
    assert "limit_req zone=mdm burst=30 nodelay;" in mdm_path.group(1)
    assert "proxy_pass http://mdm:9000" in mdm_path.group(1)

    admin_api = proxy.split("location /api {", 1)[1].split("}", 1)[0]
    assert "proxy_pass http://admin:8000" in admin_api


def test_proxy_fix_issue_forbids_referrer_and_forwards_only_to_core():
    proxy = render_proxy()
    fix_issue = proxy.split("location /fix-issue/", 1)[1].split("}", 1)[0]
    assert "proxy_pass http://core:8002" in fix_issue
    assert "access_log off;" in fix_issue
    assert "limit_req zone=api" not in fix_issue
    assert "proxy_hide_header Referrer-Policy;" in fix_issue
    assert "add_header Referrer-Policy 'no-referrer' always;" in fix_issue


def test_proxy_routes_teacher_apis_to_their_owning_services():
    proxy = render_proxy()

    core_routes = proxy.split(
        "location ~ ^/api/teacher/(devices|operations|overview|blocks|app-blocking|access-requests|categories|incidents|system-incidents|alerts|maintenance|relay|android-update-policy)(?:/|$)",
        1,
    )[1].split("}", 1)[0]
    admin_routes = proxy.split("location /api/teacher {", 1)[1].split("}", 1)[0]
    lock_image = proxy.split("location = /api/teacher/lock-image", 1)[1].split("}", 1)[
        0
    ]

    assert "proxy_pass http://core:8002" in core_routes
    assert "proxy_pass http://admin:8000" in admin_routes
    assert "proxy_pass http://admin:8000" in lock_image

    # Exact path ownership for the overview aggregate, usage refresh, Media
    # Activity read, and media ingest matrix. Nginx evaluates regex locations
    # before the non-`^~` Admin teacher prefix, so the Core regex must match the
    # overview paths and must not capture the Admin media read.
    core_pattern = re.compile(
        r"^/api/teacher/(devices|operations|overview|blocks|app-blocking|access-requests|categories|incidents|system-incidents|alerts|maintenance|relay|android-update-policy)(?:/|$)"
    )
    assert core_pattern.search("/api/teacher/operations/lookup")
    assert core_pattern.search("/api/teacher/operations/op_fixture")
    assert core_pattern.search("/api/teacher/devices/device-1/operations")
    assert core_pattern.search("/api/teacher/overview/screen-time")
    assert core_pattern.search("/api/teacher/overview/usage-refresh")
    assert core_pattern.search("/api/teacher/devices/device-1/screen-time")
    assert not core_pattern.search("/api/teacher/media-activities")
    mdm_checkin = proxy.split("location /api/mdm/checkin {", 1)[1].split("}", 1)[0]
    assert "proxy_pass http://core:8002" in mdm_checkin
    assert "/api/mdm/checkin/media-activity".startswith("/api/mdm/checkin")


def test_proxy_healthcheck_does_not_require_public_tls():
    proxy = render_proxy()
    compose = COMPOSE_FILE.read_text(encoding="utf-8")
    http_server = proxy.split("server {", 1)[1].split("server {", 1)[0]
    proxy_service = compose.split("\n  proxy:\n", 1)[1].split("\n  backup:\n", 1)[0]

    assert "location = /healthz" in http_server
    assert 'return 200 "ok\\n"' in http_server
    assert "location /" in http_server
    assert "return 301 https://$host$request_uri" in http_server
    assert "http://127.0.0.1:8080/healthz" in proxy_service


def test_proxy_template_rendering_has_a_bounded_readonly_runtime_contract():
    compose = COMPOSE_FILE.read_text(encoding="utf-8")
    dockerfile = PROXY_DOCKERFILE.read_text(encoding="utf-8")
    ci_dockerfile = PROXY_CI_DOCKERFILE.read_text(encoding="utf-8")
    proxy_config = render_proxy()
    proxy_service = compose.split("\n  proxy:\n", 1)[1].split("\n  backup:\n", 1)[0]

    assert "read_only: true" in proxy_service
    assert "      - /tmp:size=32m,mode=1777\n" in proxy_service
    assert (
        "      - /etc/nginx/conf.d:size=1m,mode=0755,uid=101,gid=101\n" in proxy_service
    )
    assert "default.conf.template" in dockerfile
    assert "default.conf.template" in ci_dockerfile
    assert "DNS_PROXY_AUTH_KEY" in proxy_service
    assert 'proxy_set_header X-Vidi-Proxy-Auth "${DNS_PROXY_AUTH_KEY}";' in proxy_config
    assert "ci-dns-proxy-auth-key" not in dockerfile
    assert "ci-dns-proxy-auth-key" not in proxy_config
    assert (
        'test: ["CMD-SHELL", "wget --spider -q '
        'http://127.0.0.1:8080/healthz || exit 1"]' in proxy_service
    )


def test_tagged_release_requires_signed_production_android_artifact():
    workflow = RELEASE_WORKFLOW.read_text(encoding="utf-8")
    smoke = workflow.split("production-smoke:", 1)[1].split(
        "signed-apk-acceptance:", 1
    )[0]
    gradle = (COMPOSE_FILE.parent / "android" / "app" / "build.gradle.kts").read_text(
        encoding="utf-8"
    )
    root_gradle = (COMPOSE_FILE.parent / "android" / "build.gradle.kts").read_text(
        encoding="utf-8"
    )
    gitignore = (COMPOSE_FILE.parent / ".gitignore").read_text(encoding="utf-8")

    assert "assembleRelease" in workflow
    assert "assembleDebug" not in workflow
    assert "ANDROID_KEYSTORE_BASE64" in workflow
    assert "ANDROID_KEYSTORE_PASSWORD" in workflow
    assert "ANDROID_KEY_ALIAS" in workflow
    assert "ANDROID_KEY_PASSWORD" in workflow
    assert workflow.count("ANDROID_GOOGLE_SERVICES_JSON_BASE64") == 4
    assert workflow.count("secrets.ANDROID_GOOGLE_SERVICES_JSON_BASE64") == 2
    assert (
        workflow.count("prepare_google_services.py android/app/google-services.json")
        == 2
    )
    assert "python3 -m unittest android.ci.test_prepare_google_services" in workflow
    assert "alias(libs.plugins.google.services)" in gradle
    assert "alias(libs.plugins.google.services) apply false" in root_gradle
    assert "android/app/google-services.json" in gitignore
    assert "android/app/build/outputs/apk/release/app-release.apk" in workflow
    assert "  android-build:\n    needs: verification" in workflow
    assert "  release:\n    needs: verification" in workflow
    # Server deployment is independent; finalization is the convergence point.
    assert (
        "  deploy-production:\n    name: Deploy production\n    needs: [release, upgrade-operations-executor]"
        in workflow
    )
    assert (
        "  finalize-production-release:\n"
        "    name: Finalize production release\n"
        "    needs: [android-build, production-smoke, operations-convergence, publish-play-internal]"
        in workflow
    )
    finalizer = workflow.split("  finalize-production-release:", 1)[1].split(
        "  production-smoke:", 1
    )[0]
    assert '[[ "$PRODUCTION_SMOKE_RESULT" != success ]]' in finalizer
    assert 'test "$PRODUCTION_SMOKE_RESULT" = success' in finalizer
    assert "DEPLOY_RESULT" not in finalizer
    assert "needs.deploy-production.result" not in finalizer
    assert "environment: production" in workflow
    assert "environment: release-publication" in workflow
    assert "ANDROID_KEYSTORE_PATH" in gradle
    assert (
        'buildConfigField("String", "API_BASE_URL", "\\"$productionApiBase\\"")'
        in gradle
    )
    assert 'providers.environmentVariable("VIDI_VERSION_NAME")' in gradle
    assert 'providers.environmentVariable("VIDI_VERSION_CODE")' in gradle
    assert '.orElse("1.1.1")' in gradle
    assert ".orElse(1101)" in gradle
    assert "${GITHUB_REF_NAME#v}" in workflow
    assert "source deploy/production/android-version-code.sh" in workflow
    assert "android_version_code_for_version" in workflow
    assert 'grep -Fq "versionCode = ${VERSION_CODE}"' not in workflow
    assert 'grep -Fq "versionName = \\"${VERSION}\\""' not in workflow
    assert "VIDI_VERSION_NAME: ${{ steps.version.outputs.version }}" in workflow
    assert "VIDI_VERSION_CODE: ${{ steps.version.outputs.version_code }}" in workflow
    assert "ANDROID_RELEASE_CERT_SHA256" in workflow
    assert "Actual APK signing certificate SHA-256: $actual_cert" in workflow
    assert workflow.count("java-version: '17'") >= 2
    assert "apksigner" in workflow
    assert "apkanalyzer" in workflow
    assert '(cd android/dist && sha256sum "vidi-${GITHUB_REF_NAME}.apk"' in workflow
    assert 'if [[ "${GITHUB_REF_TYPE:-branch}" == "tag" ]]; then' in workflow
    assert "unzip -q \"$apk\" 'classes*.dex'" in workflow
    assert 'grep -aFq -- "${PRODUCTION_VIDI_URL%/}/"' in workflow
    assert "http://10\\.0\\.2\\.2:8000/" in workflow
    assert "https?://(localhost|" not in workflow
    assert 'strings "$dex_dir"/classes*.dex | grep' not in workflow
    assert 'strings "$apk"' not in workflow
    assert "Upgrade: websocket" in workflow
    assert "Sec-WebSocket-Key: dGhlIHNhbXBsZSBub25jZQ==" in workflow
    assert "${PRODUCTION_PANEL_URL}/api/ws?" not in workflow
    assert "mdm_status" in smoke
    assert "2*|4*)" in smoke
    assert "1*|2*|3*|4*)" not in smoke
    assert "GITHUB_STEP_SUMMARY" in workflow
    assert "prior android-release-apk artifact" in workflow
    assert "sayackac|sayackacnet" in workflow
    assert "\n            latest\n" not in workflow


def test_release_operator_docs_scope_certificate_secret_and_acceptance_order():
    docs = (COMPOSE_FILE.parent / "docs" / "production-deployment.md").read_text(
        encoding="utf-8"
    )

    assert "repository Actions secrets" in docs
    assert "not production environment secrets" in docs
    for secret in (
        "ANDROID_GOOGLE_SERVICES_JSON_BASE64",
        "ANDROID_KEYSTORE_BASE64",
        "ANDROID_KEYSTORE_PASSWORD",
        "ANDROID_KEY_ALIAS",
        "ANDROID_KEY_PASSWORD",
        "ANDROID_RELEASE_CERT_SHA256",
    ):
        assert f"`{secret}`" in docs
    assert "android-build` consumes them before any environment job or approval" in docs
    assert "exact artifact on API 33, API 35, and API 36 devices" in docs
    assert "does not publish a GitHub Release" in docs
    assert "deployment never counts as device acceptance" in docs


def test_android_ci_injects_firebase_config_without_committing_it():
    workflow = CI_WORKFLOW.read_text(encoding="utf-8")

    assert "ANDROID_GOOGLE_SERVICES_JSON_BASE64" in workflow
    assert (
        "android/ci/prepare_google_services.py android/app/google-services.json"
        in workflow
    )
    assert "if: always()" in workflow
    assert "rm -f app/google-services.json" in workflow


def test_tagged_release_verifies_every_module_before_signing_or_publication():
    workflow = RELEASE_WORKFLOW.read_text(encoding="utf-8")

    for job in (
        "verify-admin",
        "verify-go",
        "verify-dashboard",
        "verify-android",
        "verify-operations",
    ):
        assert f"  {job}:" in workflow
        assert f"      - {job}" in workflow

    assert "python -m pytest" in workflow
    assert workflow.count("go test ./...") == 3
    assert workflow.count("go vet ./...") == 3
    assert "npm run build" in workflow
    assert "android/gradlew -p android test" in workflow
    assert "bash scripts/tests/test_backupctl.sh" in workflow
    assert "docker compose config --quiet" in workflow
    assert "scripts/tests/backup-compose.yml up --build" in workflow
    assert "deploy/backup-verifier.compose.yml config --quiet" in workflow
    assert "deploy/backup-recovery.compose.yml config --quiet" in workflow

    assert "  android-build:\n    needs: verification" in workflow
    assert "  release:\n    needs: verification" in workflow
    assert (
        "android-build"
        not in workflow.split("  release:\n", 1)[1].split("    runs-on:", 1)[0]
    )
    assert (
        "  deploy-production:\n    name: Deploy production\n    needs: [release, upgrade-operations-executor]"
        in workflow
    )

    release_strategy = workflow.split("  release:\n", 1)[1].split("    steps:", 1)[0]
    assert "max-parallel: 3" in release_strategy
    assert "fail-fast: false" in release_strategy

    release_matrix = workflow.split("    matrix:", 1)[1]
    for service in ("admin", "core", "dns", "mdm", "proxy", "backup"):
        assert f"name: {service}" in release_matrix
    assert (
        "  production-smoke:\n    name: Public production smoke checks\n    needs: deploy-production"
        in workflow
    )
    assert (
        "  signed-apk-acceptance:\n    name: Manual signed APK acceptance\n    needs: finalize-production-release"
        in workflow
    )
    assert (
        "  publish-github-release:\n    name: Publish GitHub release\n    needs: [android-build, release, signed-apk-acceptance, finalize-production-release]"
        in workflow
    )
    assert "needs: publish-github-release" not in workflow
    assert "script_stop:" not in workflow


def test_production_domain_defaults_and_development_overrides_are_explicit():
    config = ADMIN_CONFIG.read_text(encoding="utf-8")
    main = ADMIN_MAIN.read_text(encoding="utf-8")
    ws = (COMPOSE_FILE.parent / "services/core/internal/api/ws.go").read_text(encoding="utf-8")
    dev_script = DEV_SCRIPT.read_text(encoding="utf-8")

    assert 'RP_ID: str = "panel.example.com"' in config
    assert 'RP_ORIGIN: str = "https://panel.example.com"' in config
    assert (
        'CORS_ORIGINS: str = "https://vidi.example.com,https://panel.example.com"'
        in config
    )
    assert 'MDM_SERVER_URL: str = "https://mdm.example.com"' in config
    assert 'or [settings.RP_ORIGIN.rstrip("/")]' in main
    assert 'expose_headers=["X-New-Token"]' in main
    assert 'os.Getenv("WS_ALLOWED_ORIGINS")' in ws
    assert '"http://localhost:5173"' not in ws
    assert 'RP_ID = "localhost"' in dev_script
    assert 'RP_ORIGIN = "http://localhost:5173"' in dev_script
    assert 'CORS_ORIGINS = "http://localhost:5173,http://127.0.0.1:5173"' in dev_script
    assert 'MDM_SERVER_URL = "http://localhost:8000"' in dev_script


def test_release_toolchain_and_operator_contract_are_pinned():
    root = COMPOSE_FILE.parent
    versions = (root / "android" / "gradle" / "libs.versions.toml").read_text(
        encoding="utf-8"
    )
    wrapper = (
        root / "android" / "gradle" / "wrapper" / "gradle-wrapper.properties"
    ).read_text(encoding="utf-8")
    properties = (root / "android" / "gradle.properties").read_text(encoding="utf-8")
    runbook = PRODUCTION_RUNBOOK.read_text(encoding="utf-8")
    proxy_runbook = PROXY_CERT_RUNBOOK.read_text(encoding="utf-8")

    assert 'agp = "8.10.1"' in versions
    assert "gradle-8.11.1-bin.zip" in wrapper
    assert "android.suppressUnsupportedCompileSdk" not in properties
    android_gradle = (root / "android" / "app" / "build.gradle.kts").read_text(
        encoding="utf-8"
    )
    assert "compileSdk = 36" in android_gradle
    assert "targetSdk = 36" in android_gradle
    assert "minSdk = 33" in android_gradle
    for marker in (
        "vidi.example.com",
        "panel.example.com",
        "mdm.example.com",
        "RP_ID",
        "RP_ORIGIN",
        "CORS_ORIGINS",
        "wss://vidi.example.com/api/ws",
        "Cloudflare",
        "Full (strict)",
        "passkey",
        "pre-deploy",
        "forward-only",
        "Android Developer Console",
        "ANDROID_PLAY_UPLOAD_CERT_SHA256",
    ):
        assert marker in runbook
    assert "/etc/letsencrypt/live/panel.example.com" in proxy_runbook


def test_proxy_restores_cloudflare_visitor_ip_only_from_trusted_ranges():
    proxy = render_proxy()

    assert "real_ip_header CF-Connecting-IP;" in proxy
    assert "real_ip_recursive on;" in proxy
    for cidr in (
        "173.245.48.0/20",
        "131.0.72.0/22",
        "2400:cb00::/32",
        "2c0f:f248::/32",
    ):
        assert f"set_real_ip_from {cidr};" in proxy
    assert proxy.index("real_ip_header CF-Connecting-IP;") < proxy.index(
        "limit_req_zone $binary_remote_addr"
    )


def test_backup_job_has_full_recovery_inputs_and_no_private_age_identity():
    compose = COMPOSE_FILE.read_text(encoding="utf-8")
    backup = compose.split("\n  backup:\n", 1)[1].split("\nnetworks:\n", 1)[0]
    dockerfile = BACKUP_DOCKERFILE.read_text(encoding="utf-8")
    backupctl = BACKUPCTL.read_text(encoding="utf-8")

    assert "profiles:\n      - backup" in backup
    assert "./.env:/recovery/.env:ro" in backup
    assert "./fcm_credentials.json:/recovery/fcm_credentials.json:ro" in backup
    assert "./certs/vidi_ca.key:/recovery/certs/vidi_ca.key:ro" in backup
    assert "backup_state:/var/lib/vidi-backup" in backup
    assert 'user: "1000:1000"' in backup
    assert "age-identity" not in backup
    assert "/secrets/backup-signing.key:ro" in backup
    assert "/secrets/backup-signing.pub:ro" in backup
    assert "BACKUP_SIGNING_KEY_FILE: /secrets/backup-signing.key" in backup
    assert "read_only: true" in backup
    assert "cap_drop:\n      - ALL" in backup
    assert "age" in dockerfile
    assert "minisign" in dockerfile
    assert 'ENTRYPOINT ["backup-entrypoint"]' in dockerfile
    assert 'CMD ["backupctl", "create"]' in dockerfile
    assert "rm -f /usr/local/bin/gosu" in dockerfile
    assert 'setpriv --reuid="$run_uid" --regid="$run_gid" --clear-groups' in (
        BACKUP_DOCKERFILE.parent / "backup-entrypoint.sh"
    ).read_text(encoding="utf-8")
    assert "export HOME=${BACKUP_HOME:-$state_dir}" in (
        BACKUP_DOCKERFILE.parent / "backup-entrypoint.sh"
    ).read_text(encoding="utf-8")
    assert "NANOMDM_POSTGRES_DB" in backupctl
    assert "pg_basebackup" in backupctl
    assert "pg_verifybackup" in backupctl
    assert "pg_dump" not in backupctl
    assert "pg_restore" not in backupctl
    assert 'minisign -S -s "$BACKUP_SIGNING_KEY_FILE"' in backupctl
    assert 'minisign -V -p "$BACKUP_SIGNING_PUBLIC_KEY_FILE"' in backupctl
    assert backupctl.index(
        'verify_signature "$encrypted" "$signature"'
    ) < backupctl.index("age --decrypt")
    assert "host replication all" in POSTGRES_HBA.read_text(encoding="utf-8")
    assert "hba_file=/etc/postgresql/vidi-pg_hba.conf" in compose
    assert "rclone delete" not in backupctl
    assert "rclone purge" not in backupctl


def test_backup_systemd_schedule_is_bounded_persistent_and_serialized():
    service = (SYSTEMD_DIR / "vidi-backup.service").read_text(encoding="utf-8")
    timer = (SYSTEMD_DIR / "vidi-backup.timer").read_text(encoding="utf-8")
    watchdog = (SYSTEMD_DIR / "vidi-backup-watchdog.service").read_text(
        encoding="utf-8"
    )

    assert "flock --nonblock" in service
    assert "backup backupctl create" in service
    assert "TimeoutStartSec=1h" in service
    assert "Restart=on-failure" in service
    assert "StartLimitBurst=3" in service
    assert "OnCalendar=*-*-* 00,06,12,18:15:00 UTC" in timer
    assert "Persistent=true" in timer
    watchdog_script = BACKUP_WATCHDOG_SCRIPT.read_text(encoding="utf-8")
    assert "ExecStart=/usr/bin/bash /opt/vidi/deploy/backup-watchdog.sh" in watchdog
    assert "backupctl freshness 25200" in watchdog_script


def test_r2_retention_policy_matches_recovery_contract():
    policy = R2_POLICY_SCRIPT.read_text(encoding="utf-8")

    assert "maxAgeSeconds:2592000" in policy
    assert "maxAgeSeconds:31622400" in policy
    assert "Expiration:{Days:31}" in policy
    assert "Expiration:{Days:370}" in policy
    assert "DaysAfterInitiation:1" in policy
    assert "R2_CONFIG_ACCESS_KEY_ID" in policy
    assert "CLOUDFLARE_API_TOKEN" in policy
    assert "put-bucket-lifecycle-configuration" in policy
    assert "get-bucket-lifecycle-configuration" in policy


def test_backup_verifier_and_recovery_runbook_match_restore_contract():
    verifier = BACKUP_VERIFIER_COMPOSE.read_text(encoding="utf-8")
    recovery = BACKUP_RECOVERY_COMPOSE.read_text(encoding="utf-8")
    verify_script = BACKUP_VERIFY_SCRIPT.read_text(encoding="utf-8")
    service = (SYSTEMD_DIR / "vidi-backup-verify.service").read_text(encoding="utf-8")
    timer = (SYSTEMD_DIR / "vidi-backup-verify.timer").read_text(encoding="utf-8")
    runbook = BACKUP_RUNBOOK.read_text(encoding="utf-8")

    assert (
        '["restore", "--snapshot", "latest", "--output-dir", "/restore-output"]'
        in verifier
    )
    assert '["verify-restored", "--output-dir", "/restore-output"]' in verifier
    assert "BACKUP_AGE_IDENTITY_FILE: /secrets/age.identity" in verifier
    assert "BACKUP_SIGNING_PUBLIC_KEY_FILE: /secrets/backup-signing.pub" in verifier
    assert "backup-signing.key" not in verifier
    assert "PGDATA: /restore/postgres-data" in verifier
    assert "RESTORE_POSTGRES_HOST: verifier-db" in verifier
    assert "read_only: true" in verifier
    assert "pull backup-materialize backup-verifier verifier-db" in verify_script
    assert "run --rm --no-deps backup-materialize" in verify_script
    assert "${VIDI_IMAGE_TAG:?VIDI_IMAGE_TAG is required}" in verifier
    assert "up --no-deps --detach --wait verifier-db" in verify_script
    assert "run --rm --no-deps backup-verifier" in verify_script
    assert "down --volumes --remove-orphans" in service
    assert "TimeoutStartSec=4h" in service
    assert "OnCalendar=Sun *-*-* 03:30:00 UTC" in timer
    assert "four hours" in runbook
    assert "pg_verifybackup" in runbook
    assert "BACKUP_RECOVERY_SIGNING_PUBLIC_KEY_HOST_FILE" in runbook
    assert "POSTGRES_DATA_VOLUME=vidi-recovered-postgres" in runbook
    assert "BACKUP_SIGNING_PUBLIC_KEY_FILE: /secrets/backup-signing.pub" in recovery
    assert "backup-signing.key" not in recovery
    assert "--postgres-data-dir" in recovery
    assert "recovered-postgres:/postgres-data" in recovery
    assert "Reissue public TLS certificates" in runbook
    assert "Rotate production R2 writer credentials" in runbook


def test_scheduled_backup_verification_resolves_a_pinned_tag_before_compose():
    loader = IMAGE_TAG_LOADER.read_text(encoding="utf-8")
    verify = BACKUP_VERIFY_SCRIPT.read_text(encoding="utf-8")
    watchdog = BACKUP_WATCHDOG_SCRIPT.read_text(encoding="utf-8")
    recovery = BACKUP_RECOVERY_COMPOSE.read_text(encoding="utf-8")
    verifier = BACKUP_VERIFIER_COMPOSE.read_text(encoding="utf-8")
    verify_service = (SYSTEMD_DIR / "vidi-backup-verify.service").read_text(
        encoding="utf-8"
    )
    watchdog_service = (SYSTEMD_DIR / "vidi-backup-watchdog.service").read_text(
        encoding="utf-8"
    )

    assert '"latest"' in loader
    assert "VIDI_IMAGE_TAG=latest" not in recovery
    assert "${VIDI_IMAGE_TAG:?VIDI_IMAGE_TAG is required}" in recovery
    assert "${VIDI_IMAGE_TAG:?VIDI_IMAGE_TAG is required}" in verifier
    assert "load-deployed-image-tag.sh" in verify
    assert "load-deployed-image-tag.sh" in watchdog
    assert 'docker compose --env-file "$VIDI_DEPLOYMENT_ENV_FILE"' in verify
    assert "--env-file .env" in watchdog
    assert (
        "Environment=VIDI_DEPLOYMENT_ENV_FILE=/opt/vidi/.deploy/image-tag.env"
        in verify_service
    )
    assert (
        "Environment=VIDI_DEPLOYMENT_ENV_FILE=/opt/vidi/.deploy/image-tag.env"
        in watchdog_service
    )
    assert "--env-file /opt/vidi/.deploy/image-tag.env" in verify_service

    with tempfile.TemporaryDirectory() as temp_dir:
        temp = Path(temp_dir)
        tag_file = temp / "image-tag.env"
        tag_file.write_text("VIDI_IMAGE_TAG=1.2.3\n", encoding="utf-8")
        compose_file = temp / "compose.yml"
        compose_file.write_text("services: {}\n", encoding="utf-8")
        log_file = temp / "docker.log"
        fake_bin = temp / "bin"
        fake_bin.mkdir()
        fake_docker = fake_bin / "docker"
        fake_docker.write_text(
            '#!/usr/bin/env bash\nprintf \'%s\\n\' "$*" >> "$FAKE_DOCKER_LOG"\n',
            encoding="utf-8",
        )
        fake_docker.chmod(0o755)
        # This contract isolates image-tag propagation. Real jq parsing and
        # success/failure receipts are exercised by verifier-report-rehearsal.sh.
        fake_jq = fake_bin / "jq"
        fake_jq.write_text(
            '#!/usr/bin/env bash\nprintf \'{"database_checks":"passed"}\\n\'\n',
            encoding="utf-8",
            newline="\n",
        )
        fake_jq.chmod(0o755)
        if os.name == "nt":
            # MSYS chmod cannot model Linux ownership in the Windows sandbox.
            # Keep fixture creation local; Linux permission handling stays in
            # the actual verifier shell rehearsal.
            fake_install = fake_bin / "install"
            fake_install.write_text(
                '#!/usr/bin/env bash\n[[ "$1 $2 $3" == "-d -m 700" ]] || exit 1\nmkdir -p -- "$4"\n',
                encoding="utf-8",
                newline="\n",
            )
            fake_install.chmod(0o755)
        env = os.environ.copy()
        env.update(
            {
                "PATH": f"{fake_bin}{os.pathsep}{env['PATH']}",
                "FAKE_DOCKER_LOG": str(log_file),
                "VIDI_DEPLOYMENT_ENV_FILE": str(tag_file),
                "BACKUP_VERIFY_COMPOSE_FILE": str(compose_file),
                "BACKUP_VERIFY_STATE_DIR": str(temp / "verifier-state"),
            }
        )
        bash_command = ["bash", str(BACKUP_VERIFY_SCRIPT)]
        if os.name == "nt":
            # Use Git Bash explicitly: Windows otherwise finds the WSL launcher
            # before PATH. Convert disposable fixture paths for MSYS.
            git_bash = Path(os.environ["ProgramFiles"]) / "Git/bin/bash.exe"
            bash_command = [
                str(git_bash),
                "-c",
                (
                    'export PATH="/usr/bin:/bin:$PATH"; '
                    'export PATH="$(cygpath -u "$1"):$PATH"; '
                    'export BACKUP_VERIFY_STATE_DIR="$(cygpath -u "$BACKUP_VERIFY_STATE_DIR")"; '
                    'exec bash "$2"'
                ),
                "--",
                str(fake_bin),
                str(BACKUP_VERIFY_SCRIPT),
            ]
        result = subprocess.run(
            bash_command,
            cwd=REPO_ROOT,
            env=env,
            capture_output=True,
            text=True,
            check=False,
        )
        assert result.returncode == 0, result.stderr
        calls = log_file.read_text(encoding="utf-8").splitlines()
        assert calls
        assert all(f"--env-file {tag_file}" in call for call in calls)

        bad_tag = temp / "bad-image-tag.env"
        bad_tag.write_text("VIDI_IMAGE_TAG=latest\n", encoding="utf-8")
        bad_env = {**env, "VIDI_DEPLOYMENT_ENV_FILE": str(bad_tag)}
        rejected = subprocess.run(
            bash_command,
            cwd=REPO_ROOT,
            env=bad_env,
            capture_output=True,
            text=True,
            check=False,
        )
        assert rejected.returncode != 0
        assert "mutable deployed image tag" in rejected.stderr

        missing_tag = temp / "missing-image-tag.env"
        missing_tag.write_text("OTHER=value\n", encoding="utf-8")
        missing_env = {**env, "VIDI_DEPLOYMENT_ENV_FILE": str(missing_tag)}
        missing = subprocess.run(
            bash_command,
            cwd=REPO_ROOT,
            env=missing_env,
            capture_output=True,
            text=True,
            check=False,
        )
        assert missing.returncode != 0
        assert "must contain exactly one VIDI_IMAGE_TAG" in missing.stderr


def test_runner_health_is_optional_dedicated_and_narrow():
    compose = COMPOSE_FILE.read_text(encoding="utf-8")
    core = compose.split("\n  core:\n", 1)[1].split("\n  dns:\n", 1)[0]
    assert "RUNNER_HEALTH_AUTH_KEY: ${RUNNER_HEALTH_AUTH_KEY:-}" in core
    source = (REPO_ROOT / "services/core/internal/api/runner_health.go").read_text(
        encoding="utf-8"
    )
    assert 'os.Getenv("RUNNER_HEALTH_AUTH_KEY")' in source
    assert "subtle.ConstantTimeCompare" in source
    assert "http.MaxBytesReader(w, r.Body, 8192)" in source
    assert "DisallowUnknownFields" in source
    assert "ObserveIncident(ctx, IncidentObservation" in source
    assert "incident_observation_receipts" in source
    for forbidden in (
        "DNS_PROXY_AUTH_KEY",
        "NANOMDM",
        "INSERT INTO incidents",
        "INSERT INTO incident_deliveries",
    ):
        assert forbidden not in source
    for proxy in (PROXY_CONFIG, DEV_PROXY_CONFIG):
        route = (
            proxy.read_text(encoding="utf-8")
            .split("location = /api/internal/runner-health {", 1)[1]
            .split("}", 1)[0]
        )
        assert "client_max_body_size 8k;" in route
        assert "proxy_pass http://core:8002;" in route


def test_runner_maintenance_is_installed_outside_application_checkout():
    service = (SYSTEMD_DIR / "vidi-runner-maintenance.service").read_text(
        encoding="utf-8"
    )
    timer = (SYSTEMD_DIR / "vidi-runner-maintenance.timer").read_text(encoding="utf-8")
    installer = (REPO_ROOT / "deploy/install-runner-maintenance.sh").read_text(
        encoding="utf-8"
    )
    assert "/opt/vidi" not in service + installer
    assert "EnvironmentFile=/etc/vidi/runner-maintenance.env" in service
    assert (
        "ExecStart=/usr/bin/bash /usr/local/lib/vidi/runner-maintenance.sh" in service
    )
    assert "OnBootSec=5min" in timer
    assert "OnCalendar=*:0/15" in timer
    assert "Persistent=true" in timer
    guard = (REPO_ROOT / "deploy/runner-job-guard.py").read_text(encoding="utf-8")
    assert 'prepare_config(config, mode)' in guard
    assert 'changes.append((config, config_content, 0o600))' in guard
    assert 'changes.append((policy, policy_content, 0o644))' in guard
    assert (
        'chmod 0600 "$dest/var/lib/vidi-runner-maintenance/maintenance.lock"'
        in installer
    )
    assert 'chmod 0644 "$dest/var/lib/vidi-runner-maintenance/host.lock"' in installer
    hook_commit = installer.index('python3 "$source_dir/runner-job-guard.py" --install')
    assert installer.index("install -m 0755") < hook_commit
    assert installer.index("install -m 0644") < hook_commit
    assert installer.index('--validate --install "$registry" --config') < hook_commit
    assert hook_commit < installer.index("systemctl daemon-reload")
    assert "systemctl enable --now vidi-runner-maintenance.timer" not in installer


def render_proxy():
    source = PROXY_CONFIG.read_text(encoding="utf-8")
    assert "${VIDI_DOMAIN}" in source and "${PANEL_DOMAIN}" in source
    assert "${MDM_DOMAIN}" in source
    for name, value in (
        ("${VIDI_DOMAIN}", "vidi.example.com"),
        ("${PANEL_DOMAIN}", "panel.example.com"),
        ("${MDM_DOMAIN}", "mdm.example.com"),
    ):
        source = source.replace(name, value)
    return source
