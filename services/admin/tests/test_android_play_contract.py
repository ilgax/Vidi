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
    assert "ANDROID_PLAY_UPLOAD_CERT_SHA256" in android_build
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
    assert 'taskName.contains("bundle"' in gradle
    assert 'taskName.contains("release"' in gradle
    assert "PLAY_INTEGRITY_CLOUD_PROJECT_NUMBER" in gradle
    assert "Play AAB builds require PLAY_INTEGRITY_CLOUD_PROJECT_NUMBER" in gradle
    assert 'matches(Regex("[0-9]+"))' in gradle
    assert "toLongOrNull()" in gradle
    assert "it > 0" in gradle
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
    assert workflow.count("GOOGLE_PLAY_PUBLISHER_SERVICE_ACCOUNT_JSON") >= 2
    assert "Verify Play publisher credential configured" in publish


def test_aab_verification_checks_identity_version_and_debuggable_state():
    workflow = RELEASE_WORKFLOW.read_text(encoding="utf-8")
    android_build = _android_build_section(workflow)

    assert "bundletool" in android_build
    assert 'package="dev.ilgax.vidi"' in android_build
    assert "android:versionName" in android_build
    assert "android:versionCode" in android_build
    assert 'android:debuggable="true"' in android_build
    assert "sha256sum" in android_build


def test_play_aab_16k_verification_is_artifact_level_and_precedes_staging():
    workflow = RELEASE_WORKFLOW.read_text(encoding="utf-8")
    android_build = _android_build_section(workflow)
    versions = (REPO_ROOT / "android" / "gradle" / "libs.versions.toml").read_text(
        encoding="utf-8"
    )
    verifier = (REPO_ROOT / "android" / "ci" / "verify_16k_page_size.py").read_text(
        encoding="utf-8"
    )

    contract_index = android_build.index("      - name: Verify Play AAB contract")
    page_size_index = android_build.index(
        "      - name: Verify Play AAB 16 KB page-size compatibility"
    )
    stage_index = android_build.index("      - name: Stage versioned Play AAB")
    upload_index = android_build.index("      - name: Upload Play AAB Artifact")
    assert contract_index < page_size_index < stage_index < upload_index
    assert page_size_index < workflow.index("  publish-play-internal:")

    page_size_step = android_build[page_size_index:stage_index]
    assert "android/ci/verify_16k_page_size.py" in page_size_step
    assert "app-release.aab" in page_size_step
    assert "bundletool-all.jar" in page_size_step
    assert "GITHUB_STEP_SUMMARY" in page_size_step

    assert "archive_native_library_entries" in verifier
    assert "no native ELF shared libraries found" in verifier
    assert "PAGE_ALIGNMENT_16K" in verifier
    assert "build-apks" in verifier
    assert "--mode=universal" in verifier
    assert '"-P", "16", "-v", "4"' in verifier
    assert "parse_load_alignments" in verifier
    assert "llvm-readelf" in verifier
    assert "llvm-objdump" in verifier
    assert "raise VerificationError" in verifier
    assert "ANDROID_PLAY_UPLOAD_KEYSTORE_PASSWORD" not in verifier
    assert "GOOGLE_PLAY_PUBLISHER_SERVICE_ACCOUNT_JSON" not in verifier
    assert "track: production" not in android_build
    assert 'camerax = "1.4.0"' in versions
    assert 'mlkitBarcode = "18.3.1"' in versions


def test_play_upload_certificate_is_verified_before_aab_publication():
    workflow = RELEASE_WORKFLOW.read_text(encoding="utf-8")
    android_build = _android_build_section(workflow)
    certificate_step = android_build.split(
        "      - name: Verify Play upload certificate", 1
    )[1].split("      - name: Build Play upload-signed AAB", 1)[0]

    assert "keytool -exportcert" in certificate_step
    assert "openssl dgst -sha256" in certificate_step
    assert "ANDROID_PLAY_UPLOAD_CERT_SHA256" in certificate_step
    assert "ANDROID_RELEASE_CERT_SHA256" not in certificate_step
    assert "does not match ANDROID_PLAY_UPLOAD_CERT_SHA256" in certificate_step
    assert "ANDROID_PLAY_UPLOAD_KEYSTORE_PASSWORD" in certificate_step
    assert 'echo "Actual' not in certificate_step


def test_android_targets_api_36_without_raising_min_sdk():
    gradle = ANDROID_GRADLE.read_text(encoding="utf-8")

    assert "compileSdk = 36" in gradle
    assert "targetSdk = 36" in gradle
    assert "minSdk = 33" in gradle


