import { describe, expect, it } from 'vitest'
import { preferencePayload, type PreferenceDraft } from './incidentPreferences'
const defaults: PreferenceDraft = {
  visible: true,
  warning_attention: true,
  grace_seconds: 300,
  attention_seconds: 900,
  repeat_threshold: 4,
}
describe('preference round trips', () => {
  it('keeps unset Attention and timing unset when visibility changes', () => {
    expect(
      preferencePayload(
        { ...defaults, visible: false },
        { visible: true },
        defaults,
      ),
    ).toEqual({ visible: false })
  })
  it('preserves explicit false and custom delay across unrelated edits', () => {
    const saved = {
      visible: true,
      warning_attention: false,
      attention_seconds: 1200,
    }
    const payload = preferencePayload(
      { ...defaults, ...saved, repeat_threshold: 6 },
      saved,
      defaults,
    )
    expect(payload).toEqual({ ...saved, repeat_threshold: 6 })
    expect(
      preferencePayload({ ...defaults, ...payload }, payload, defaults),
    ).toEqual(payload)
  })
  it('serializes only intentionally changed defaults', () => {
    expect(
      preferencePayload(
        { ...defaults, warning_attention: false },
        { visible: true },
        defaults,
      ),
    ).toEqual({ visible: true, warning_attention: false })
  })
})
