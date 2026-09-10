import { describe, expect, it } from 'vitest'
import en from './i18n/locales/en.json'
import tr from './i18n/locales/tr.json'
import { isAttention, type Incident } from './incidents'

describe('device availability wording', () => {
  for (const [language, locale] of Object.entries({ en, tr })) {
    it(`${language} explains DNS monitoring with Android and iPad actions`, () => {
      const copy = locale.incidents.types.dns_missing
      expect(copy.title).toContain('DNS')
      expect(copy.description).toContain('DNS')
      expect(copy.action).toContain('Android')
      expect(copy.action).toContain('iPad')
      expect(copy.action).not.toMatch(/open Vidi|Vidi.*açın/i)
      expect(locale.incidents.types.mdm_unavailable.action).toContain('iPad')
      expect(locale.incidents.types.connectivity_unstable.action).not.toMatch(/Vidi/)
      expect(locale.incidents.events.correlation_changed).toBeTruthy()
    })
  }
})

describe('availability incidents in teacher Attention', () => {
  const child = {
    type: 'dns_missing', state: 'active', severity: 'warning',
    requires_attention: true, suppressed: false, root_id: null,
  } as Incident

  it('shows the offline parent and hides dependent absence symptoms', () => {
    expect(isAttention({ ...child, type: 'device_offline' })).toBe(true)
    expect(isAttention({ ...child, root_id: 'offline-parent' })).toBe(false)
    expect(isAttention({ ...child, suppressed: true })).toBe(false)
  })

  it('shows a returning child only after its new applicable grace period', () => {
    expect(isAttention({ ...child, severity: 'info', requires_attention: false })).toBe(false)
    expect(isAttention({ ...child, requires_attention: false })).toBe(false)
    expect(isAttention(child)).toBe(true)
  })
})
