import { describe, expect, it } from 'vitest'
import { deviceDisplayName } from './deviceDisplay'

describe('deviceDisplayName', () => {
  it('combines a device name and marketing model', () => {
    expect(deviceDisplayName({ name: 'Mert iPad', model: 'iPad (8th generation)', udid: 'technical-id' })).toBe('Mert iPad · iPad (8th generation)')
  })

  it('falls back through name, model, and technical identifiers', () => {
    expect(deviceDisplayName({ name: 'Only name', model: null, udid: 'udid' })).toBe('Only name')
    expect(deviceDisplayName({ name: null, model: 'iPhone 12', udid: 'udid' })).toBe('iPhone 12')
    expect(deviceDisplayName({ name: null, model: null, udid: 'udid' })).toBe('udid')
  })

  it('does not duplicate identical name and model values', () => {
    expect(deviceDisplayName({ name: 'iPad', model: 'iPad' })).toBe('iPad')
  })
})
