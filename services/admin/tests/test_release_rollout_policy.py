import re
import runpy
from pathlib import Path

REPO_ROOT = Path(__file__).resolve().parents[3]
RELEASE_WORKFLOW = REPO_ROOT / ".github" / "workflows" / "release.yml"
ANDROID_GRADLE = REPO_ROOT / "android" / "app" / "build.gradle.kts"
ANDROID_VERSION_HELPER = REPO_ROOT / "deploy" / "production" / "android-version-code.sh"
PRODUCTION_DEPLOY = REPO_ROOT / "deploy" / "production" / "deploy.sh"
ANDROID_FINALIZER = REPO_ROOT / "deploy" / "production" / "finalize-android-release.sh"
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
        "  finalize-production-release:", 1
    )[0]


def _finalize_production_section(workflow: str) -> str:
    return workflow.split("  finalize-production-release:", 1)[1].split(
        "  production-smoke:", 1
    )[0]


def _job_section(workflow: str, job: str) -> str:
    section = workflow.split(f"  {job}:\n", 1)[1]
    next_job = re.search(r"\n  [a-z0-9-]+:\n", section)
    return section[: next_job.start()] if next_job else section


def _job_needs(workflow: str, job: str) -> list[str]:
    section = _job_section(workflow, job)
    line = next(
        line.strip() for line in section.splitlines() if line.startswith("    needs:")
    )
    raw_needs = line.split(":", 1)[1].strip()
    if raw_needs.startswith("["):
        return [need.strip() for need in raw_needs[1:-1].split(",")]
    return [raw_needs]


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


def test_android_version_code_rule_is_shared_with_production_deployment(tmp_path):
    helper = ANDROID_VERSION_HELPER.read_text(encoding="utf-8")
    deploy = PRODUCTION_DEPLOY.read_text(encoding="utf-8")
    finalizer = ANDROID_FINALIZER.read_text(encoding="utf-8")
    workflow = RELEASE_WORKFLOW.read_text(encoding="utf-8")

    assert "major * 1000 + minor * 100 + patch" in helper
    assert "source deploy/production/android-version-code.sh" in workflow
    assert "android_version_code_for_version" in workflow
    assert 'source "$repo_root/deploy/production/android-version-code.sh"' in finalizer
    assert "android_version_code_for_release" in finalizer
    assert "android_version_code_for_release" not in deploy
    assert "android_latest" not in deploy
    production = _deploy_production_section(workflow)
    assert (
        "release-bundle.py pack --source . --output dist/runtime-bundle.tar"
        in production
    )
    assert (
        'source: "dist/runtime-bundle.tar,deploy/production/release-bundle.py"'
        in production
    )
    assert "release-bundle.py' activate --root /opt/vidi" in production

    # Deployment uploads an archive now. Verify the actual packaged helper,
    # including its digest, instead of requiring a separate workflow upload.
    bundle = runpy.run_path(str(REPO_ROOT / "deploy/production/release-bundle.py"))
    archive = tmp_path / "runtime-bundle.tar"
    digest = bundle["pack"](REPO_ROOT, archive, "v1.4.2", "a" * 40)
    _, files = bundle["verify"](archive, digest, "v1.4.2")
    assert (
        files["deploy/production/android-version-code.sh"]
        == ANDROID_VERSION_HELPER.read_bytes()
    )


def test_android_update_policy_is_not_an_operator_environment_setting():
    compose = COMPOSE_FILE.read_text(encoding="utf-8")
    env_example = (REPO_ROOT / "docs" / ".env.example").read_text(encoding="utf-8")
    play_setup = (REPO_ROOT / "docs" / "google-play-setup.md").read_text(
        encoding="utf-8"
    )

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
    assert 'grep -aFq -- "${PRODUCTION_VIDI_URL%/}/"' in android_build
    assert 'grep -aFq -- "${PRODUCTION_PANEL_URL%/}/"' not in android_build
    assert "vidi\\.example\\.com" in android_build


