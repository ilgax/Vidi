import {describe, expect, it} from 'vitest'
import {changedSettings, groupSettings, settingsError, type ServerSetting} from './serverSettings'

const setting = (key: string, kind: ServerSetting['kind'], value: ServerSetting['value'], group = 'dns'): ServerSetting => ({
  key, group, kind, value, services: ['dns'], live: true, source: 'env', env_value: value, default: value,
})

describe('server settings', () => {
  const settings = [
    setting('DNS_RATE_LIMIT_RATE', 'decimal', 50),
    setting('IOS_DNS_V2_ENABLED', 'boolean', false),
    setting('MEDIA_CATEGORY_MODEL', 'text', '', 'media'),
  ]

  it('sends only edited values, typed for the API', () => {
    expect(changedSettings(settings, {DNS_RATE_LIMIT_RATE: '50', IOS_DNS_V2_ENABLED: false, MEDIA_CATEGORY_MODEL: ''})).toEqual({})
    expect(changedSettings(settings, {DNS_RATE_LIMIT_RATE: ' 75 ', IOS_DNS_V2_ENABLED: true, MEDIA_CATEGORY_MODEL: 'gemini-3.5-flash-lite'})).toEqual({
      DNS_RATE_LIMIT_RATE: 75, IOS_DNS_V2_ENABLED: true, MEDIA_CATEGORY_MODEL: 'gemini-3.5-flash-lite',
    })
  })

  it('never turns bad numeric input into a reset', () => {
    expect(changedSettings(settings, {DNS_RATE_LIMIT_RATE: ''})).toEqual({DNS_RATE_LIMIT_RATE: ''})
    expect(changedSettings(settings, {DNS_RATE_LIMIT_RATE: 'fast'})).toEqual({DNS_RATE_LIMIT_RATE: 'fast'})
  })

  it('groups settings in API order', () => {
    expect(groupSettings(settings).map(([group, items]) => [group, items.length])).toEqual([['dns', 2], ['media', 1]])
  })

  it('names the field behind each validation error', () => {
    const cause = {response: {data: {detail: {errors: {DNS_RATE_LIMIT_RATE: 'must be between 0.1 and 1000'}}}}}
    expect(settingsError(cause, 'failed', 'en')).toBe('DNS requests per second per device: must be between 0.1 and 1000')
    expect(settingsError(new Error('x'), 'failed', 'en')).toBe('failed')
  })
})
