import {readFileSync} from 'node:fs'
import {describe, expect, it} from 'vitest'
import {formatDeviceDate, formatDeviceTime} from './deviceDetailFormatting'
import {shouldAutoRequestScreenTime} from './screenTimeRefresh'

const deviceSource = readFileSync(new URL('./views/InternalDeviceDetailView.vue', import.meta.url), 'utf8')
const englishLocale = readFileSync(new URL('./i18n/locales/en.json', import.meta.url), 'utf8')
const turkishLocale = readFileSync(new URL('./i18n/locales/tr.json', import.meta.url), 'utf8')

describe('retained internal device inspection contract', () => {
  it('uses date-only enrollment and minute-only device timestamps', () => {
    expect(deviceSource).toContain('formatDeviceDate(device.enrolled_at, locale)')
    expect(deviceSource).toContain('fmtRelative(lastCheckinTimestamp(device))')
    expect(deviceSource).toContain('fmtRelative(device.protection_health_reported_at)')
    expect(deviceSource).toContain('formatDeviceLogTime(l.queried_at)')
    expect(deviceSource).not.toContain('{{ device.platform }} Device · {{ deviceTitle }}')
    expect(formatDeviceDate('2026-08-13T15:31:42Z')).not.toContain(':')
    expect(formatDeviceTime('2026-08-13T15:31:42Z')).toMatch(/^\d{1,2}:\d{2}$/)
  })

  it('keeps stale Screen Time visible while requesting a background refresh', () => {
    expect(deviceSource).toContain('v-if="screenTime?.snapshot"')
    expect(deviceSource).toContain('screenTimeRefreshing')
    expect(deviceSource).toContain('void maybeAutoRefreshScreenTime()')
    expect(shouldAutoRequestScreenTime('2026-08-22T14:00:00Z', false, false, Date.parse('2026-08-22T15:00:00Z'))).toBe(true)
  })

  it('automatically requests a missing snapshot and guards page-visit duplicates', () => {
    expect(deviceSource).toContain('shouldAutoRequestScreenTime(')
    expect(deviceSource).toContain('snapshotServerObservedAt')
    expect(deviceSource).toContain('completed_at')
    expect(deviceSource).toContain('screenTimeAutoRefreshAttempted.value = true')
    expect(shouldAutoRequestScreenTime(null, false, true, Date.now())).toBe(false)
  })

  it('retains cached Screen Time after request failure and exposes retry', () => {
    expect(deviceSource).toContain('screenTimeRequestFailed.value = true')
    expect(deviceSource).toContain("$t('device_detail.screen_time.retry')")
    expect(deviceSource).not.toContain('screenTime.value = null')
    expect(deviceSource).toContain('if (requestingScreenTime.value || screenTime.value?.pending_request) return')
  })


  it('uses one shared relative clock and preserves expandable DNS data', () => {
    expect(deviceSource).toContain('relativeClock = setInterval')
    expect(deviceSource).toContain('clearInterval(relativeClock)')
    expect(deviceSource).toContain('dnsDomainsExpanded')
    expect(deviceSource).toContain('visibleOverviewItems(')
    expect(deviceSource).toContain("$t('device_detail.stats.view_all_domains')")
    expect(deviceSource).toContain('dnsLogs.value = [...dnsLogs.value, ...items]')
    expect(deviceSource).toContain('@click="dnsLogsExpanded = false"')
  })

  it('removes obsolete collection-only copy from both locales and the page', () => {
    for (const source of [deviceSource, englishLocale, turkishLocale]) {
      expect(source).not.toContain('Chrome Secure DNS is not observable')
      expect(source).not.toContain('Collected only when you request it')
      expect(source).not.toContain('Nothing is collected until you request one')
      expect(source).not.toContain('Yönetilmeyen cihazda Chrome Güvenli DNS')
      expect(source).not.toContain('Yalnızca siz istediğinizde toplanır')
      expect(source).not.toContain('Siz istemeden hiçbir şey toplanmaz')
    }
  })

  it('represents every existing Protection Health check in the exception-first groups', () => {
    expect(deviceSource).toContain('v-for="check in protectionIssues"')
    expect(deviceSource).toContain('v-for="check in healthyProtectionChecks"')
    for (const key of [
      'vpn',
      'device_admin',
      'notifications',
      'android_profile_count',
      'notification_access',
      'full_screen_intent',
      'private_dns',
      'usage_access',
      'overlay_permission',
    ]) {
      expect(deviceSource).toContain(`key: '${key}'`)
    }
    expect(deviceSource).toContain('android_profile_warning')
  })

  it('offers lock-image upload only for Android devices', () => {
    const remote = readFileSync(new URL('./components/DeviceRemoteManagement.vue', import.meta.url), 'utf8')
    for (const source of [deviceSource, remote]) {
      const field = source.split('v-model="lockImageUrl"')[0].split('\n').slice(-3).join('\n')
      expect(field).toContain(`<div v-if="device.platform === 'android'" class="relative flex items-center">`)
    }
  })
  it('keeps lock-image upload state separate from lock-command state', () => {
    const uploadHandler = deviceSource
      .split('async function handleFileUpload')[1]
      .split('function triggerFileUpload')[0]

    expect(deviceSource).toContain('accept="image/png,image/jpeg,image/gif,image/webp"')
    expect(deviceSource).toContain('const uploadingLockImage = ref(false)')
    expect(deviceSource).toContain(':disabled="uploadingLockImage"')
    expect(uploadHandler).toContain("input.value = ''")
    expect(uploadHandler).toContain('uploadingLockImage.value = true')
    expect(uploadHandler).toContain('uploadingLockImage.value = false')
    expect(uploadHandler).not.toContain('locking.value')
    expect(uploadHandler).toContain("formData.append('file', file)")
    expect(uploadHandler).toContain("toast.add(t('device_detail.script.err_upload'))")
    expect(uploadHandler).toContain('lockImageUrl.value = data.data')
    expect(uploadHandler).toContain("toast.add(t('device_detail.script.upload_success'), 'success')")
    expect(uploadHandler).not.toContain("'Content-Type': 'multipart/form-data'")
  })
})
