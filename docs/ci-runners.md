# CI runner selection

Vidi uses one repository Actions variable, `CI_RUNNER_MODE`, to choose where CI and release jobs run.

- `github`: use GitHub-hosted `ubuntu-latest` runners.
- `self-hosted`: use the existing Vidi self-hosted labels (`vidi-light`, `vidi-light-fast`, `vidi-medium`, `vidi-heavy`, and `vidi-docker`).
- unset or any other value: preserve the self-hosted behavior for backward compatibility.

Set the variable under **Settings → Secrets and variables → Actions → Variables**. The same flag controls both `.github/workflows/ci.yml` and `.github/workflows/release.yml`; no workflow edit is required when switching modes.

Release Android jobs adapt `ANDROID_HOME`/`ANDROID_SDK_ROOT` to `/usr/local/lib/android/sdk` on GitHub-hosted runners and keep `/opt/android-sdk` on Vidi self-hosted runners. The CI Android job continues to use `android-actions/setup-android`, so it is portable in both modes.

The dashboard check uses `vidi-medium` in self-hosted mode. Each eligible runner must allow non-interactive sudo for Playwright's browser dependency installation. The job checks this before installing Chromium and Firefox; missing privileges fail the job instead of prompting for a password. Docker access is also required for the production-proxy and database browser fixtures.

Changing this variable affects only where Actions jobs execute. It does not change the native Operations manager/executor, production hosts, or runner-maintenance services.
