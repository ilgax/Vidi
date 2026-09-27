from fnmatch import fnmatchcase
from pathlib import Path
from unittest import TestCase

REPO_ROOT = Path(__file__).resolve().parents[3]
CI = (REPO_ROOT / ".github" / "workflows" / "ci.yml").read_text(encoding="utf-8")
RELEASE = (REPO_ROOT / ".github" / "workflows" / "release.yml").read_text(
    encoding="utf-8"
)


def _section(text: str, start: str, end: str | None = None) -> str:
    section = text.split(start, 1)[1]
    return section if end is None else section.split(end, 1)[0]


class WorkflowContractTests(TestCase):
    def test_all_systemd_units_trigger_isolated_validation(self):
        backup = _section(CI, "            backup:\n", "            operations:\n")
        patterns = [
            line.strip()[3:-1]
            for line in backup.splitlines()
            if line.strip().startswith("- '")
        ]
        for path in (
            *sorted((REPO_ROOT / "deploy/systemd").glob("*.*")),
            REPO_ROOT / "scripts/tests/test_systemd_units.py",
        ):
            relative = path.relative_to(REPO_ROOT).as_posix()
            self.assertTrue(
                any(fnmatchcase(relative, pattern) for pattern in patterns), relative
            )
        checks = _section(CI, "  backup-lint:\n", "  docker-build-core:\n")
        self.assertIn("python3 scripts/tests/test_systemd_units.py -v", checks)
        self.assertIn("python3 scripts/tests/test_systemd_units.py -v", RELEASE)

    def test_release_bundle_is_staged_and_verified_before_runtime_activation(self):
        deploy = _section(
            RELEASE, "  deploy-production:\n", "  finalize-production-release:\n"
        )
        self.assertIn("environment: production", deploy)
        self.assertIn("group: production", deploy)
        self.assertIn("needs: [release, upgrade-operations-executor]", deploy)
        self.assertIn(
            "target: /opt/vidi/.deploy/incoming/${{ github.run_id }}-${{ github.run_attempt }}",
            deploy,
        )
        self.assertIn(
            'source: "dist/runtime-bundle.tar,deploy/production/release-bundle.py"',
            deploy,
        )
        self.assertIn("--digest '${{ steps.bundle.outputs.digest }}'", deploy)
        self.assertIn('--commit "$GITHUB_SHA"', deploy)
        self.assertLess(
            deploy.index("release-bundle.py pack"), deploy.index("appleboy/scp-action")
        )
        self.assertLess(
            deploy.index("appleboy/scp-action"),
            deploy.index("activate --root /opt/vidi"),
        )
        for workflow in (CI, RELEASE):
            self.assertIn("python3 scripts/tests/test_release_bundle.py -v", workflow)

    def test_runner_maintenance_triggers_and_runs_operational_checks(self):
        operations = _section(CI, "            operations:\n", "            ci:\n")
        for path in (
            "deploy/runner-maintenance.sh",
            "deploy/runner-maintenance-v2.py",
            "deploy/runner-job-start.sh",
            "deploy/runner-job-completed.sh",
            "deploy/runner-job-guard.py",
            "deploy/install-runner-maintenance.sh",
            "deploy/systemd/vidi-runner-maintenance.*",
            "scripts/tests/test_runner_maintenance.py",
        ):
            self.assertIn(path, operations)
        checks = _section(CI, "  operations-check:\n", "  backup-check:\n")
        for command in (
            "bash -n deploy/runner-maintenance.sh",
            "shellcheck deploy/runner-maintenance.sh",
            "systemd-analyze verify deploy/systemd/vidi-runner-maintenance.service",
            "python3 scripts/tests/test_runner_maintenance.py -v",
        ):
            self.assertIn(command, checks)
            self.assertIn(command, RELEASE)

    def test_retired_native_client_has_no_ci_job_or_scope(self):
        self.assertFalse((REPO_ROOT / "ios").exists())
        for retired in (
            "ios-check:",
            "ios/**",
            "FILTER_IOS",
            "outputs.ios",
            "xcodebuild",
            "macos-",
        ):
            self.assertNotIn(retired, CI)
        dispatch = _section(CI, "  workflow_dispatch:\n", "\n\nconcurrency:")
        self.assertNotIn("          - ios\n", dispatch)

    def test_ci_exposes_granular_component_scopes(self):
        for scope in (
            "core",
            "dns",
            "mdm",
            "admin",
            "dashboard",
            "android",
            "backup",
            "operations",
            "ci",
        ):
            self.assertIn(f"      {scope}: ${{{{ steps.scope.outputs.{scope} }}}}", CI)
            self.assertIn(f"            {scope}:\n", CI)

        self.assertNotIn("            go:\n", CI)
        self.assertNotIn("go-tests:", CI)

    def test_core_and_dns_scopes_do_not_cross_trigger_service_work(self):
        core = _section(CI, "            core:\n", "            dns:\n")
        dns = _section(CI, "            dns:\n", "            mdm:\n")

        self.assertIn("services/core/**", core)
        self.assertIn(
            "services/dns/**", core
        )  # Relay imports the canonical DNS policy package
        self.assertIn("services/mdm/**", core)  # shared encrypted command contract
        self.assertIn("services/dns/**", dns)
        self.assertNotIn("services/core/**", dns)
        self.assertNotIn("services/mdm/**", dns)

    def test_core_dns_race_suites_are_full_only_and_relay_contract_always_runs(
        self,
    ):
        self.assertIn("Race test Core for full verification", CI)
        self.assertIn("Race test DNS for full verification", CI)
        self.assertEqual(CI.count("go test -race ./..."), 3)
        relay = _section(
            CI,
            "      - name: Verify Relay contracts\n",
            "      - name: Test incident transactions and authorization\n",
        )
        self.assertIn("working-directory: services/relay", relay)
        self.assertIn("go test -race ./...", relay)
        self.assertNotIn("if:", relay)
        self.assertIn("test_relay_contract.py", relay)
        core_filter = _section(CI, "            core:\n", "            dns:\n")
        self.assertIn("services/relay/**", core_filter)
        for job in ("core-test", "dns-test"):
            section = _section(CI, f"  {job}:\n")
            self.assertIn("needs.changes.outputs.full == 'true'", section)

        verify_go = _section(RELEASE, "  verify-go:\n", "  verify-dashboard:\n")
        self.assertIn("CGO_ENABLED=1 go test -race ./...", verify_go)
        self.assertEqual(verify_go.count("CGO_ENABLED=1 go test -race ./..."), 2)

    def test_admin_checks_share_one_runner_and_install(self):
        self.assertIn("  admin-check:\n", CI)
        self.assertNotIn("  admin-test:\n", CI)
        self.assertNotIn("  admin-lint:\n", CI)
        admin = _section(CI, "  admin-check:\n", "  dashboard-check:\n")
        self.assertEqual(admin.count("actions/checkout@v6"), 1)
        self.assertEqual(admin.count("pip install"), 1)
        # One install/runner; the production-chain probe runs once separately so
        # its actual child selectors and measurement evidence remain visible.
        self.assertEqual(admin.count("python -m pytest"), 2)
        self.assertIn("--ignore=tests/test_device_operations_migrated.py", admin)
        self.assertIn("python -m pytest tests/test_device_operations_migrated.py -v -s", admin)
        self.assertIn("python -m pytest tests/", admin)
        for command in ("python -m pytest", "ruff check .", "mypy app/"):
            self.assertIn(command, admin)

    def test_deployment_contracts_use_existing_admin_scope(self):
        self.assertFalse(
            (REPO_ROOT / ".github/workflows/deployment-contracts.yml").exists()
        )
        self.assertNotIn("admin-deployment-contracts", CI)
        for scope in ("deployment", "contracts"):
            self.assertNotIn(f"{scope}:", CI)
            self.assertNotIn(f"outputs.{scope}", CI)
            self.assertNotIn(f"          - {scope}\n", CI)

        admin_filter = _section(CI, "            admin:\n", "            dashboard:\n")
        patterns = [
            line.strip().removeprefix("- ").strip("'")
            for line in admin_filter.splitlines()
            if line.strip().startswith("- ")
        ]
        self.assertEqual(
            set(patterns),
            {
                "services/admin/**",
                "services/core/**",
                "go.work",
                "go.work.sum",
                "pyproject.toml",
                ".pre-commit-config.yaml",
                "deploy/**",
                "scripts/**",
                "docker-compose.yml",
                "docker-compose.dev.yml",
                ".github/workflows/**",
            },
        )
        for path in (
            "deploy/production/deploy.sh",
            "scripts/tests/deploy-rollback-rehearsal.sh",
            "docker-compose.yml",
            "docker-compose.dev.yml",
            ".github/workflows/release.yml",
            "services/admin/app/main.py",
            "services/core/internal/api/app_blocking.go",
            "services/core/internal/api/student_transfer_application_test.go",
            "services/admin/tests/test_deployment_security.py",
            "services/admin/tests/test_workflow_contract.py",
        ):
            with self.subTest(path=path):
                self.assertTrue(any(fnmatchcase(path, pattern) for pattern in patterns))
        for path in (
            "services/dns/main.go",
            "services/mdm/init-db.sh",
            "services/proxy/vidi.conf",
            "dashboard/src/main.ts",
            "android/app/build.gradle.kts",
            "docs/README.md",
        ):
            with self.subTest(path=path):
                self.assertFalse(
                    any(fnmatchcase(path, pattern) for pattern in patterns)
                )

        self.assertIn('[[ "$FILTER_ADMIN" == true ]] && set_scope admin', CI)
        admin = _section(CI, "  admin-check:\n", "  dashboard-check:\n")
        self.assertIn("needs: changes", admin)
        self.assertIn("needs.changes.outputs.admin == 'true'", admin)

    def test_dashboard_artifact_is_only_uploaded_for_proxy_consumer(self):
        dashboard = _section(CI, "  dashboard-check:\n", "  android-verify:\n")
        self.assertIn("Upload dashboard dist for proxy contract", dashboard)
        upload = dashboard.split("Upload dashboard dist for proxy contract", 1)[1]
        self.assertIn("needs.changes.outputs.proxy-image == 'true'", upload)
        proxy = _section(CI, "  docker-build-proxy:\n", "  docker-build-backup:\n")
        self.assertIn("actions/download-artifact@v8", proxy)
        self.assertNotIn("npm ci", proxy)

    def test_image_filters_are_service_specific(self):
        core_image = _section(
            CI, "            core-image:\n", "            dns-image:\n"
        )
        dns_image = _section(CI, "            dns-image:\n", "            mdm-image:\n")
        self.assertIn("services/core/Dockerfile", core_image)
        self.assertIn("services/core/go.mod", core_image)
        self.assertNotIn("services/core/**", core_image)
        self.assertNotIn("services/dns/", core_image)
        self.assertIn("services/dns/Dockerfile", dns_image)
        self.assertIn("services/dns/go.mod", dns_image)
        self.assertNotIn("services/core/", dns_image)
        self.assertNotIn("services/mdm/", dns_image)

        for image in (
            "core-image",
            "dns-image",
            "mdm-image",
            "admin-image",
            "proxy-image",
            "backup-image",
        ):
            self.assertIn(f"{image}: ${{{{ steps.scope.outputs.{image} }}}}", CI)
            self.assertIn(f"docker-build-{image.removesuffix('-image')}", CI)

    def test_backup_and_operations_scopes_are_separated(self):
        backup = _section(CI, "            backup:\n", "            operations:\n")
        operations = _section(CI, "            operations:\n", "            ci:\n")

        self.assertIn("scripts/backupctl", backup)
        self.assertIn("deploy/backup-recovery.compose.yml", backup)
        self.assertNotIn("scripts/**", backup)
        self.assertNotIn("deploy/**", backup)
        self.assertIn("deploy/production/**", operations)
        self.assertIn("scripts/tests/deploy-rollback-rehearsal.sh", operations)
        self.assertIn("scripts/tests/initial-database-rehearsal.py", operations)
        operations_check = _section(CI, "  operations-check:\n", "  backup-check:\n")
        self.assertIn(
            "python scripts/tests/initial-database-rehearsal.py", operations_check
        )

        backup_check = _section(CI, "  backup-check:\n", "  backup-lint:\n")
        self.assertIn("scripts/tests/backup-compose.yml up --build", backup_check)
        self.assertIn("if: always()", backup_check)
        self.assertIn("  backup-lint:\n", CI)

    def test_manual_scope_does_not_enable_everything_unless_full(self):
        dispatch = _section(CI, "  workflow_dispatch:\n", "\n\nconcurrency:")
        self.assertIn("scope:", dispatch)
        for scope in (
            "core",
            "dns",
            "admin",
            "dashboard",
            "android",
            "operations",
            "full",
        ):
            self.assertIn(f"          - {scope}", dispatch)
        resolver = _section(
            CI,
            '          if [[ "$EVENT_NAME" == "workflow_dispatch" ]]',
            "  core-test:",
        )
        self.assertIn('case "$DISPATCH_SCOPE"', resolver)
        self.assertIn("full)", resolver)
        self.assertNotIn('set_scope "core"\n                set_scope "dns"', resolver)

    def test_ci_and_release_support_one_runner_mode_flag(self):
        for workflow in (CI, RELEASE):
            self.assertIn("CI_RUNNER_MODE=github", workflow)
            run_lines = [
                line.strip()
                for line in workflow.splitlines()
                if line.strip().startswith("runs-on:")
            ]
            self.assertTrue(run_lines)
            static_hosted = 0
            for line in run_lines:
                if line == "runs-on: ubuntu-latest":
                    static_hosted += 1
                    continue
                self.assertIn("vars.CI_RUNNER_MODE == 'github'", line)
                self.assertIn("ubuntu-latest", line)
                self.assertIn("self-hosted", line)
                self.assertIn("Linux", line)
                self.assertIn("X64", line)
            self.assertEqual(static_hosted, 1 if workflow == CI else 0)

        checkout_ref = "ref: ${{ github.event.pull_request.head.sha || github.sha }}"
        expected_runners = {
            "changes": "vidi-light",
            "core-test": "vidi-medium",
            "dns-test": "vidi-medium",
            "golangci-lint-core": "vidi-medium",
            "golangci-lint-dns": "vidi-light-fast",
            "admin-check": "vidi-medium",
            "android-verify": "vidi-heavy",
            "operations-check": "vidi-light",
            "backup-check": "vidi-medium",
            "backup-lint": "vidi-light",
        }
        job_order = ("changes", "core-test", "dns-test", "golangci-lint-core",
                     "golangci-lint-dns", "admin-check", "dashboard-check", "android-verify",
                     "operations-check", "backup-check", "backup-lint")
        for index, job in enumerate(job_order):
            next_job = (
                job_order[index + 1]
                if index + 1 < len(job_order)
                else "docker-build-core"
            )
            section = _section(CI, f"  {job}:\n", f"\n  {next_job}:")
            self.assertIn(checkout_ref, section)
            self.assertIn("ubuntu-latest", section)
            if job == "dashboard-check":
                self.assertIn("runs-on: ubuntu-latest", section)
                self.assertNotIn("self-hosted", section)
            else:
                self.assertIn(expected_runners[job], section)
                self.assertIn("self-hosted", section)

        for job in ("core", "dns", "mdm", "admin", "proxy", "backup"):
            section = _section(
                CI,
                f"  docker-build-{job}:\n",
                "\n  docker-build-" if job != "backup" else None,
            )
            self.assertIn("github.event_name != 'pull_request'", section)
            self.assertIn("github.event_name != 'pull_request_target'", section)
            self.assertIn(checkout_ref, section)
            self.assertIn("vidi-docker", section)
            self.assertIn("ubuntu-latest", section)
            self.assertIn("self-hosted", section)

        self.assertIn(
            "ANDROID_HOME: ${{ vars.CI_RUNNER_MODE == 'github' && '/usr/local/lib/android/sdk' || '/opt/android-sdk' }}",
            RELEASE,
        )
        self.assertIn(
            "ANDROID_SDK_ROOT: ${{ vars.CI_RUNNER_MODE == 'github' && '/usr/local/lib/android/sdk' || '/opt/android-sdk' }}",
            RELEASE,
        )
        self.assertIn("Prepare Firebase Android config for an untrusted PR", CI)
        self.assertIn("if: ${{ github.event_name != 'pull_request_target' }}", CI)

    def test_skipped_image_dependencies_fail_closed(self):
        for job, output, dependency in (
            ("core", "core-image", "core-test"),
            ("dns", "dns-image", "dns-test"),
            ("admin", "admin-image", "admin-check"),
            ("proxy", "proxy-image", "dashboard-check"),
            ("backup", "backup-image", "backup-check"),
        ):
            section = _section(
                CI,
                f"  docker-build-{job}:\n",
                "\n  docker-build-" if job != "backup" else None,
            )
            self.assertIn("always()", section)
            self.assertIn(f"needs.changes.outputs.{output} == 'true'", section)
            self.assertIn(f"needs.{dependency}.result == 'success'", section)

    def test_release_keeps_complete_images_and_production_gates(self):
        release_matrix = _section(
            RELEASE, "  release:\n", "  publish-github-release:\n"
        )
        for service in ("admin", "core", "dns", "mdm", "proxy", "backup"):
            self.assertIn(f"name: {service}", release_matrix)

        self.assertIn("Verify signed physical backup and restore", RELEASE)
        self.assertIn("environment: production", RELEASE)
        self.assertIn("environment: play-internal", RELEASE)
        self.assertIn("android-release-apk", RELEASE)
        self.assertIn("signed-apk-acceptance", RELEASE)
        self.assertIn("production-smoke", RELEASE)
        self.assertIn("cancel-in-progress: false", RELEASE)
        self.assertIn("startsWith(github.ref, 'refs/tags/v')", RELEASE)

    def test_release_finalization_waits_for_public_smoke(self):
        finalizer = _section(
            RELEASE, "  finalize-production-release:\n", "  production-smoke:\n"
        )
        smoke = _section(RELEASE, "  production-smoke:\n", "  signed-apk-acceptance:\n")
        signed_acceptance = _section(
            RELEASE, "  signed-apk-acceptance:\n", "  publish-github-release:\n"
        )
        deploy = _section(
            RELEASE, "  deploy-production:\n", "  finalize-production-release:\n"
        )

        self.assertIn(
            "needs: [android-build, production-smoke, operations-convergence, publish-play-internal]",
            finalizer,
        )
        self.assertIn("needs: deploy-production", smoke)
        self.assertIn('[[ "$PRODUCTION_SMOKE_RESULT" != success ]]', finalizer)
        self.assertNotIn("DEPLOY_RESULT", finalizer)
        self.assertNotIn("needs.deploy-production.result", finalizer)
        self.assertIn("needs: finalize-production-release", signed_acceptance)
        self.assertIn(
            "needs: [android-build, release, signed-apk-acceptance, finalize-production-release]",
            RELEASE,
        )

        # The Play and Docker/server lanes start independently and only meet at
        # finalization after the public production gate has completed.
        self.assertIn("needs: [verification, android-build]", RELEASE)
        self.assertIn("  release:\n    needs: verification", RELEASE)
        self.assertIn("needs: [release, upgrade-operations-executor]", deploy)
        self.assertNotIn("publish-play-internal", deploy)

        # Play-disabled releases remain successful no-ops only after healthy
        # public smoke checks; they are not treated as Play publication.
        self.assertIn('PLAY_PUBLISH_ENABLED" == false', finalizer)
        self.assertIn('test "$PLAY_RESULT" = skipped', finalizer)
        self.assertIn('test "$PRODUCTION_SMOKE_RESULT" = success', finalizer)
        self.assertIn("finalize_android=false", finalizer)


if __name__ == "__main__":
    import unittest

    unittest.main()
