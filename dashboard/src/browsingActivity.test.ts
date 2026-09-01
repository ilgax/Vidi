import {readFileSync} from 'node:fs'
import {describe, expect, it} from 'vitest'
import {
  browserKeyForPackage,
  browsingActivityBelongsToScope,
  browsingActivityRequestParams,
  mergeBrowsingActivities,
  normalizeBrowsingActivityPage,
  upsertBrowsingActivity,
  type BrowsingActivity,
} from './browsingActivity'

const panelSource = readFileSync(new URL('./components/BrowsingActivityPanel.vue', import.meta.url), 'utf8')
const deviceSource = readFileSync(new URL('./views/DeviceDetailView.vue', import.meta.url), 'utf8')
const studentSource = readFileSync(new URL('./views/StudentDetailView.vue', import.meta.url), 'utf8')

function activity(id: number, deviceId = 'device-1', lastObservedAt = `2026-09-01T06:00:0${id}Z`): BrowsingActivity {
  return {
    id,
    device_id: deviceId,
    site: id === 1 ? 'reddit.com' : 'wikipedia.org',
    classification: 'browsing',
    confidence: 94,
    foreground_package: 'com.android.chrome',
    started_at: '2026-09-01T06:00:00Z',
    last_observed_at: lastObservedAt,
    dns_query_count: 7,
  }
}

describe('browsing activity presentation and delivery contract', () => {
  it('maps every classifier-recognized browser package to a friendly label key', () => {
    expect(browserKeyForPackage('com.android.chrome')).toBe('chrome')
    expect(browserKeyForPackage('com.chrome.beta')).toBe('chrome')
    expect(browserKeyForPackage('org.mozilla.firefox')).toBe('firefox')
    expect(browserKeyForPackage('org.mozilla.firefox_beta')).toBe('firefox')
    expect(browserKeyForPackage('com.microsoft.emmx')).toBe('edge')
    expect(browserKeyForPackage('com.brave.browser')).toBe('brave')
    expect(browserKeyForPackage('com.sec.android.app.sbrowser')).toBe('samsung_internet')
  })

  it('falls back to a generic Browser label for unknown packages', () => {
    expect(browserKeyForPackage('com.future.browser')).toBe('generic')
    expect(browserKeyForPackage(undefined)).toBe('generic')
  })

  it('normalizes REST pages and drops malformed activity rows', () => {
    const page = normalizeBrowsingActivityPage({
      items: [activity(2), {...activity(1), classification: 'unknown'}, activity(3)],
      next_cursor: 1,
    })

    expect(page.items.map((item) => item.id)).toEqual([3, 2])
    expect(page.next_cursor).toBe(1)
  })

  it('upserts a repeated WebSocket ID exactly once and updates the row', () => {
    const first = activity(12)
    const updated = {...first, confidence: 98, dns_query_count: 9, last_observed_at: '2026-09-01T06:02:00Z'}

    const once = upsertBrowsingActivity([], first)
    const twice = upsertBrowsingActivity(once, updated)

    expect(twice).toHaveLength(1)
    expect(twice[0]).toMatchObject({id: 12, confidence: 98, dns_query_count: 9})
    expect(twice[0]?.last_observed_at).toBe(updated.last_observed_at)
  })

  it('rejects another device in device mode and an outside device in student mode', () => {
    const current = activity(1, 'device-1')

    expect(browsingActivityBelongsToScope(current, {deviceId: 'device-1'})).toBe(true)
    expect(browsingActivityBelongsToScope(current, {deviceId: 'device-2'})).toBe(false)
    expect(browsingActivityBelongsToScope(current, {deviceIds: ['device-1', 'device-3']})).toBe(true)
    expect(browsingActivityBelongsToScope(current, {deviceIds: ['device-2']})).toBe(false)
  })

  it('uses the server cursor for page requests', () => {
    expect(browsingActivityRequestParams({deviceId: 'device-1', before: 88})).toEqual({
      limit: 20,
      device_id: 'device-1',
      before: 88,
    })
    expect(browsingActivityRequestParams({studentId: 'student-1'})).toEqual({
      limit: 20,
      student_id: 'student-1',
    })
  })

  it('merges refreshed pages without losing loaded rows or newest-first order', () => {
    const current = [activity(4), activity(2)]
    const refreshed = [activity(5), activity(4, 'device-1', '2026-09-01T06:04:00Z')]

    expect(mergeBrowsingActivities(current, refreshed).map((item) => item.id)).toEqual([5, 4, 2])
    expect(mergeBrowsingActivities(current, refreshed)[1]?.last_observed_at).toContain('06:04')
  })

  it('keeps loading, API failure, and successful empty states distinct', () => {
    expect(panelSource).toContain("v-if=\"loading\"")
    expect(panelSource).toContain("v-if=\"loadError\"")
    expect(panelSource).toContain("v-else-if=\"!loadError\"")
    expect(panelSource).toContain("web_activity.empty")
    expect(panelSource).toContain("web_activity.error")
  })

  it('keeps diagnostics dev-only and the normal row free of classifier internals', () => {
    const normalRow = panelSource.split('<details')[0] ?? ''
    expect(normalRow).not.toContain('activity.confidence')
    expect(normalRow).not.toContain('activity.foreground_package')
    expect(normalRow).not.toContain('activity.dns_query_count')
    expect(panelSource).toContain('<details v-if="isDev"')
    expect(panelSource).toContain('web_activity.diagnostics.confidence')
    expect(panelSource).toContain('web_activity.diagnostics.package')
  })

  it('does not introduce browsing duration from DNS cluster timestamps', () => {
    expect(readFileSync(new URL('./browsingActivity.ts', import.meta.url), 'utf8')).not.toMatch(/duration|last_observed_at\s*-\s*started_at/i)
    expect(panelSource).not.toMatch(/duration|last_observed_at\s*-\s*started_at/i)
  })

  it('renders the panel only for Android devices and Android-backed students', () => {
    expect(deviceSource).toContain('<BrowsingActivityPanel')
    expect(deviceSource).toContain('v-if="device.platform === \'android\'"')
    expect(deviceSource.indexOf('<BrowsingActivityPanel')).toBeLessThan(deviceSource.indexOf("device_detail.logs.title"))
    expect(studentSource).toContain('v-if="androidDeviceIds.length"')
    expect(studentSource).toContain(':student-id="id"')
    expect(studentSource).toContain(':device-ids="androidDeviceIds"')
    expect(studentSource).toContain("device.platform === 'android'")
  })

  it('subscribes to the shared socket and repairs one gap after reconnect', () => {
    expect(panelSource).toContain("wsStore.on('browsing_activity', handleWsBrowsingActivity)")
    expect(panelSource).toContain("wsStore.off('browsing_activity', handleWsBrowsingActivity)")
    expect(panelSource).toContain("status === 'connected' && previousStatus !== 'connected'")
    expect(panelSource).toContain('void refreshNewest()')
    expect(panelSource).not.toContain('setInterval')
  })
})
