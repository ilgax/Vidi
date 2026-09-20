import {defineConfig, devices} from '@playwright/test'
import {readFileSync} from 'node:fs'

function proxyServer(): string | undefined {
  const stateFile = process.env.VIDI_CSP_STATE
  if (!stateFile) return undefined
  return (JSON.parse(readFileSync(stateFile, 'utf8')) as {proxyServer?: string}).proxyServer
}

export default defineConfig({
  testDir: '.',
  testMatch: 'specs/**/*.spec.ts',
  timeout: 60_000,
  expect: {timeout: 15_000},
  fullyParallel: false,
  workers: 1,
  retries: 0,
  forbidOnly: true,
  reporter: [['list']],
  outputDir: process.env.VIDI_CSP_ARTIFACTS ?? 'test-results',
  use: {
    ignoreHTTPSErrors: true,
    proxy: proxyServer() ? {server: proxyServer() as string} : undefined,
    actionTimeout: 15_000,
    navigationTimeout: 30_000,
    trace: 'off',
    video: 'off',
    screenshot: 'off',
  },
  projects: [
    {
      name: 'chromium',
      use: {
        ...devices['Desktop Chrome'],
        // Service worker script fetches are not covered by the per-context
        // ignoreHTTPSErrors override; the test-owned certificate only exists
        // in this browser profile.
        launchOptions: {args: ['--ignore-certificate-errors']},
      },
    },
    {name: 'firefox', use: {...devices['Desktop Firefox']}},
  ],
})