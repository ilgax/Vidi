import {expect, test, type APIResponse, type Response} from '@playwright/test'
import {join} from 'node:path'
import {localFileRelative, state} from '../helpers'

const workerAllowance = state.workerImports.join(' ')
const canonicalHost = new URL(state.canonical).host

async function headerPairs(response: APIResponse | Response): Promise<Array<{name: string; value: string}>> {
  const pairs = response.headersArray()
  return Array.isArray(pairs) ? pairs : await pairs
}

async function effectiveCsp(response: APIResponse | Response): Promise<string> {
  const policies = (await headerPairs(response))
    .filter((header) => header.name.toLowerCase() === 'content-security-policy')
    .map((header) => header.value)
  expect(policies, 'exactly one enforced CSP header').toHaveLength(1)
  return policies[0]
}

async function expectBaselineHeaders(response: APIResponse | Response): Promise<void> {
  const entries = (await headerPairs(response)).map((header) => [header.name.toLowerCase(), header.value])
  const headers = Object.fromEntries(entries)
  // Firefox may split a comma-joined Permissions-Policy into several entries.
  const permissionsPolicy = entries
    .filter(([name]) => name === 'permissions-policy')
    .map(([, value]) => value)
    .join(',')
  expect(headers['strict-transport-security']).toContain('max-age=63072000')
  expect(headers['x-frame-options']).toBe('DENY')
  expect(headers['x-content-type-options']).toBe('nosniff')
  expect(headers['referrer-policy']).toBe('strict-origin-when-cross-origin')
  expect(permissionsPolicy).toContain('camera=()')
}

function expectDocumentPolicy(policy: string): void {
  expect(policy).toContain("default-src 'self'")
  expect(policy).toContain("script-src 'self' https://*.firebaseio.com https://apis.google.com")
  expect(policy).toContain(
    `connect-src 'self' https://${canonicalHost} wss://${canonicalHost} https://*.googleapis.com`,
  )
  expect(policy).toContain("worker-src 'self'")
  expect(policy).toContain("frame-ancestors 'none'")
  for (const forbidden of ['gstatic', "'unsafe-inline'", "'unsafe-eval'", '$']) {
    expect(policy, `document policy must not contain ${forbidden}`).not.toContain(forbidden)
  }
}

test.describe('rendered proxy response policy', () => {
  test('delivers one header-only policy on the root document', async ({request}) => {
    const response = await request.get(`${state.canonical}/`)
    expect(response.status()).toBe(200)
    await expectBaselineHeaders(response)
    expectDocumentPolicy(await effectiveCsp(response))

    const html = await response.text()
    expect(html).toContain('<div id="app"></div>')
    expect(html.toLowerCase()).not.toContain('content-security-policy')
  })

  test('keeps the document policy on SPA routes and static assets', async ({request}) => {
    for (const path of ['/login', '/alerts']) {
      const response = await request.get(`${state.canonical}${path}`)
      expect(response.status()).toBe(200)
      expectDocumentPolicy(await effectiveCsp(response))
      expect(await response.text()).toContain('<div id="app"></div>')
    }

    const asset = localFileRelative(join(state.distDir, 'index.html'), /src="(\/assets\/[^"]+\.js)"/)
    const assetResponse = await request.get(`${state.canonical}${asset}`)
    expect(assetResponse.status()).toBe(200)
    expect(assetResponse.headers()['content-type']).toContain('javascript')
    expectDocumentPolicy(await effectiveCsp(assetResponse))
  })

  test('adds the pinned worker imports to the exact worker response only', async ({request}) => {
    const response = await request.get(`${state.canonical}${state.workerPath}`)
    expect(response.status()).toBe(200)
    expect(response.headers()['content-type']).toContain('javascript')
    await expectBaselineHeaders(response)
    const policy = await effectiveCsp(response)
    expect(policy).toContain(
      `script-src 'self' https://*.firebaseio.com https://apis.google.com ${workerAllowance};`,
    )
    expect(policy).toContain("default-src 'self'")
    expect(policy).toContain("frame-ancestors 'none'")
    expect(policy).not.toContain("'unsafe-inline'")
    expect(policy).not.toContain("'unsafe-eval'")
    expect(await response.text()).toContain('importScripts')

    const withQuery = await request.get(`${state.canonical}${state.workerPath}?version=12.11.0`)
    expect(withQuery.status()).toBe(200)
    expect(await effectiveCsp(withQuery)).toContain(workerAllowance)
  })

  test('never leaks the worker allowance to similarly named paths', async ({request}) => {
    for (const path of [
      '/firebase-messaging-sw.js.bak',
      '/assets/firebase-messaging-sw.js',
      '/other/firebase-messaging-sw.js',
      '/Firebase-Messaging-Sw.js',
      `${state.workerPath}/`,
    ]) {
      const response = await request.get(`${state.canonical}${path}`)
      expect(response.status(), path).toBe(200)
      expect(await effectiveCsp(response), path).not.toContain('gstatic')
      expect(await response.text(), path).toContain('<div id="app"></div>')
    }
  })

  test('keeps API responses free of the worker allowance and no-store cached', async ({request}) => {
    const response = await request.get(`${state.canonical}/api/health`)
    await expectBaselineHeaders(response)
    expect(await effectiveCsp(response)).not.toContain('gstatic')
    expect(response.headers()['cache-control']).toContain('no-store')
  })

  test('404s a missing worker instead of serving the SPA document', async ({request}) => {
    const missing = await request.get(`${state.missingWorkerOrigin}${state.workerPath}`)
    expect(missing.status()).toBe(404)
    expect(await missing.text()).not.toContain('<div id="app">')
    expect(missing.headers()['x-frame-options']).toBe('DENY')

    const root = await request.get(`${state.missingWorkerOrigin}/`)
    expect(root.status()).toBe(200)
    expect(await root.text()).toContain('<div id="app">')
  })

  test('keeps the MDM server policy unchanged and worker-import free', async ({browser}) => {
    // Use a real navigation so the browser sends the MDM virtual host and
    // port exactly as a device would; the APIRequestContext is not used here.
    const context = await browser.newContext({ignoreHTTPSErrors: true})
    const page = await context.newPage()
    const response = await page.goto(`${state.mdm}/mdm`, {waitUntil: 'commit'})
    expect(response, 'MDM response').not.toBeNull()
    const policy = await effectiveCsp(response as Response)
    expect(policy).toContain("default-src 'self'")
    expect(policy).not.toContain('gstatic')
    expect(policy).not.toContain('worker-src')
    await expectBaselineHeaders(response as Response)
    await context.close()
  })
})