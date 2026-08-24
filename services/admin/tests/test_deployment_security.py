import importlib.util
from pathlib import Path

SOURCE = Path(__file__).with_name("deployment_security_contracts.py")
SPEC = importlib.util.spec_from_file_location("vidi_deployment_security_contracts", SOURCE)
assert SPEC is not None and SPEC.loader is not None
_contracts = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(_contracts)

# Preserve the existing deployment/security suite verbatim except for the three
# release tests whose direct-APK assumptions were intentionally retired.
_RETIRED = {
    "test_tagged_release_requires_signed_production_android_artifact",
    "test_release_operator_docs_scope_certificate_secret_and_acceptance_order",
    "test_tagged_release_verifies_every_module_before_signing_or_publication",
}
for _name, _value in vars(_contracts).items():
    if _name.startswith("test_") and _name not in _RETIRED:
        globals()[_name] = _value

REPO_ROOT = Path(__file__).resolve().parents[3]
RELEASE_WORKFLOW = REPO_ROOT / ".github" / "workflows" / "release.yml"
ANDROID_GRADLE = REPO_ROOT / "android" / "app" / "build.gradle.kts"


def test_tagged_release_requires_verified_play_android_artifact():
    workflow = RELEASE_WORKFLOW.read_text(encoding="utf-8")
    gradle = ANDROID_GRADLE.read_text(encoding="utf-8")

    assert "bundleRelease" in workflow
    assert "assembleRelease" not in workflow
    assert "ANDROID_KEYSTORE_BASE64" not in workflow
    assert "ANDROID_RELEASE_CERT_SHA256" not in workflow
    assert "ANDROID_PLAY_UPLOAD_KEYSTORE_BASE64" in workflow
    assert "ANDROID_PLAY_UPLOAD_KEYSTORE_PASSWORD" in workflow
    assert "ANDROID_PLAY_UPLOAD_KEY_ALIAS" in workflow
    assert "ANDROID_PLAY_UPLOAD_KEY_PASSWORD" in workflow
    assert "ANDROID_PLAY_UPLOAD_CERT_SHA256" in workflow
    assert "android/app/build/outputs/bundle/release/app-release.aab" in workflow
    assert "android/app/build/outputs/apk/release/app-release.apk" not in workflow
    assert "android-play-aab" in workflow
    assert "android-release-apk" not in workflow
    assert "signed-apk-acceptance:" not in workflow
    assert "publish-github-release:" not in workflow
    assert "softprops/action-gh-release" not in workflow
    assert "environment: play-internal" in workflow
    assert "track: internal" in workflow
    assert "track: production" not in workflow
    assert 'providers.environmentVariable("VIDI_VERSION_NAME")' in gradle
    assert 'providers.environmentVariable("VIDI_VERSION_CODE")' in gradle
    assert "VIDI_VERSION_NAME: ${{ steps.version.outputs.version }}" in workflow
    assert "VIDI_VERSION_CODE: ${{ steps.version.outputs.version_code }}" in workflow
    assert "Verify Play AAB contract" in workflow
    assert "Verify Play AAB 16 KB page-size compatibility" in workflow


def test_release_operator_docs_describe_play_only_distribution():
    play_docs = (REPO_ROOT / "docs" / "google-play-setup.md").read_text(encoding="utf-8")

    assert "ANDROID_PLAY_UPLOAD_KEYSTORE_BASE64" in play_docs
    assert "ANDROID_PLAY_UPLOAD_CERT_SHA256" in play_docs
    assert "GOOGLE_PLAY_PUBLISHER_SERVICE_ACCOUNT_JSON" in play_docs
    assert "Internal Testing" in play_docs


def test_tagged_release_verifies_every_module_before_play_publication_or_deployment():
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
    assert workflow.count("go test ./...") == 2
    assert workflow.count("go vet ./...") == 2
    assert "npm run build" in workflow
    assert "android/gradlew -p android test" in workflow
    assert "bash scripts/tests/test_backupctl.sh" in workflow
    assert "docker compose config --quiet" in workflow
    assert "scripts/tests/backup-compose.yml up --build" in workflow

    assert "  android-build:\n    needs: verification" in workflow
    assert "  release:\n    needs: verification" in workflow
    assert (
        "  deploy-production:\n    name: Deploy production\n    needs: release"
        in workflow
    )
    assert (
        "  production-smoke:\n    name: Public production smoke checks\n    needs: deploy-production"
        in workflow
    )
    assert (
        "  finalize-production-release:\n"
        "    name: Finalize production release\n"
        "    needs: [android-build, production-smoke, publish-play-internal]"
        in workflow
    )
    assert "Publish Android AAB to Play Internal Testing" in workflow
    assert "signed-apk-acceptance:" not in workflow
    assert "publish-github-release:" not in workflow
