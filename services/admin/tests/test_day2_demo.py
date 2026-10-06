import json
import os
import re
import shutil
import subprocess
import tempfile
from pathlib import Path

import pytest


def _root() -> Path:
    for parent in Path(__file__).resolve().parents:
        if (parent / "docker-compose.yml").is_file() and (parent / "services").is_dir():
            return parent
    pytest.skip(
        "Day 2 checks require the full repository checkout", allow_module_level=True
    )


def test_local_and_ci_ruff_versions_match():
    pre_commit = (_root() / ".pre-commit-config.yaml").read_text(encoding="utf-8")
    lint_workflow = (_root() / ".github" / "workflows" / "ci.yml").read_text(
        encoding="utf-8"
    )
    local_match = re.search(
        r"ruff-pre-commit\s+rev:\s+v([0-9.]+)", pre_commit, re.DOTALL
    )
    ci_match = re.search(r"ruff==([0-9.]+)", lint_workflow)

    assert local_match is not None
    assert ci_match is not None
    assert local_match.group(1) == ci_match.group(1)


def _render_day2_compose() -> dict:
    docker = shutil.which("docker")
    if docker is None:
        pytest.skip(
            "Day 2 Compose validation requires a Docker-enabled test environment"
        )
    safe_values = [
        "POSTGRES_DB=vidi",
        "POSTGRES_USER=vidi",
        "POSTGRES_PASSWORD=test-postgres-password",
        "NANOMDM_POSTGRES_DB=nanomdm",
        "NANOMDM_POSTGRES_USER=nanomdm",
        "NANOMDM_POSTGRES_PASSWORD=test-nanomdm-password",
        "NANOMDM_READER_USER=vidi_core_nanomdm",
        "NANOMDM_READER_PASSWORD=test-reader-password",
        "SECRET_KEY=test-secret-key",
        "DEV_PASSWORD=test-dev-password",
        "DNS_API_KEY=test-dns-api-key",
        "DNS_PROXY_AUTH_KEY=test-dns-proxy-auth-key-0123456789abcdef",
        "INTERNAL_API_KEY=test-internal-api-key",
        "NANOMDM_WEBHOOK_KEY=test-webhook-key",
        "NANOMDM_API_KEY=test-nanomdm-api-key",
        "DAY2_TEST_SENTINEL=isolated",
    ]
    with tempfile.TemporaryDirectory() as temp_dir:
        env_file = Path(temp_dir) / "render.env"
        safe_values.append(f"DAY2_ENV_FILE={env_file.as_posix()}")
        safe_env = "\n".join(safe_values)
        env_file.write_text(safe_env, encoding="utf-8")
        render_environment = os.environ.copy()
        render_environment.pop("COMPOSE_PROFILES", None)
        render_environment.update(entry.split("=", 1) for entry in safe_values)
        render_environment["DAY2_ENV_FILE"] = env_file.as_posix()
        result = subprocess.run(
            [
                docker,
                "compose",
                "--project-name",
                "vidi-day2",
                "--env-file",
                str(env_file),
                "-f",
                str(_root() / "docker-compose.yml"),
                "-f",
                str(_root() / "docker-compose.dev.yml"),
                "config",
                "--format",
                "json",
            ],
            check=True,
            capture_output=True,
            text=True,
            env=render_environment,
        )
    return json.loads(result.stdout)


def test_day2_compose_is_fully_isolated():
    config = _render_day2_compose()
    services = config["services"]

    assert set(services) == {
        "postgres",
        "admin",
        "core",
        "dns",
        "mdm-init",
        "mdm",
        "dev-gateway",
        "dashboard-dev",
    }
    assert services["admin"]["image"] == "vidi-day2-admin:local"
    assert services["core"]["image"] == "vidi-day2-core:local"
    assert services["dns"]["image"] == "vidi-day2-dns:local"
    assert services["mdm"]["image"] == "vidi-day2-mdm:local"
    assert services["mdm-init"]["image"] == "vidi-day2-mdm:local"
    assert all(
        service["container_name"].startswith("vidi-day2-")
        for service in services.values()
    )
    assert set(services["postgres"]["cap_add"]) == {
        "CHOWN",
        "DAC_READ_SEARCH",
        "FOWNER",
        "SETGID",
        "SETUID",
    }
    assert services["postgres"]["cap_drop"] == ["ALL"]
    assert all(
        services[service_name]["environment"]["DAY2_TEST_SENTINEL"] == "isolated"
        for service_name in ("admin", "core", "dns", "mdm-init", "mdm")
    )
    assert services["dev-gateway"]["ports"][0]["host_ip"] == "127.0.0.1"
    assert services["dashboard-dev"]["ports"][0]["host_ip"] == "127.0.0.1"
    assert "healthcheck" in services["dashboard-dev"]
    assert all(
        volume["name"].startswith("vidi-day2-") for volume in config["volumes"].values()
    )
    assert all(
        network["name"].startswith("vidi-day2-")
        for network in config["networks"].values()
    )


