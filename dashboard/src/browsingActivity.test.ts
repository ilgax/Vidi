import {readFileSync} from 'node:fs'
import {describe, expect, it} from 'vitest'
import {
  browserKeyForPackage,
  browsingActivityBelongsToScope,
  browsingActivityRequestParams,
  mergeBrowsingActivities,
  normalizeBrowsingActivityPage,
  sortBrowsingActivities,
  upsertBrowsingActivity,
  type BrowsingActivity,
} from './browsingActivity'
import {isBrowsingVisibilityLimited} from './browsingVisibility'
import en from './i18n/locales/en.json'
import tr from './i18n/locales/tr.json'

const panelSource = readFileSync(new URL('./components/BrowsingActivityPanel.vue', import.meta.url), 'utf8')
const deviceSource = readFileSync(new URL('./views/DeviceDetailView.vue', import.meta.url), 'utf8')
const studentSource = readFileSync(new URL('./views/StudentDetailView.vue', import.meta.url), 'utf8')

function activity(
  id: number,
  deviceId = 'device-1',
  lastObservedAt: string | undefined = '2026-09-01T06:00:01Z',
  startedAt = '2026-09-01T06:00:00Z',
): BrowsingActivity {
  return {
    id,
    device_id: deviceId,
    site: id === 1 ? 'reddit.com' : 'wikipedia.org',
    classification: 'browsing',
    confidence: 94,
    foreground_package: 'com.android.chrome',
    started_at: startedAt,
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
      items: [
        activity(101, 'device-1', undefined, '2026-09-01T06:00:00Z'),
        {...activity(1), classification: 'unknown'},
        activity(100, 'device-1', undefined, '2026-09-01T06:00:05Z'),
      ],
      next_cursor: 'eyJpZCI6MTAwLCJzdGFydGVkX2F0IjoiMjAyNi0wOS0wMVQwNjowMDowNSswMDowMCJ9',
    })

    expect(page.items.map((item) => item.id)).toEqual([100, 101])
    expect(page.next_cursor).toBe('eyJpZCI6MTAwLCJzdGFydGVkX2F0IjoiMjAyNi0wOS0wMVQwNjowMDowNSswMDowMCJ9')
  })

  it('sorts by started_at descending, then ID descending for ties', () => {
    expect(sortBrowsingActivities([
      activity(101, 'device-1', undefined, '2026-09-01T06:00:00Z'),
      activity(100, 'device-1', undefined, '2026-09-01T06:00:05Z'),
      activity(99, 'device-1', undefined, '2026-09-01T06:00:05Z'),
    ]).map((item) => item.id)).toEqual([100, 99, 101])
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
    const cursor = 'opaque-started-at-and-id-cursor'
    expect(browsingActivityRequestParams({deviceId: 'device-1', before: cursor})).toEqual({
      limit: 20,
      device_id: 'device-1',
      before: cursor,
    })
    expect(browsingActivityRequestParams({studentId: 'student-1'})).toEqual({
      limit: 20,
      student_id: 'student-1',
    })
  })

  it('merges refreshed pages without losing loaded rows or newest-first order', () => {
    const current = [
      activity(4, 'device-1', undefined, '2026-09-01T06:00:04Z'),
      activity(2, 'device-1', undefined, '2026-09-01T06:00:02Z'),
    ]
    const refreshed = [
      activity(5, 'device-1', undefined, '2026-09-01T06:00:05Z'),
      activity(4, 'device-1', '2026-09-01T06:04:00Z', '2026-09-01T06:00:04Z'),
    ]

    expect(mergeBrowsingActivities(current, refreshed).map((item) => item.id)).toEqual([5, 4, 2])
    expect(mergeBrowsingActivities(current, refreshed)[1]?.last_observed_at).toContain('06:04')
  })

  it('keeps an updated visit in place when only last_observed_at changes', () => {
    const current = [
      activity(100, 'device-1', undefined, '2026-09-01T06:00:05Z'),
      activity(101, 'device-1', undefined, '2026-09-01T06:00:00Z'),
    ]
    const updated = {...current[1]!, last_observed_at: '2026-09-01T07:00:00Z', confidence: 99}

    expect(upsertBrowsingActivity(current, updated).map((item) => item.id)).toEqual([100, 101])
  })

  it('places delayed older and genuinely newer WebSocket visits chronologically', () => {
    const current = [activity(100, 'device-1', undefined, '2026-09-01T06:00:05Z')]
    const delayed = activity(101, 'device-1', undefined, '2026-09-01T06:00:00Z')
    const newer = activity(102, 'device-1', undefined, '2026-09-01T06:00:10Z')

    expect(upsertBrowsingActivity(current, delayed).map((item) => item.id)).toEqual([100, 101])
    expect(upsertBrowsingActivity(current, newer).map((item) => item.id)).toEqual([102, 100])
  })

  it('rejects malformed timestamps instead of allowing them into the feed', () => {
    expect(normalizeBrowsingActivityPage({items: [{...activity(1), started_at: 'not-a-date'}]}).items).toEqual([])
  })

  it('uses singular English relative-time labels and compact Turkish wording', () => {
    expect(en.web_activity.minute_ago).toBe('1 minute ago')
    expect(en.web_activity.hour_ago).toBe('1 hour ago')
    expect(en.web_activity.day_ago).toBe('1 day ago')
    expect(en.web_activity.minutes_ago).not.toContain('1 minute')
    expect(tr.web_activity.visited).toBe('{time} · {browser}')
    expect(tr.web_activity.browser.chrome).toBe('Chrome')
    expect(panelSource).toContain('minutes === 1')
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
    expect(panelSource).toContain('formatRelative(activity.started_at)')
    expect(panelSource).toContain('formatAbsolute(activity.started_at)')
    expect(normalRow).not.toContain('activity.last_observed_at')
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
    expect(panelSource).toContain('relativeClock = setInterval')
    expect(panelSource).toContain('relativeNow.value = Date.now()')
    expect(panelSource).toContain('clearInterval(relativeClock)')
    const clockStart = panelSource.indexOf('relativeClock = setInterval')
    const clockEnd = panelSource.indexOf('onMounted', clockStart)
    expect(panelSource.slice(clockStart, clockEnd)).not.toContain('api.get')
  })
})

describe('browsing visibility health contract', () => {
  const healthy = {
    usage_access: 'allowed' as const,
    vpn: 'active' as const,
    private_dns: 'off' as const,
    dns_protection: 'monitored' as const,
  }

  it('treats degraded DNS protection as incomplete browsing visibility', () => {
    expect(isBrowsingVisibilityLimited({...healthy, dns_protection: 'degraded'})).toBe(true)
  })

  it('does not warn for monitored DNS protection by itself', () => {
    expect(isBrowsingVisibilityLimited(healthy)).toBe(false)
  })

  it('keeps the directly relevant usage, VPN, and Private DNS warnings', () => {
    expect(isBrowsingVisibilityLimited({...healthy, usage_access: 'denied'})).toBe(true)
    expect(isBrowsingVisibilityLimited({...healthy, vpn: 'inactive'})).toBe(true)
    expect(isBrowsingVisibilityLimited({...healthy, private_dns: 'hostname'})).toBe(true)
  })

  it('does not treat unrelated protection checks as browsing visibility failures', () => {
    expect(isBrowsingVisibilityLimited(healthy)).toBe(false)
  })
})
