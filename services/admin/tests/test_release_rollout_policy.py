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


def test_android_source_version_matches_1100_contract():
    gradle = ANDROID_GRADLE.read_text(encoding="utf-8")

    assert "versionCode = 1100" in gradle
    assert 'versionName = "1.1.0"' in gradle
    assert "versionCode = 1025" not in gradle
    assert 'versionName = "1.0.25"' not in gradle


def test_android_source_version_uses_release_version_formula():
    gradle = ANDROID_GRADLE.read_text(encoding="utf-8")

    version_name = re.search(r'versionName = "([^"]+)"', gradle)
    version_code = re.search(r"versionCode = (\d+)", gradle)
    assert version_name is not None
    assert version_code is not None
    major, minor, patch = (int(part) for part in version_name.group(1).split("."))
    assert version_code.group(1) == str(major * 1000 + minor * 100 + patch)


def test_v110_direct_apk_path_remains_enabled():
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


def test_v110_production_deployment_remains_enabled():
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


def test_v110_play_internal_gate_is_skipped():
    workflow = RELEASE_WORKFLOW.read_text(encoding="utf-8")
    gate = _play_internal_gate_section(workflow)

    assert "needs.android-build.outputs.version" in gate
    assert "!= '1.1.0'" in gate
    assert "startsWith(github.ref, 'refs/tags/v')" in gate
    assert "&& always()" in gate or "always() &&" in gate


def test_v110_play_publication_is_skipped():
    workflow = RELEASE_WORKFLOW.read_text(encoding="utf-8")
    android_build = _android_build_section(workflow)

    assert 'if [[ "$VERSION" == "1.1.0" ]];' in android_build
    assert "aab_available=false" in android_build
    assert "does not publish to Google Play" in android_build
    assert "VERSION: ${{ steps.version.outputs.version }}" in android_build

    publish = _publish_play_internal_section(workflow)
    assert "needs: play-internal-gate" in publish
    assert "environment: play-internal" in publish
    assert "GOOGLE_PLAY_PUBLISHER_SERVICE_ACCOUNT_JSON" in publish


def test_v111_play_lane_remains_enabled():
    workflow = RELEASE_WORKFLOW.read_text(encoding="utf-8")
    android_build = _android_build_section(workflow)

    # The v1.1.0 skip is a precise version match; every other version falls
    # through to the normal prerequisites, and the gate only excludes 1.1.0.
    assert 'if [[ "$VERSION" == "1.1.0" ]];' in android_build
    assert "aab_available=true" in android_build
    gate = _play_internal_gate_section(workflow)
    assert "needs.android-build.outputs.version != '1.1.0'" in gate
    workflow_part_after_gate = workflow.split("  play-internal-gate:", 1)[1]
    assert (
        "needs.android-build.outputs.version == '1.1.0'" not in workflow_part_after_gate
    )
