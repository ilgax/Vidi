import {expect, test, type BrowserContext} from '@playwright/test'
import {
  clearRequests,
  cspViolations,
  loginPosts,
  requests,
  setControl,
  state,
  storedToken,
  submitPasswordLogin,
  trackCspViolations,
  waitForDashboard,
} from '../helpers'

const errorBanner = 'p.text-rose-600'

async function denyNotifications(context: BrowserContext): Promise<void> {
  await context.addInitScript(() => {
    Object.defineProperty(window.Notification, 'permission', {configurable: true, get: () => 'denied'})
    Object.defineProperty(window.Notification, 'requestPermission', {
      configurable: true,
      value: async () => 'denied',
    })
  })
}

test.describe('password login through the real API client', () => {
  test.beforeEach(() => {
    setControl({login: 'ok'})
    clearRequests()
  })

  test('alternate panel origin logs in through the canonical API client', async ({browser}) => {
    const context = await browser.newContext({ignoreHTTPSErrors: true})
    await denyNotifications(context)
    const page = await context.newPage()
    await trackCspViolations(page)

    await submitPasswordLogin(page, state.panel)
    await waitForDashboard(page, state.panel)

    expect(new URL(page.url()).host).toBe(new URL(state.panel).host)
    expect(await storedToken(page)).toBe('test-access-token')
    expect(loginPosts(state.panel)).toHaveLength(1)
    expect(
      requests().some(
        (request) =>
          request.method === 'GET' && request.path === '/api/auth/me' && request.authorization === 'present',
      ),
    ).toBe(true)
    expect(await cspViolations(page)).toEqual([])
    await context.close()
  })

  test('canonical origin logs in through the same built dashboard', async ({browser}) => {
    const context = await browser.newContext({ignoreHTTPSErrors: true})
    await denyNotifications(context)
    const page = await context.newPage()
    await trackCspViolations(page)

    await submitPasswordLogin(page, state.canonical)
    await waitForDashboard(page, state.canonical)

    expect(new URL(page.url()).host).toBe(new URL(state.canonical).host)
    expect(await storedToken(page)).toBe('test-access-token')
    expect(loginPosts(state.canonical)).toHaveLength(1)
    expect(await cspViolations(page)).toEqual([])
    await context.close()
  })

  test('a 401 still reports invalid credentials without an authenticated session', async ({browser}) => {
    setControl({login: 'unauthorized'})
    const context = await browser.newContext({ignoreHTTPSErrors: true})
    const page = await context.newPage()

    await submitPasswordLogin(page, state.canonical)
    await expect(page.locator(errorBanner)).toBeVisible()
    await expect(page.locator(errorBanner)).toHaveText(/invalid|geçersiz/i)
    expect(new URL(page.url()).pathname).toBe('/login')
    expect(await storedToken(page)).toBeNull()
    expect(loginPosts(state.canonical)).toHaveLength(1)
    await context.close()
  })

  test('an unreachable API stays an availability failure, not a login success', async ({browser}) => {
    setControl({login: 'error'})
    const context = await browser.newContext({ignoreHTTPSErrors: true})
    const page = await context.newPage()

    await submitPasswordLogin(page, state.canonical)
    await expect(page.locator(errorBanner)).toBeVisible()
    await expect(page.locator(errorBanner)).toHaveText(/unable|bağlantı/i)
    expect(new URL(page.url()).pathname).toBe('/login')
    expect(await storedToken(page)).toBeNull()
    await context.close()
  })

  test('denied notifications do not block a correct password login', async ({browser}) => {
    const context = await browser.newContext({ignoreHTTPSErrors: true})
    await context.addInitScript(() => {
      Object.defineProperty(window.Notification, 'requestPermission', {
        configurable: true,
        value: async () => 'denied',
      })
    })
    const page = await context.newPage()

    await submitPasswordLogin(page, state.canonical)
    await waitForDashboard(page, state.canonical)

    expect(await storedToken(page)).toBe('test-access-token')
    expect(await page.evaluate(() => navigator.serviceWorker.getRegistration().then((entry) => Boolean(entry)))).toBe(
      false,
    )
    await context.close()
  })

  test('a controlled worker registration failure does not block login', async ({browser}) => {
    const context = await browser.newContext({ignoreHTTPSErrors: true})
    await context.addInitScript(() => {
      Object.defineProperty(window.Notification, 'permission', {configurable: true, get: () => 'granted'})
      Object.defineProperty(window.Notification, 'requestPermission', {
        configurable: true,
        value: async () => 'granted',
      })
      Object.defineProperty(navigator.serviceWorker, 'register', {
        configurable: true,
        value: () => Promise.reject(new Error('controlled worker registration failure')),
      })
    })
    const page = await context.newPage()

    await submitPasswordLogin(page, state.canonical)
    await waitForDashboard(page, state.canonical)

    expect(await storedToken(page)).toBe('test-access-token')
    expect(loginPosts(state.canonical)).toHaveLength(1)
    await context.close()
  })
})