def test_release_separates_canonical_panel_and_mdm_origins():
    workflow = RELEASE_WORKFLOW.read_text(encoding="utf-8")

    # The Android API base is the canonical Vidi origin, never the panel host.
    assert "VIDI_API_BASE_URL: ${{ vars.PRODUCTION_VIDI_URL }}" in workflow
    assert "VIDI_API_BASE_URL: ${{ vars.PRODUCTION_PANEL_URL }}" not in workflow
    assert "VIDI_PASSKEY_ORIGIN: ${{ vars.PRODUCTION_PANEL_URL }}" in workflow
    assert "PRODUCTION_VIDI_URL: ${{ vars.PRODUCTION_VIDI_URL }}" in workflow
    assert "PRODUCTION_PANEL_URL: ${{ vars.PRODUCTION_PANEL_URL }}" in workflow
    assert "PRODUCTION_MDM_URL: ${{ vars.PRODUCTION_MDM_URL }}" in workflow
    assert (
        'for key in ("PRODUCTION_VIDI_URL", "PRODUCTION_PANEL_URL", "PRODUCTION_MDM_URL"):'
        in workflow
    )

    # Canonical API, DoH, and WebSocket smokes target the canonical origin.
    smoke = workflow.split("  production-smoke:", 1)[1].split(
        "  signed-apk-acceptance:", 1
    )[0]
    assert "${PRODUCTION_VIDI_URL}/api/health" in smoke
    assert "${PRODUCTION_VIDI_URL}/dns-query" in smoke
    assert "${PRODUCTION_VIDI_URL}/api/ws" in smoke
    assert "${PRODUCTION_PANEL_URL}/api/health" not in smoke
    # The alternate frontend still serves the dashboard without redirecting
    # to the canonical origin.
    assert "${PRODUCTION_PANEL_URL}/" in smoke
    assert "url_effective" in smoke
    assert '<div id="app"></div>' in smoke

    # Dashboard builds embed the canonical API origin and the passkey RP origin.
    dashboard = workflow.split("  verify-dashboard:", 1)[1]
    assert "VITE_VIDI_ORIGIN: ${{ vars.PRODUCTION_VIDI_URL }}" in dashboard
    assert "VITE_PASSKEY_ORIGIN: ${{ vars.PRODUCTION_PANEL_URL }}" in dashboard


def test_tagged_production_deployment_remains_enabled():
    workflow = RELEASE_WORKFLOW.read_text(encoding="utf-8")

    assert "  deploy-production:" in workflow
    assert "environment: production" in workflow
    assert (
        "  deploy-production:\n    name: Deploy production\n    needs: [release, upgrade-operations-executor]"
        in workflow
    )
    assert "publish-play-internal" not in _deploy_production_section(workflow)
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
    assert "name: mdm, path: services/mdm, context: ." in release_matrix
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


def test_android_build_reports_play_mode_to_the_finalizer():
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


def test_production_deploy_is_independent_and_never_writes_android_metadata():
    workflow = RELEASE_WORKFLOW.read_text(encoding="utf-8")
    deploy = _deploy_production_section(workflow)

    assert "needs: [release, upgrade-operations-executor]" in deploy
    assert "android-build" not in deploy
    assert "publish-play-internal" not in deploy
    assert "ANDROID_LATEST_POLICY_READY" not in deploy

    production_deploy = PRODUCTION_DEPLOY.read_text(encoding="utf-8")
    assert "android_latest" not in production_deploy
    assert "jsonb_each" not in production_deploy
    assert "capture_failure_diagnostics" in production_deploy
    assert "compose ps" in production_deploy
    assert "compose logs --no-color --tail=150" in production_deploy


