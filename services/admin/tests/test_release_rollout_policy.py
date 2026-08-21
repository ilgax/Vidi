from pathlib import Path

REPO_ROOT = Path(__file__).resolve().parents[3]
RELEASE_WORKFLOW = REPO_ROOT / ".github" / "workflows" / "release.yml"
ANDROID_GRADLE = REPO_ROOT / "android" / "app" / "build.gradle.kts"
ANDROID_VERSION_HELPER = REPO_ROOT / "deploy" / "production" / "android-version-code.sh"
PRODUCTION_DEPLOY = REPO_ROOT / "deploy" / "production" / "deploy.sh"
COMPOSE_FILE = REPO_ROOT / "docker-compose.yml"


def _android_build_section(workflow: str) -> str:
    return workflow.split("  android-build:", 1)[1].split("  play-internal-gate:", 1)[0]


def _play_internal_gate_section(workflow: str) -> str:
    return workflow.split("  play-internal-gate:", 1)[1].split(
        "  publish-play-internal:", 1
    )[0]


def _publish_play_internal_section(workflow: str) -> str:
    return workflow.split("  publish-play-internal:", 1)[1].split("  release:", 1)[0]


def _deploy_production_section(workflow: str) -> str:
    return workflow.split("  deploy-production:", 1)[1].split(
        "  production-smoke:", 1
    )[0]


def test_android_source_version_uses_local_fallback_and_environment_overrides():
    gradle = ANDROID_GRADLE.read_text(encoding="utf-8")

    assert 'providers.environmentVariable("VIDI_VERSION_NAME")' in gradle
    assert 'providers.environmentVariable("VIDI_VERSION_CODE")' in gradle
    assert '.orElse("1.1.1")' in gradle
    assert ".orElse(1101)" in gradle
    assert "versionCode = vidiVersionCode.get()" in gradle
    assert "versionName = vidiVersionName.get()" in gradle
    assert "toIntOrNull()" in gradle
    assert "VIDI_VERSION_CODE must be a positive decimal integer" in gradle


def test_release_tag_injects_version_into_apk_and_aab_builds():
    workflow = RELEASE_WORKFLOW.read_text(encoding="utf-8")
    android_build = _android_build_section(workflow)
    apk_build = android_build.split("      - name: Build signed release APK", 1)[
        1
    ].split("      - name: Verify signed production APK", 1)[0]
    aab_build = android_build.split("      - name: Build Play upload-signed AAB", 1)[
        1
    ].split("      - name: Verify Play AAB contract", 1)[0]

    for build in (apk_build, aab_build):
        assert "VIDI_VERSION_NAME: ${{ steps.version.outputs.version }}" in build
        assert "VIDI_VERSION_CODE: ${{ steps.version.outputs.version_code }}" in build

    assert 'grep -Fq "versionCode = ${VERSION_CODE}"' not in workflow
    assert 'grep -Fq "versionName = \\"${VERSION}\\""' not in workflow


def test_android_version_code_rule_is_shared_with_production_deployment():
    helper = ANDROID_VERSION_HELPER.read_text(encoding="utf-8")
    deploy = PRODUCTION_DEPLOY.read_text(encoding="utf-8")
    workflow = RELEASE_WORKFLOW.read_text(encoding="utf-8")

    assert "major * 1000 + minor * 100 + patch" in helper
    assert "source deploy/production/android-version-code.sh" in workflow
    assert "android_version_code_for_version" in workflow
    assert 'source "$repo_root/deploy/production/android-version-code.sh"' in deploy
    assert "android_version_code_for_release" in deploy
    assert "deploy/production/android-version-code.sh" in workflow.split(
        "name: Deploy production", 1
    )[1]


def test_android_update_policy_is_not_an_operator_environment_setting():
    compose = COMPOSE_FILE.read_text(encoding="utf-8")
    env_example = (REPO_ROOT / "docs" / ".env.example").read_text(encoding="utf-8")
    play_setup = (REPO_ROOT / "docs" / "google-play-setup.md").read_text(encoding="utf-8")

    for source in (compose, env_example, play_setup):
        assert "ANDROID_LATEST_VERSION_CODE" not in source
        assert "ANDROID_MINIMUM_VERSION_CODE" not in source
    assert "system_settings" in play_setup
    assert "Android Updates" in play_setup


def test_release_artifact_verification_uses_tag_derived_metadata():
    workflow = RELEASE_WORKFLOW.read_text(encoding="utf-8")
    android_build = _android_build_section(workflow)

    assert 'manifest version-name "$apk")" = "$VERSION"' in android_build
    assert 'manifest version-code "$apk")" = "$VERSION_CODE"' in android_build
    assert 'android:versionName=\\"${VERSION}\\"' in android_build
    assert 'android:versionCode=\\"${VERSION_CODE}\\"' in android_build


def test_tagged_direct_apk_path_remains_enabled():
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


def test_tagged_production_deployment_remains_enabled():
    workflow = RELEASE_WORKFLOW.read_text(encoding="utf-8")

    assert "  deploy-production:" in workflow
    assert "environment: production" in workflow
    assert "needs: [android-build, release, publish-play-internal]" in workflow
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


def test_android_build_reports_play_mode_to_the_production_gate():
    workflow = RELEASE_WORKFLOW.read_text(encoding="utf-8")
    android_build = _android_build_section(workflow)

    assert (
        "play_publish_enabled: ${{ steps.play_aab_prerequisites.outputs.play_publish_enabled }}"
        in android_build
    )
    prerequisites = android_build.split(
        "      - name: Check Play AAB prerequisites", 1
    )[1]
    assert 'echo "play_publish_enabled=false" >> "$GITHUB_OUTPUT"' in prerequisites
    assert 'echo "play_publish_enabled=true" >> "$GITHUB_OUTPUT"' in prerequisites


def test_production_waits_for_play_or_explicitly_preserves_latest_when_disabled():
    workflow = RELEASE_WORKFLOW.read_text(encoding="utf-8")
    deploy = _deploy_production_section(workflow)

    assert "needs: [android-build, release, publish-play-internal]" in deploy
    assert "always()" in deploy
    assert "needs.publish-play-internal.result == 'success'" in deploy
    assert "needs.publish-play-internal.result == 'skipped'" in deploy
    assert "needs.android-build.outputs.play_publish_enabled == 'false'" in deploy
    assert (
        "export ANDROID_LATEST_POLICY_READY='${{ needs.publish-play-internal.result == 'success' }}'"
        in deploy
    )

    production_deploy = PRODUCTION_DEPLOY.read_text(encoding="utf-8")
    health_gate = production_deploy.rindex(
        "compose up -d --remove-orphans --wait --wait-timeout 180"
    )
    latest_write = production_deploy.index('persist_android_latest_settings "$release"')
    assert health_gate < latest_write
    assert 'android_latest_policy_ready="${ANDROID_LATEST_POLICY_READY:-false}"' in production_deploy
    assert 'if [[ "$android_latest_policy_ready" == true ]]; then' in production_deploy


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
        "  deploy-production:\n    name: Deploy production\n    needs: [android-build, release, publish-play-internal]"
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