def test_integrity_client_rejects_malformed_project_metadata():
    client = (
        REPO_ROOT
        / "android"
        / "app"
        / "src"
        / "main"
        / "java"
        / "com"
        / "vidi"
        / "android"
        / "security"
        / "PlayIntegrityClient.kt"
    ).read_text(encoding="utf-8")

    assert "parsePlayIntegrityCloudProjectNumber" in client
    assert "toLongOrNull()" in client
    assert ".takeIf { it > 0 }" in client
    assert ".toLong()" not in client


def test_android_16_foreground_surfaces_use_supported_insets_and_back_apis():
    main_activity = (
        REPO_ROOT
        / "android"
        / "app"
        / "src"
        / "main"
        / "java"
        / "com"
        / "vidi"
        / "android"
        / "MainActivity.kt"
    ).read_text(encoding="utf-8")
    diagnostic = (
        REPO_ROOT
        / "android"
        / "app"
        / "src"
        / "main"
        / "java"
        / "com"
        / "vidi"
        / "android"
        / "ui"
        / "DiagnosticActivity.kt"
    ).read_text(encoding="utf-8")
    lock = (
        REPO_ROOT
        / "android"
        / "app"
        / "src"
        / "main"
        / "java"
        / "com"
        / "vidi"
        / "android"
        / "ui"
        / "LockActivity.kt"
    ).read_text(encoding="utf-8")

    assert ".systemBarsPadding()" in main_activity
    assert "onBackPressedDispatcher.addCallback" in diagnostic
    assert "onBackPressedDispatcher.addCallback" in lock
    assert "override fun onBackPressed" not in main_activity + diagnostic + lock
    assert "KEYCODE_BACK" not in main_activity + diagnostic + lock
    assert 'enableOnBackInvokedCallback="false"' not in (
        REPO_ROOT / "android" / "app" / "src" / "main" / "AndroidManifest.xml"
    ).read_text(encoding="utf-8")


def test_update_coordinator_recovers_downloads_and_deduplicates_foreground_refresh():
    coordinator = (
        REPO_ROOT
        / "android"
        / "app"
        / "src"
        / "main"
        / "java"
        / "com"
        / "vidi"
        / "android"
        / "update"
        / "AppUpdateCoordinator.kt"
    ).read_text(encoding="utf-8")
    repository = (
        REPO_ROOT
        / "android"
        / "app"
        / "src"
        / "main"
        / "java"
        / "com"
        / "vidi"
        / "android"
        / "update"
        / "AppUpdatePolicyRepository.kt"
    ).read_text(encoding="utf-8")
    cache = (
        REPO_ROOT
        / "android"
        / "app"
        / "src"
        / "main"
        / "java"
        / "com"
        / "vidi"
        / "android"
        / "update"
        / "AppUpdatePolicyCache.kt"
    ).read_text(encoding="utf-8")

    assert "fun onResume()" in coordinator
    assert "refreshPolicy(allowImmediateStart = true)" in coordinator
    assert "info.installStatus()" in coordinator
    assert "val downloaded = flexibleUpdateReady(info.installStatus())" in coordinator
    assert "downloaded -> FlexibleUpdateState.READY_TO_INSTALL" in coordinator
    assert "policyRequestInFlight" in coordinator
    assert "policyRepository.refreshIfDue()" in coordinator
    assert "shouldRefreshUpdatePolicy" in repository
    assert "retaining the valid cache" in repository
    assert "cache.suppressFlexiblePrompt(System.currentTimeMillis())" in coordinator
    assert (
        "RESULT_IN_APP_UPDATE_FAILED" in coordinator
        or "RESULT_IN_APP_UPDATE_FAILED"
        in (
            REPO_ROOT
            / "android"
            / "app"
            / "src"
            / "main"
            / "java"
            / "com"
            / "vidi"
            / "android"
            / "update"
            / "AppUpdatePolicy.kt"
        ).read_text(encoding="utf-8")
    )
    assert "shouldSuppressFlexiblePromptAfterResult" in coordinator or (
        "shouldSuppressFlexiblePromptAfterResult"
        in (
            REPO_ROOT
            / "android"
            / "app"
            / "src"
            / "main"
            / "java"
            / "com"
            / "vidi"
            / "android"
            / "update"
            / "AppUpdatePolicy.kt"
        ).read_text(encoding="utf-8")
    )
    assert '"flexible update flow failed"' in coordinator
    assert "readFlexiblePromptSuppressedUntil" in cache
    assert "FLEXIBLE_SUPPRESSED_UNTIL_KEY" in cache


def test_no_service_account_json_is_committed():
    import subprocess

    tracked = (
        subprocess.check_output(
            ["git", "ls-files", "-z", "--", "*.json"], cwd=REPO_ROOT
        )
        .decode()
        .split("\0")
    )
    committed_json = [
        path
        for path in (REPO_ROOT / name for name in tracked if name)
        if "service" in path.name.lower() and "account" in path.name.lower()
    ]
    assert committed_json == []