def test_admin_image_normalizes_its_linux_entrypoint():
    dockerfile = (_root() / "services" / "admin" / "Dockerfile").read_text(
        encoding="utf-8"
    )

    assert "sed -i 's/\\r$//' /app/entrypoint.sh" in dockerfile
    assert "chmod 0555 /app/entrypoint.sh" in dockerfile
    assert dockerfile.index("sed -i") < dockerfile.index("USER 65534")


def test_day2_gateway_preserves_route_ownership_and_websocket_upgrade():
    gateway = (_root() / "services" / "proxy" / "vidi.dev.conf").read_text(
        encoding="utf-8"
    )

    assert "listen 8080;" in gateway
    assert "location = /health {" in gateway
    assert "location = /dns-query {" in gateway
    assert "resolver 127.0.0.11 valid=5s ipv6=off;" in gateway
    assert "server core:8002 resolve;" in gateway
    assert "server dns:8053 resolve;" in gateway
    assert "server admin:8000 resolve;" in gateway
    assert "proxy_pass http://day2_dns;" in gateway
    assert "location /api/mdm/enroll {" in gateway
    assert "location /api/mdm/checkin {" in gateway
    assert "location /api/ws {" in gateway
    assert "proxy_set_header Upgrade $http_upgrade;" in gateway
    assert (
        "location ~ ^/api/teacher/(devices|operations|overview|blocks|app-blocking|access-requests|categories|incidents|system-incidents|alerts|maintenance|relay)(?:/|$)"
        in gateway
    )
    assert "proxy_pass http://day2_core;" in gateway
    assert "location /api/teacher {" in gateway
    assert "proxy_pass http://day2_admin;" in gateway
    assert "ssl_certificate" not in gateway
    assert "/etc/letsencrypt" not in gateway

    # Development gateway keeps the same Core/Admin ownership matrix as
    # production: the new aggregate read and the existing collection POST reach
    # Core, while the Admin media read stays on the Admin prefix.
    core_pattern = re.compile(
        r"^/api/teacher/(devices|operations|overview|blocks|app-blocking|access-requests|categories|incidents|system-incidents|alerts|maintenance|relay)(?:/|$)"
    )
    assert core_pattern.search("/api/teacher/operations/lookup")
    assert core_pattern.search("/api/teacher/operations/op_fixture")
    assert core_pattern.search("/api/teacher/devices/device-1/operations")
    assert core_pattern.search("/api/teacher/overview/screen-time")
    assert core_pattern.search("/api/teacher/overview/usage-refresh")
    assert not core_pattern.search("/api/teacher/media-activities")
    assert "location /api/mdm/checkin {" in gateway
    assert "/api/mdm/checkin/media-activity".startswith("/api/mdm/checkin")


def test_day2_cli_never_rotates_existing_values_and_resets_only_day2_data():
    script = (_root() / "scripts" / "dev.ps1").read_text(encoding="utf-8")
    compose = (_root() / "docker-compose.dev.yml").read_text(encoding="utf-8")
    base_compose = (_root() / "docker-compose.yml").read_text(encoding="utf-8")

    assert 'ValidateSet("init", "up", "status", "down", "reset")' in script
    assert '$Day2EnvPath = Join-Path $ProjectRoot "day2.env"' in script
    assert '-cmatch "^\\s*([A-Za-z_][A-Za-z0-9_]*)="' in script
    assert "Set-MissingEnvValue" in script
    assert "Assert-LocalEnvValue" in script
    assert "generate_secrets.ps1" not in script
    assert "$env:POSTGRES_DATA_VOLUME = $Day2DataVolume" not in script
    assert "$previousDay2EnvFile" in script
    assert "$env:DAY2_ENV_FILE = $Day2EnvPath" in script
    assert '"--env-file", $Day2EnvPath' in script
    assert base_compose.count("env_file: ${DAY2_ENV_FILE:-.env}") == 6
    assert "env_file:" not in compose
    assert "!override" not in compose
    assert '$Day2DataVolume = "vidi-day2-postgres-data"' in script
    assert "docker volume rm $Day2DataVolume" in script
    assert 'down", "--volumes' not in script
    assert '."com.docker.compose.project" -ne "vidi-day2"' in script
    assert "project_info.project_id -ne $adminConfig.project_id" in script
    assert "ConvertTo-Json" not in script


