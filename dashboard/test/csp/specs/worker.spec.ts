import {expect, test, type Page} from '@playwright/test'
import {
  clearRequests,
  gstaticRequests,
  loginPosts,
  setControl,
  state,
  storedToken,
  submitPasswordLogin,
  waitForDashboard,
} from '../helpers'

const appImportPath = new URL(state.workerImports[0]).pathname
const messagingImportPath = new URL(state.workerImports[1]).pathname

async function waitForActiveWorker(page: Page, timeoutMs = 25_000): Promise<boolean> {
  const deadline = Date.now() + timeoutMs
  while (Date.now() < deadline) {
    // The app path registers with Firebase's dedicated scope, so every
    // registration must be inspected rather than getRegistration() alone.
    const active = await page.evaluate(() =>
      navigator.serviceWorker
        .getRegistrations()
        .then((registrations) => registrations.some((registration) => Boolean(registration.active))),
    )
    if (active) return true
    await page.waitForTimeout(250)
  }
  return false
}

async function requestWorkerRegistration(page: Page): Promise<string | null> {
  return page.evaluate(async () => {
    try {
      await navigator.serviceWorker.register('/firebase-messaging-sw.js')
      return null
    } catch (error) {
      return String(error)
    }
  })
}

test.describe('Firebase messaging worker under the delivered policy', () => {
  test.beforeEach(() => {
    clearRequests()
  })

  test('registers, activates, and evaluates both pinned compat imports', async ({browser}) => {
    setControl({gstatic: 'ok'})
    const context = await browser.newContext({ignoreHTTPSErrors: true})
    const page = await context.newPage()
    await page.goto(`${state.canonical}/login`)

    expect(await requestWorkerRegistration(page)).toBeNull()
    expect(await waitForActiveWorker(page)).toBe(true)

    await expect
      .poll(() => gstaticRequests(appImportPath).filter((entry) => entry.status === 200).length)
      .toBeGreaterThan(0)
    await expect
      .poll(() => gstaticRequests(messagingImportPath).filter((entry) => entry.status === 200).length)
      .toBeGreaterThan(0)

    // Playwright exposes service worker handles on Chromium; on Firefox the
// evaluation proof is activation plus the recorded 200 responses above.
    if (browser.browserType().name() === 'chromium') {
      await expect.poll(() => context.serviceWorkers().length).toBeGreaterThan(0)
      const worker = context.serviceWorkers()[0]
      const sdk = await worker.evaluate(() => ({
        firebase: typeof (self as unknown as {firebase?: unknown}).firebase !== 'undefined',
        messaging:
          typeof (self as unknown as {firebase?: {messaging?: unknown}}).firebase?.messaging === 'function',
      }))
      expect(sdk).toEqual({firebase: true, messaging: true})
    }
    await context.close()
  })

  test('login with granted notifications and non-functional FCM still succeeds', async ({browser}) => {
    setControl({gstatic: 'ok', fcmToken: 'fail'})
    const context = await browser.newContext({ignoreHTTPSErrors: true})
    await context.addInitScript(() => {
      Object.defineProperty(window.Notification, 'permission', {configurable: true, get: () => 'granted'})
      Object.defineProperty(window.Notification, 'requestPermission', {
        configurable: true,
        value: async () => 'granted',
      })
    })
    const page = await context.newPage()

    await submitPasswordLogin(page, state.canonical)
    await waitForDashboard(page, state.canonical)

    expect(await storedToken(page)).toBe('test-access-token')
    expect(loginPosts(state.canonical)).toHaveLength(1)
    // Token provisioning is best-effort; worker registration through the app
    // path must still happen under the delivered worker policy.
    expect(await waitForActiveWorker(page)).toBe(true)
    await expect
      .poll(() => gstaticRequests(appImportPath).filter((entry) => entry.status === 200).length)
      .toBeGreaterThan(0)
    await context.close()
  })

  test('a fresh registration succeeds after an intentionally failed registration', async ({browser}) => {
    setControl({gstatic: 'fail'})
    const context = await browser.newContext({ignoreHTTPSErrors: true})
    const page = await context.newPage()
    await page.goto(`${state.canonical}/login`)

    const failedAttempt = await requestWorkerRegistration(page)
    expect(failedAttempt).not.toBeNull()
    await expect
      .poll(() => gstaticRequests(appImportPath).filter((entry) => entry.status === 503).length)
      .toBeGreaterThan(0)
    expect(await waitForActiveWorker(page, 3_000)).toBe(false)

    setControl({gstatic: 'ok'})
    expect(await requestWorkerRegistration(page)).toBeNull()
    expect(await waitForActiveWorker(page)).toBe(true)
    await expect
      .poll(() => gstaticRequests(appImportPath).filter((entry) => entry.status === 200).length)
      .toBeGreaterThan(0)
    await context.close()
  })
})