def test_finalizer_is_the_only_release_metadata_writer_and_requires_convergence():
    workflow = RELEASE_WORKFLOW.read_text(encoding="utf-8")
    finalizer = _finalize_production_section(workflow)
    script = ANDROID_FINALIZER.read_text(encoding="utf-8")

    assert (
        "  finalize-production-release:\n"
        "    name: Finalize production release\n"
        "    needs: [android-build, production-smoke, operations-convergence, publish-play-internal]"
        in workflow
    )
    assert "always()" in finalizer
    assert "PRODUCTION_SMOKE_RESULT" in finalizer
    assert "DEPLOY_RESULT" not in finalizer
    assert "PLAY_RESULT" in finalizer
    assert '[[ "$PRODUCTION_SMOKE_RESULT" != success ]]' in finalizer
    assert 'test "$PLAY_RESULT" = success' in finalizer
    assert 'PLAY_PUBLISH_ENABLED" == false' in finalizer
    assert 'test "$PLAY_RESULT" = skipped' in finalizer
    assert 'test "$PRODUCTION_SMOKE_RESULT" = success' in finalizer
    assert "needs.deploy-production.result" not in finalizer
    assert "finalize-android-release.sh '${{ github.ref_name }}'" in finalizer
    assert 'source "$repo_root/deploy/production/android-version-code.sh"' in script
    assert ".deploy/active-release" in script
    assert "--single-transaction" in script
    assert "--set=release_tag=$release" in script
    assert "--set=version_code=$version_code" in script
    assert "printf '%s\\n' \"$sql\" | compose exec -T postgres" in script
    assert "--command=$sql" not in script
    sql_write = script.split("psql_in_postgres \\\n", 1)[1]
    assert "android_minimum_version_code" not in sql_write
    assert "jsonb_each" not in script
    assert "android_latest_release" in script
    assert "android_latest_version_code" in script

    # The application deployment and rollback cannot write release metadata.
    deploy = PRODUCTION_DEPLOY.read_text(encoding="utf-8")
    assert "android_latest" not in deploy
    assert "ANDROID_LATEST_POLICY_READY" not in deploy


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

    gate = _play_internal_gate_section(workflow)
    assert "needs: [verification, android-build]" in workflow
    assert "release" not in gate.split("    steps:", 1)[0]
    assert (
        "  deploy-production:\n    name: Deploy production\n    needs: [release, upgrade-operations-executor]"
        in workflow
    )
    finalizer = _finalize_production_section(workflow)
    assert "production-smoke" in finalizer
    assert "deploy-production" not in finalizer
    assert "publish-play-internal" in finalizer


def test_release_dependency_graph_converges_without_cycles():
    workflow = RELEASE_WORKFLOW.read_text(encoding="utf-8")
    expected = {
        "android-build": ["verification"],
        "play-internal-gate": ["verification", "android-build"],
        "publish-play-internal": ["play-internal-gate"],
        "release": ["verification"],
        "operations-bundle": ["verification"],
        "upgrade-operations-manager": ["verification", "operations-bundle"],
        "upgrade-operations-executor": [
            "operations-bundle",
            "upgrade-operations-manager",
        ],
        "operations-convergence": [
            "production-smoke",
            "operations-bundle",
            "upgrade-operations-executor",
        ],
        "deploy-production": ["release", "upgrade-operations-executor"],
        "finalize-production-release": [
            "android-build",
            "production-smoke",
            "operations-convergence",
            "publish-play-internal",
        ],
        "production-smoke": ["deploy-production"],
        "signed-apk-acceptance": ["finalize-production-release"],
        "publish-github-release": [
            "android-build",
            "release",
            "signed-apk-acceptance",
            "finalize-production-release",
        ],
    }
    actual = {job: _job_needs(workflow, job) for job in expected}
    assert actual == expected

    visiting: set[str] = set()
    visited: set[str] = set()

    def visit(job: str) -> None:
        assert job not in visiting, f"dependency cycle includes {job}"
        if job in visited:
            return
        visiting.add(job)
        for dependency in actual[job]:
            if dependency in actual:
                visit(dependency)
        visiting.remove(job)
        visited.add(job)

    for job in actual:
        visit(job)


def test_docker_matrix_runs_three_concurrent_and_keeps_all_images():
    workflow = RELEASE_WORKFLOW.read_text(encoding="utf-8")
    release_header = _release_job_header(workflow)

    assert "max-parallel: 3" in release_header
    assert release_header.count("max-parallel") == 1
    assert "fail-fast: false" in release_header
    for service in ("admin", "core", "dns", "mdm", "proxy", "backup"):
        assert f"name: {service}" in release_header


def test_deploy_chain_converges_before_release_completion():
    workflow = RELEASE_WORKFLOW.read_text(encoding="utf-8")

    assert (
        "  production-smoke:\n    name: Public production smoke checks\n    needs: deploy-production"
        in workflow
    )
    assert (
        "  signed-apk-acceptance:\n    name: Manual signed APK acceptance\n    needs: finalize-production-release"
        in workflow
    )
    assert "PLAY_PUBLISH_ENABLED:-false}" in workflow
    assert "environment: play-internal" in workflow
    assert "track: internal" in workflow
    assert "track: production" not in workflow
    assert (
        "publish-github-release:\n    name: Publish GitHub release\n    needs: [android-build, release, signed-apk-acceptance, finalize-production-release]"
        in workflow
    )
