import re
from pathlib import Path

REPO_ROOT = Path(__file__).resolve().parents[3]
RELEASE_WORKFLOW = REPO_ROOT / ".github" / "workflows" / "release.yml"
ANDROID_GRADLE = REPO_ROOT / "android" / "app" / "build.gradle.kts"


def _android_build_section(workflow: str) -> str:
    return workflow.split("  android-build:", 1)[1].split("  play-internal-gate:", 1)[0]


def _play_publish_section(workflow: str) -> str:
    return workflow.split("  publish-play-internal:", 1)[1].split("  release:", 1)[0]


def test_apk_and_play_aab_use_distinct_signing_contracts():
    workflow = RELEASE_WORKFLOW.read_text(encoding="utf-8")
    android_build = _android_build_section(workflow)

    assert "ANDROID_KEYSTORE_BASE64" in android_build
    assert "ANDROID_PLAY_UPLOAD_KEYSTORE_BASE64" in android_build
    assert "ANDROID_PLAY_UPLOAD_KEYSTORE_PASSWORD" in android_build
    assert "ANDROID_PLAY_UPLOAD_KEY_ALIAS" in android_build
    assert "ANDROID_PLAY_UPLOAD_KEY_PASSWORD" in android_build
    assert (
        "ANDROID_KEYSTORE_BASE64"
        not in android_build.split("      - name: Check Play AAB prerequisites", 1)[1]
    )
    assert (
        "ANDROID_KEYSTORE_PATH: ${{ runner.temp }}/vidi-play-upload.jks"
        in android_build
    )
    assert "./gradlew assembleRelease" in android_build
    assert "./gradlew bundleRelease" in android_build
    assert "vidi-${GITHUB_REF_NAME}.apk" in android_build
    assert "vidi-${GITHUB_REF_NAME}.aab" in android_build
    assert "vidi-${GITHUB_REF_NAME}.apk.sha256" in android_build
    assert "vidi-${GITHUB_REF_NAME}.aab.sha256" in android_build


def test_play_aab_fails_closed_without_public_project_metadata():
    workflow = RELEASE_WORKFLOW.read_text(encoding="utf-8")
    gradle = ANDROID_GRADLE.read_text(encoding="utf-8")
    android_build = _android_build_section(workflow)

    assert "vars.PLAY_INTEGRITY_CLOUD_PROJECT_NUMBER" in android_build
    assert (
        "aab_available: ${{ steps.play_aab_prerequisites.outputs.aab_available }}"
        in android_build
    )
    assert 'test -n "$PLAY_INTEGRITY_CLOUD_PROJECT_NUMBER"' in android_build
    assert "bundleRelease" in gradle
    assert "PLAY_INTEGRITY_CLOUD_PROJECT_NUMBER" in gradle
    assert "Play AAB builds require PLAY_INTEGRITY_CLOUD_PROJECT_NUMBER" in gradle
    assert not re.search(
        r"PLAY_INTEGRITY_CLOUD_PROJECT_NUMBER[^\n]{0,120}\b\d{6,}\b",
        workflow + gradle,
    )


def test_play_publisher_is_internal_only_and_isolated_from_runtime_integrity():
    workflow = RELEASE_WORKFLOW.read_text(encoding="utf-8")
    publish = _play_publish_section(workflow)

    assert "environment: play-internal" in publish
    assert "GOOGLE_PLAY_PUBLISHER_SERVICE_ACCOUNT_JSON" in publish
    assert "track: internal" in publish
    assert "track: production" not in publish
    assert "PLAY_INTEGRITY_CREDENTIALS" not in workflow
    assert workflow.count("GOOGLE_PLAY_PUBLISHER_SERVICE_ACCOUNT_JSON") == 1


def test_aab_verification_checks_identity_version_and_debuggable_state():
    workflow = RELEASE_WORKFLOW.read_text(encoding="utf-8")
    android_build = _android_build_section(workflow)

    assert "bundletool" in android_build
    assert 'package="dev.ilgax.vidi"' in android_build
    assert "android:versionName" in android_build
    assert "android:versionCode" in android_build
    assert 'android:debuggable="true"' in android_build
    assert "sha256sum" in android_build


def test_no_service_account_json_is_committed():
    committed_json = [
        path
        for path in REPO_ROOT.rglob("*.json")
        if "service" in path.name.lower() and "account" in path.name.lower()
    ]
    assert committed_json == []
