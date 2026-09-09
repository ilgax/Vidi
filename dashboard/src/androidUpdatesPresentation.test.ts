import {readFileSync} from 'node:fs'
import {fileURLToPath} from 'node:url'
import {describe, expect, it} from 'vitest'
import {navigationForRole} from './navigation'

const sourceRoot = fileURLToPath(new URL('.', import.meta.url))
const viewSource = readFileSync(`${sourceRoot}/views/AndroidUpdatesView.vue`, 'utf8')
const routerSource = readFileSync(`${sourceRoot}/router.ts`, 'utf8')

describe('Android Updates dashboard contract', () => {
  it('renders automatic latest metadata as read-only and edits only the minimum', () => {
    expect(viewSource).toContain("policy.latest_release")
    expect(viewSource).toContain("policy.latest_version_code")
    expect(viewSource).toContain("api.put('/teacher/android-update-policy', {minimum_version_code: nextMinimum})")
    expect(viewSource).not.toContain('v-model="policy.latest_version_code"')
    expect(viewSource).not.toContain('v-model="policy.latest_release"')
  })

  it('uses the existing confirmation modal when increasing the minimum', () => {
    expect(viewSource).toContain('useConfirm')
    expect(viewSource).toContain("nextMinimum > currentMinimum.value")
    expect(viewSource).toContain("android_updates.confirm.message")
  })

  it('exposes the control only on the dev navigation and route', () => {
    expect(navigationForRole('dev').some(item => item.path === '/android-updates')).toBe(true)
    expect(navigationForRole('teacher').some(item => item.path === '/android-updates')).toBe(false)
    expect(routerSource).toContain("path: '/android-updates'")
    expect(routerSource).toContain("requiresRole: 'dev'")
  })
})
