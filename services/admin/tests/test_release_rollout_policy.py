import re
from pathlib import Path

REPO_ROOT = Path(__file__).resolve().parents[3]
RELEASE_WORKFLOW = REPO_ROOT / ".github" / "workflows" / "release.yml"
ANDROID_GRADLE = REPO_ROOT / "android" / "app" / "build.gradle.kts"


def _android_build_section(workflow: str) -> str:
    return workflow.split("  android-build:", 1)[1].split("  play-internal-gate:", 1)[0]


def _play_internal_gate_section(workflow: str) -> str:
    return workflow.split("  play-internal-gate:", 1)[1].split(
        "  publish-play-internal:", 1
    )[0]


def _publish_play_internal_section(workflow: str) -> str:
    return workflow.split("  publish-play-internal:", 1)[1].split("  release:", 1)[0]


def test_android_source_version_matches_1102_contract():
    gradle = ANDROID_GRADLE.read_text(encoding="utf-8")

    assert "versionCode = 1102" in gradle
    assert 'versionName = "1.1.2"' in gradle
    assert "versionCode = 1100" not in gradle
    assert 'versionName = "1.1.0"' not in gradle


def test_android_source_version_uses_release_version_formula():
    gradle = ANDROID_GRADLE.read_text(encoding="utf-8")

    version_name = re.search(r'versionName = "([^"]+)"', gradle)
    version_code = re.search(r"versionCode = (\d+)", gradle)
    assert version_name is not None
    assert version_code is not None
    major, minor, patch = (int(part) for part in version_name.group(1).split("."))
    assert version_code.group(1) == str(major * 1000 + minor * 100 + patch)


def test_v112_direct_apk_path_remains_enabled():
    workflow = RELEASE_WORKFLOW.read_text(encoding="utf-8")
    android_build = _android_build_section(workflow)

    assert "./gradlew assembleRelease" in android_build
    assert "app-release.apk" in android_build
    assert "vidi-${GITHUB_REF_NAME}.apk" in android_build
    assert "vidi-${GITHUB_REF_NAME}.apk.sha256" in android_build
    assert "android-release-apk" in android_build
    assert "ANDROID_KEYSTORE_BASE64" in android_build
    assert "ANDROID_RELEASE_CERT_SHA256" in android_build
    assert "grep -aFq -- 'https://panel.umitylmz.com/'" in android_build


def test_v112_production_deployment_remains_enabled():
    workflow = RELEASE_WORKFLOW.read_text(encoding="utf-8")

    assert "  deploy-production:" in workflow
    assert "environment: production" in workflow
    assert "needs: [android-build, release]" in workflow
    assert "  production-smoke:" in workflow
    assert "  signed-apk-acceptance:" in workflow
    assert "  release:" in workflow
    assert "docker/build-push-action@v7" in workflow
    assert "matrix:" in workflow
    assert "IMAGE_NAME_PREFIX" in workflow
    assert "type=semver,pattern={{version}}" in workflow
    release_matrix = workflow.split("  release:\n", 1)[1].split("    steps:", 1)[0]
    for service in ("admin", "core", "dns", "mdm", "proxy", "backup"):
        assert f"name: {service}" in release_matrix
    assert "context: ./services/admin" in release_matrix
    assert "context: ./services/core" in release_matrix
    assert "context: ./services/dns" in release_matrix
    assert "context: ./services/mdm" in release_matrix
    assert "context: ." in release_matrix
    assert "context: ./scripts" in release_matrix


def test_play_publish_is_opt_in_through_repository_variable():
    workflow = RELEASE_WORKFLOW.read_text(encoding="utf-8")
    android_build = _android_build_section(workflow)

    assert "PLAY_PUBLISH_ENABLED" in android_build
    assert "vars.PLAY_PUBLISH_ENABLED" in android_build
    assert 'if [[ "${PLAY_PUBLISH_ENABLED:-false}" != "true" ]];' in android_build
    assert "aab_available=false" in android_build
    assert "aab_available=true" in android_build

    publish = _publish_play_internal_section(workflow)
    assert "needs: play-internal-gate" in publish
    assert "environment: play-internal" in publish
    assert "GOOGLE_PLAY_PUBLISHER_SERVICE_ACCOUNT_JSON" in publish


def test_play_lane_is_not_bound_to_any_release_version():
    workflow = RELEASE_WORKFLOW.read_text(encoding="utf-8")

    # No version or tag is special-cased: the lane is driven solely by the
    # PLAY_PUBLISH_ENABLED opt-in variable evaluated in android-build.
    assert "PLAY_PUBLISH_ENABLED:-false}" in workflow
    assert "outputs.version" not in _play_internal_gate_section(workflow)
    android_build_headers = workflow.split("  android-build:", 1)[1].split(
        "    permissions:", 1
    )[0]
    assert "outputs.version" not in android_build_headers


def test_play_gate_runs_only_for_tagged_releases():
    workflow = RELEASE_WORKFLOW.read_text(encoding="utf-8")
    gate = _play_internal_gate_section(workflow)

    assert "startsWith(github.ref, 'refs/tags/v')" in gate
    assert "always()" in gate


def test_play_gate_skips_when_play_disabled():
    workflow = RELEASE_WORKFLOW.read_text(encoding="utf-8")
    gate = _play_internal_gate_section(workflow)

    # Play-disabled releases must stay green: the gate (and therefore the
    # publisher) skips itself instead of failing closed, so no Play
    # credentials are ever required when Play is intentionally unavailable.
    assert "needs.android-build.outputs.aab_available == 'true'" in gate


def _release_job_header(workflow: str) -> str:
    return workflow.split("  release:\n", 1)[1].split("    steps:", 1)[0]


def test_release_pipeline_parallel_shape():
    workflow = RELEASE_WORKFLOW.read_text(encoding="utf-8")

    assert "  android-build:\n    needs: verification" in workflow
    release_header = _release_job_header(workflow)
    assert "needs: verification" in release_header
    assert "android-build" not in release_header

    assert (
        "  deploy-production:\n    name: Deploy production\n    needs: [android-build, release]"
        in workflow
    )


def test_docker_matrix_runs_three_concurrent_and_keeps_all_images():
    workflow = RELEASE_WORKFLOW.read_text(encoding="utf-8")
    release_header = _release_job_header(workflow)

    assert "max-parallel: 3" in release_header
    assert release_header.count("max-parallel") == 1
    assert "fail-fast: false" in release_header
    for service in ("admin", "core", "dns", "mdm", "proxy", "backup"):
        assert f"name: {service}" in release_header


def test_deploy_chain_and_play_unchanged():
    workflow = RELEASE_WORKFLOW.read_text(encoding="utf-8")

    assert (
        "  production-smoke:\n    name: Public production smoke checks\n    needs: deploy-production"
        in workflow
    )
    assert (
        "  signed-apk-acceptance:\n    name: Manual signed APK acceptance\n    needs: production-smoke"
        in workflow
    )
    assert "PLAY_PUBLISH_ENABLED:-false}" in workflow
    assert "environment: play-internal" in workflow
    assert "track: internal" in workflow
    assert "track: production" not in workflow
