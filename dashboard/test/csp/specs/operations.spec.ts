import {expect, test} from '@playwright/test'
import {readFileSync} from 'node:fs'
import {clearRequests, cspViolations, requests, setControl, state, submitPasswordLogin, trackCspViolations, waitForDashboard} from '../helpers'

test.describe('real Core operations behind the rendered production policy', () => {
  test.skip(!state.operations, 'run the existing harness with --operations')
  for (const origin of [state.canonical, state.panel]) {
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
      await page.goto(`${origin}/devices/${fixture.device}`)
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
      await expect.poll(() => requests().filter(r => r.method === 'GET' && r.path === appsPath).length).toBe(1)
      const beforeCompletion = requests().filter(r => r.method === 'GET' && r.path === `/api/teacher/devices/${fixture.device}`).length
      // One compact fallback is observed while the OS result is pending.
      await expect.poll(() => requests().filter(r => r.method === 'GET' && r.path === operationPath).length, {timeout: 12_000}).toBeGreaterThanOrEqual(2)
      expect(requests().filter(r => r.method === 'GET' && r.path === `/api/teacher/devices/${fixture.device}`).length).toBe(beforeCompletion)
      setControl({operations: 'on', inventory: 'complete'})
      await expect.poll(() => received.some(frame => JSON.stringify(frame).includes('operation_updated'))).toBe(true)
      await expect.poll(() => requests().filter(r => r.method === 'GET' && r.path === appsPath).length).toBe(2)
      await expect(page.getByText('Cached Fixture App', {exact: true})).toHaveCount(0)
      await expect(page.getByRole('status').filter({hasText: 'Result verified'}).first()).toBeVisible()
      // Repeated completion evidence must not submit another scan or download.
      await page.waitForTimeout(1200)
      expect(requests().filter(r => r.method === 'POST' && r.path === refreshPath)).toHaveLength(1)
      expect(requests().filter(r => r.method === 'GET' && r.path === appsPath)).toHaveLength(2)
      expect((await cspViolations(page)).filter(v => v.violatedDirective.startsWith('connect-src'))).toEqual([])
      await page.goto(`${origin}/settings`)
      await expect.poll(() => sent.filter(frame => frame.type === 'subscriptions_set').at(-1)?.subscriptions?.some((s: any) => s.topic === 'dns_log')).toBe(false)
    })
  }
})