def test_dashboard_and_android_debug_use_the_day2_gateway_only_in_development():
    vite = (_root() / "dashboard" / "vite.config.ts").read_text(encoding="utf-8")
    compose = (_root() / "docker-compose.dev.yml").read_text(encoding="utf-8")
    gradle = (_root() / "android" / "app" / "build.gradle.kts").read_text(
        encoding="utf-8"
    )

    assert "VIDI_DEV_GATEWAY_URL" in vite
    assert "http://localhost:8000" in vite
    assert "'/api': gateway" in vite
    assert "usePolling: env.VIDI_DEV_POLLING === 'true'" in vite
    assert 'VIDI_DEV_POLLING: "true"' in compose
    assert "http://10.0.2.2:8000/" in gradle
    assert "https://vidi.example.com/" in gradle
    assert "https://panel.example.com/" not in gradle


def test_day45_dns_labels_and_status_badges_are_human_readable_and_spaced():
    locales = _root() / "dashboard" / "src" / "i18n" / "locales"
    category_ids = {
        "abuse",
        "ads",
        "crypto",
        "drugs",
        "facebook",
        "fraud",
        "gambling",
        "malware",
        "phishing",
        "piracy",
        "porn",
        "ransomware",
        "redirect",
        "scam",
        "tiktok",
        "torrent",
        "tracking",
        "twitter",
    }
    for locale_name in ("en", "tr"):
        messages = json.loads(
            (locales / f"{locale_name}.json").read_text(encoding="utf-8")
        )
        categories = messages["blocks"]["categories"]
        assert set(categories["names"]) == category_ids
        assert set(categories["modes"]) == {"inherit", "on", "off"}
        assert all(value.strip() for value in categories["names"].values())
        assert all(value.strip() for value in categories["modes"].values())

    views = _root() / "dashboard" / "src" / "views"
    for view_name in ("HomeView.vue", "InternalDeviceDetailView.vue"):
        source = (views / view_name).read_text(encoding="utf-8")
        assert "block_categories?.length" in source
        assert re.search(r'class="[^"]*\bitems-center\b[^"]*\bgap-2\b[^"]*"', source)


def test_device_breadcrumb_is_localized_in_every_supported_locale():
    locales = _root() / "dashboard" / "src" / "i18n" / "locales"

    for locale_name in ("en", "tr"):
        messages = json.loads(
            (locales / f"{locale_name}.json").read_text(encoding="utf-8")
        )
        assert messages["device_detail"]["breadcrumbs"]["students"].strip()

    device_view = (
        _root() / "dashboard" / "src" / "views" / "DeviceDetailView.vue"
    ).read_text(encoding="utf-8")
    assert "{{ studentName }}" in device_view
    assert "[student.data.data.name, student.data.data.surname]" in device_view
    assert "sRes.data.data.email" not in device_view


