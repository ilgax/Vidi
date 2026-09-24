import {expect, test, type Page} from '@playwright/test'
import {readFileSync} from 'node:fs'
import {clearRequests, cspViolations, requests, setControl, state, submitPasswordLogin, trackCspViolations, waitForDashboard} from '../helpers'


async function expectVerifiedInventory(page: Page) {
  try {
    await expect(page.getByRole('status').filter({hasText: 'Result verified'}).first()).toBeVisible()
  } catch (error) {
    // Keep failure diagnostics bounded and free of tokens/device identifiers.
    console.log('Inventory status labels:', await page.getByRole('status').allTextContents())
    throw error
  }
}

test.describe('real Core operations behind the rendered production policy', () => {
  test.skip(!state.operations, 'run the existing harness with --operations')
  // Keep the rendered 10r/s, burst-20 policy intact between fixture journeys.
  test.beforeEach(async ({page}) => {
    // A panel-origin request also incurs a CORS preflight at the canonical API.
    // Space this test's background requests so the rendered 10r/s proxy policy
    // does not reject the operation under test during the dashboard page load.
    let nextPanelRequest = 0
    await page.route(`${state.canonical}/api/**`, async route => {
      if (page.url().startsWith(state.panel)) {
        const scheduled = Math.max(Date.now(), nextPanelRequest)
        nextPanelRequest = scheduled + 250
        await new Promise(resolve => setTimeout(resolve, Math.max(0, scheduled - Date.now())))
      }
      await route.continue()
    })
    page.on('response', async response => {
      if (!response.url().match(/\/devices\/[^/]+\/operations$/) || !response.ok()) return
      const body = await response.json().catch(() => null)
      const completed = body?.data?.items?.filter((item: any) => item.kind === 'ios_inventory' && item.terminal)
      if (completed?.length) console.log('Inventory completion evidence:', completed.slice(0, 1).map(({kind, state, evidence, result_code}: any) => ({kind, state, evidence, result_code})))
    })
    await page.waitForTimeout(2500)
  })
  for (const origin of [state.canonical, state.panel]) {
    test(`recovers ambiguous completed inventory across a real reload from ${origin}`, async ({page}) => {
      const fixture = JSON.parse(readFileSync(`${state.stateDir}/operations.json`, 'utf8')) as {device: string; token: string; rotatedToken: string}
      setControl({operations: 'on'}); clearRequests()
      await page.addInitScript(() => {localStorage.setItem('locale', 'en'); Object.defineProperty(window.Notification, 'permission', {configurable: true, get: () => 'denied'}); Object.defineProperty(window.Notification, 'requestPermission', {configurable: true, value: async () => 'denied'})})
      await submitPasswordLogin(page, origin); await waitForDashboard(page, origin)
      await page.waitForTimeout(2500)
      const refreshPath = `/api/teacher/devices/${fixture.device}/ios/apps/refresh`
      let operationID = '', requestID = '', submissions = 0, lookupFailed = false
      const lookups: string[] = []
      await page.route(`**${refreshPath}`, async route => {
        submissions++; requestID ||= route.request().headers()['idempotency-key']!
        const response = await route.fetch() // Actual Core acceptance commits first.
        operationID = (await response.json()).meta.operation.operation_id
        await route.abort('failed') // Lose only the response, not the accepted work.
      })
      await page.route('**/api/teacher/operations/lookup?*', async route => {
        lookups.push(new URL(route.request().url()).searchParams.get('client_request_id')!)
        if (!lookupFailed) {lookupFailed = true; await route.abort('failed')} else await route.continue()
      })
      await page.goto(`${origin}/devices/${fixture.device}/apps`)
      await expect.poll(() => lookupFailed).toBe(true)
      const hints = () => page.evaluate(() => Object.entries(sessionStorage).filter(([key]) => key.startsWith('vidi-operation:')).map(([,value]) => JSON.parse(value)))
      await expect.poll(async () => (await hints()).some(h => h.client_request_id === requestID && !h.operation_id)).toBe(true)
      await page.waitForTimeout(2500) // Drain the production proxy burst before reconnect/reload.
      // Normal authenticated rotation changes token bytes, not the receipt owner.
      await page.evaluate(token => window.dispatchEvent(new CustomEvent('vidi:token-refreshed', {detail: token})), fixture.rotatedToken)
      await expect.poll(async () => (await hints()).some(h => h.client_request_id === requestID && !h.operation_id)).toBe(true)
      await page.waitForTimeout(2500)
      // Pause the actual reload until the original operation is already terminal.
      // Pending-command deduplication therefore cannot hide a second submission.
      await page.route(`${origin}/devices/${fixture.device}/apps`, async route => {
        setControl({operations: 'on', inventory: 'complete'})
        await expect.poll(async () => {
          const response = await page.request.get(`${state.canonical}/api/teacher/operations/${operationID}`, {headers: {Authorization: `Bearer ${fixture.token}`}})
          return response.ok() && (await response.json()).data.terminal
        }, {intervals: [1000]}).toBe(true)
        await route.continue()
      })
      await page.reload()
      await expect.poll(() => lookups.length).toBe(2)
      expect(lookups).toEqual([requestID, requestID])
      await expect(page.getByText('The device reported an empty visible-app list.', {exact: true})).toBeVisible()
      await expectVerifiedInventory(page)
      await page.waitForTimeout(1200)
      expect(submissions).toBe(1)
      expect(requests().filter(r => r.method === 'POST' && r.path === refreshPath)).toHaveLength(1)
    })
    test(`authenticated v2 inventory workflow from ${origin}`, async ({page}) => {
      const fixture = JSON.parse(readFileSync(`${state.stateDir}/operations.json`, 'utf8')) as {device: string}
      setControl({operations: 'on'})
      clearRequests()
      await trackCspViolations(page)
      await page.addInitScript(() => {
        localStorage.setItem('locale', 'en')
        Object.defineProperty(window.Notification, 'permission', {configurable: true, get: () => 'denied'})
        Object.defineProperty(window.Notification, 'requestPermission', {configurable: true, value: async () => 'denied'})
      })
      const received: Array<Record<string, any>> = []
      const sent: Array<Record<string, any>> = []
      page.on('websocket', socket => {
        socket.on('framereceived', frame => {try {received.push(JSON.parse(String(frame.payload)))} catch {}})
        socket.on('framesent', frame => {
          try {
            const value = JSON.parse(String(frame.payload))
            // Never retain the fixture authentication token in test diagnostics.
            sent.push(value.type === 'auth' ? {type: value.type, protocol_version: value.protocol_version} : value)
          } catch {}
        })
      })
      await submitPasswordLogin(page, origin)
      await waitForDashboard(page, origin)
      await expect.poll(() => received.some(frame => frame.type === 'auth_ok' && frame.protocol_version === 2)).toBe(true)
      await page.waitForTimeout(2500)
      await page.goto(`${origin}/devices/${fixture.device}/apps`)
      const refreshPath = `/api/teacher/devices/${fixture.device}/ios/apps/refresh`
      const appsPath = `/api/teacher/devices/${fixture.device}/ios/apps`
      const operationPath = `/api/teacher/devices/${fixture.device}/operations`
      await expect.poll(() => requests().filter(r => r.method === 'POST' && r.path === refreshPath).length).toBe(1)
      expect(requests().find(r => r.method === 'POST' && r.path === refreshPath)?.idempotency).toBe(true)
      await expect.poll(() => sent.some(frame => frame.type === 'subscriptions_set' && frame.subscriptions.some((s: any) => s.topic === 'operation_updated' && s.scope.device === fixture.device))).toBe(true)
      // All nested raw device subscriptions must stay on this public target.
      const deviceSet = sent.filter(frame => frame.type === 'subscriptions_set').at(-1)?.subscriptions ?? []
      for (const descriptor of deviceSet) {
        if (['dns_log', 'browsing_activity', 'device_health', 'operation_updated'].includes(descriptor.topic)) expect(descriptor.scope).toEqual({device: fixture.device})
      }
      try {
        await expect.poll(() => requests().filter(r => r.method === 'GET' && r.path === appsPath).length).toBe(1)
      } catch (error) {
        console.log('Inventory read state:', {
          visible: await page.evaluate(() => !document.hidden),
          statuses: await page.getByRole('status').allTextContents(),
          appReads: requests().filter(r => r.path === appsPath).map(r => r.method),
        })
        throw error
      }
      const beforeCompletion = requests().filter(r => r.method === 'GET' && r.path === `/api/teacher/devices/${fixture.device}`).length
      // One compact fallback is observed while the OS result is pending.
      await expect.poll(() => requests().filter(r => r.method === 'GET' && r.path === operationPath).length, {timeout: 12_000}).toBeGreaterThanOrEqual(2)
      expect(requests().filter(r => r.method === 'GET' && r.path === `/api/teacher/devices/${fixture.device}`).length).toBe(beforeCompletion)
      setControl({operations: 'on', inventory: 'complete'})
      await expect.poll(() => received.some(frame => JSON.stringify(frame).includes('operation_updated'))).toBe(true)
      await expect.poll(() => requests().filter(r => r.method === 'GET' && r.path === appsPath).length).toBe(2)
      await expect(page.getByText('Cached Fixture App', {exact: true})).toHaveCount(0)
      await expectVerifiedInventory(page)
      // Repeated completion evidence must not submit another scan or download.
      await page.waitForTimeout(1200)
      expect(requests().filter(r => r.method === 'POST' && r.path === refreshPath)).toHaveLength(1)
      expect(requests().filter(r => r.method === 'GET' && r.path === appsPath)).toHaveLength(2)
      expect((await cspViolations(page)).filter(v => v.violatedDirective.startsWith('connect-src'))).toEqual([])
      await page.goto(`${origin}/account`)
      await expect(page).toHaveURL(`${origin}/account`)
      await expect.poll(() => sent.filter(frame => frame.type === 'subscriptions_set').at(-1)?.subscriptions?.some((s: any) => s.topic === 'dns_log')).toBe(false)
    })
  }
  for (const change of ['actor', 'impersonation', 'authentication-version'] as const) {
    test(`does not reuse unresolved acceptance after ${change} changes`, async ({page}) => {
      const fixture = JSON.parse(readFileSync(`${state.stateDir}/operations.json`, 'utf8')) as Record<string, string>
      setControl({operations: 'on'}); clearRequests()
      await page.addInitScript(() => {
        localStorage.setItem('locale', 'en')
        Object.defineProperty(window.Notification, 'permission', {configurable: true, get: () => 'denied'})
        Object.defineProperty(window.Notification, 'requestPermission', {configurable: true, value: async () => 'denied'})
      })
      await submitPasswordLogin(page, state.canonical); await waitForDashboard(page, state.canonical)
      await page.waitForTimeout(2500)
      if (change === 'impersonation') await page.evaluate(({token, teacher}) => {
        localStorage.setItem('token', token)
        localStorage.setItem('impersonate_id', teacher)
        localStorage.setItem('impersonate_user', JSON.stringify({id: teacher, role: 'teacher'}))
      }, {token: fixture.developerToken!, teacher: fixture.teacher!})
      let requestID = '', lookups = 0, posts = 0
      const refreshPath = `/api/teacher/devices/${fixture.device}/ios/apps/refresh`
      await page.route(`**${refreshPath}`, async route => {
        posts++; requestID ||= route.request().headers()['idempotency-key']!
        await route.fetch(); await route.abort('failed')
      })
      await page.route('**/api/teacher/operations/lookup?*', async route => {lookups++; await route.abort('failed')})
      await page.goto(`${state.canonical}/devices/${fixture.device}/apps`)
      await expect.poll(() => lookups).toBe(1)
      await expect.poll(() => page.evaluate(() => Object.keys(sessionStorage).filter(k => k.startsWith('vidi-operation:')).length)).toBe(1)
      await page.waitForTimeout(2500)
      const nextToken = change === 'actor' ? fixture.otherToken! : change === 'impersonation' ? fixture.developerToken! : fixture.staleToken!
      const headers: Record<string, string> = {Authorization: `Bearer ${nextToken}`}
      if (change === 'impersonation') headers['X-Impersonate'] = fixture.otherTeacher!
      // The browser hint cannot authorize lookup across either actor/context.
      const foreign = await page.request.get(`${state.canonical}/api/teacher/operations/lookup?client_request_id=${requestID}`, {headers})
      if (foreign.ok()) expect((await foreign.json()).data.confirmed).toBe(false)
      else expect([401, 403, 404]).toContain(foreign.status())
      await page.evaluate(({token, teacher}) => {
        localStorage.setItem('token', token)
        if (teacher) {
          localStorage.setItem('impersonate_id', teacher)
          localStorage.setItem('impersonate_user', JSON.stringify({id: teacher, role: 'teacher'}))
        }
      }, {token: nextToken, teacher: change === 'impersonation' ? fixture.otherTeacher! : null})
      await page.reload()
      if (change === 'authentication-version') await expect(page).toHaveURL(`${state.canonical}/login`)
      await expect.poll(() => page.evaluate(() => Object.keys(sessionStorage).filter(k => k.startsWith('vidi-operation:')).length)).toBe(0)
      await page.waitForTimeout(1200)
      expect(lookups).toBe(1); expect(posts).toBe(1)
    })
  }

})
