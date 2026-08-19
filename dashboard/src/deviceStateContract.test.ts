import {readFileSync} from 'node:fs'
import {describe, expect, it} from 'vitest'

const studentSource = readFileSync(new URL('./views/StudentDetailView.vue', import.meta.url), 'utf8')
const deviceSource = readFileSync(new URL('./views/DeviceDetailView.vue', import.meta.url), 'utf8')
const homeSource = readFileSync(new URL('./views/HomeView.vue', import.meta.url), 'utf8')
const appSource = readFileSync(new URL('./App.vue', import.meta.url), 'utf8')

describe('independent device-state dashboard contract', () => {
  it('renders management, DNS, risk, and enrollment dimensions without a legacy badge', () => {
    for (const source of [studentSource, deviceSource]) {
      expect(source).toContain('management_status')
      expect(source).toContain('dns_status')
      expect(source).toContain('vpn_suspected')
      expect(source).toContain('enrollment_status')
      expect(source).not.toContain('d.status')
      expect(source).not.toContain('device.status')
      expect(source).not.toContain('device_status')
    }
    expect(homeSource).toContain('enrollment_status')
    expect(homeSource).toContain('dns_status')
  })

  it('uses document scrolling while keeping the sidebar viewport-sticky on desktop', () => {
    expect(appSource).toContain('flex min-h-screen')
    expect(appSource).toContain('lg:sticky lg:top-0')
    expect(appSource).toContain('lg:h-screen')
    expect(appSource).toContain('<main class="min-w-0 flex-1">')
    expect(appSource).not.toContain('<main class="flex-1 overflow-y-auto">')
  })

  it('renders a missing app-recognition verdict as localized Unknown', () => {
    expect(deviceSource).toContain("function appRecognitionLabel(verdict?: string | null): string")
    expect(deviceSource).toContain("if (!verdict) return t('device_detail.integrity.app_recognition.UNKNOWN')")
    expect(deviceSource).not.toContain("device_detail.integrity.app_recognition.')")
  })

  it('renders notification blocking as a protection capability', () => {
    expect(deviceSource).toContain("notification_access?: 'allowed' | 'denied' | 'unknown'")
    expect(deviceSource).toContain(
      "health.notification_access === undefined || health.notification_access === 'allowed'",
    )
    expect(deviceSource).toContain("health.notification_access === 'denied'")
    expect(deviceSource).toContain("health.notification_access ?")
    expect(deviceSource).toContain("device_detail.protection.notification_access_required")
    expect(deviceSource).toContain("device_detail.protection.checks.notification_access")
    expect(deviceSource).toContain("device_detail.protection.not_reported")
  })
})