def test_android_day2_readiness_is_immediate_and_resumable():
    android_root = (
        _root()
        / "android"
        / "app"
        / "src"
        / "main"
        / "java"
        / "com"
        / "vidi"
        / "android"
    )
    enroll = (android_root / "ui" / "screens" / "EnrollScreen.kt").read_text(
        encoding="utf-8"
    )
    status = (android_root / "ui" / "screens" / "StatusScreen.kt").read_text(
        encoding="utf-8"
    )
    messaging = (android_root / "worker" / "VidiMessagingService.kt").read_text(
        encoding="utf-8"
    )
    lock_notification = (android_root / "worker" / "LockNotification.kt").read_text(
        encoding="utf-8"
    )
    lock_activity = (android_root / "ui" / "LockActivity.kt").read_text(
        encoding="utf-8"
    )
    vpn = (android_root / "worker" / "VidiVpnService.kt").read_text(encoding="utf-8")
    heartbeat = (android_root / "worker" / "HeartbeatWorker.kt").read_text(
        encoding="utf-8"
    )
    api_client = (android_root / "data" / "api" / "ApiClient.kt").read_text(
        encoding="utf-8"
    )
    activity = (android_root / "MainActivity.kt").read_text(encoding="utf-8")
    android_workflow = (_root() / ".github" / "workflows" / "ci.yml").read_text(
        encoding="utf-8"
    )

    assert "checkAndRequestNotificationPermission" in enroll
    assert "LockAlertReadinessPolicy.requiresNotificationPermission" in enroll
    assert "HeartbeatWorker.triggerNow(context)" in enroll
    assert "ApiClient.updateDeviceId(deviceData.id)" in enroll
    assert "LockAlertReadinessPolicy" in status
    assert "LockAlertSettingsPolicy.notification" in status
    assert "LockAlertSettingsPolicy.fullScreenIntent" in status
    assert ".verticalScroll(rememberScrollState())" in status
    assert ".setContentIntent(fullScreenPendingIntent)" in lock_notification
    assert "HeartbeatWorker.triggerNow(applicationContext)" in messaging
    assert "deviceStore.lockStateFlow.collect" in lock_activity
    assert "if (!lockState.effectiveLocked)" in lock_activity
    assert "clearLockStateAtRevision(revision)" in lock_activity
    assert "releaseLockScreen()" in lock_activity
    assert "establishTunnel(ipv6 = true, exclusions, proxyPort)" in vpn
    assert "establishTunnel(ipv6 = false, exclusions, proxyPort)" in vpn
    assert "connectionState" in vpn
    assert ".setContentIntent(repairPendingIntent)" in vpn
    assert heartbeat.index("ApiClient.updateDeviceId(deviceId)") < heartbeat.index(
        "ApiClient.api.checkin(body, deviceId)"
    )
    assert 'requestBuilder.header("X-Device-ID", deviceId)' in api_client
    assert "resumeMonitoringIfReady" in activity
    assert "./gradlew lintDebug --stacktrace" in android_workflow


def test_day2_runbook_requires_real_firebase_and_manual_token_acceptance():
    runbook = (_root() / "docs" / "android-emulator.md").read_text(encoding="utf-8")

    assert r".\scripts\dev.ps1 up" in runbook
    assert "Manual Enrollment" in runbook
    assert "full-screen lock" in runbook
    assert "DNS activity" in runbook
    assert "Force-stop and reopen Vidi" in runbook
    assert "QR scanning is an optional camera smoke check" in runbook
    assert "DEV_PASSWORD" in runbook
    assert "username `dev`" in runbook
    assert "Docker Compose 2.24.4" in runbook
    assert "JDK 17" in runbook
    assert "day2.env" in runbook
    assert "Android Private DNS" in runbook
    assert "Chrome Secure DNS" in runbook
    assert "screen is locked" in runbook
    assert "tappable heads-up" in runbook
    assert "adb shell pm clear dev.ilgax.vidi" in runbook
    assert (
        "docker compose --env-file day2.env --project-name vidi-day2 "
        "-f docker-compose.yml -f docker-compose.dev.yml logs --tail 100" in runbook
    )
    assert "python scripts/tests/day2_gateway_smoke.py" in runbook


def test_day2_gateway_smoke_uses_current_auth_and_enrollment_contracts():
    smoke = (_root() / "scripts" / "tests" / "day2_gateway_smoke.py").read_text(
        encoding="utf-8"
    )

    assert '"GET /api/ws HTTP/1.1\\r\\n"' in smoke
    assert '{"type": "auth", "token": token}' in smoke
    assert "/api/ws?token" not in smoke
    assert '"Android enrollment routed to Core"' in smoke
    assert '"authenticated Android heartbeat routed to Core"' in smoke
    assert '"authenticated DoH forwarding routed to DNS"' in smoke
    assert "DNS activity persisted for dashboard visibility" in smoke


def test_root_docker_context_excludes_local_firebase_credentials():
    dockerignore = (_root() / ".dockerignore").read_text(encoding="utf-8")

    assert "/fcm_credentials.json" in dockerignore
    assert "/android/app/google-services.json" in dockerignore
