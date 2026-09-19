import {describe, expect, it} from 'vitest'
import {canRequestDnsRetry, dnsRetryAvailable, dnsRetryRequestState, type DnsRetryRequest} from './dnsRetry'

const now = Date.parse('2026-09-19T10:00:00Z')
const request: DnsRetryRequest = {id: 'request', requested_by: 'teacher', status: 'requested', requested_at: new Date(now).toISOString(), expires_at: new Date(now + 300_000).toISOString(), received_at: null, completed_at: null}

describe('DNS retry presentation', () => {
  it('acceptance shows requested then waiting, never success', () => {
    expect(dnsRetryRequestState(request, now)).toBe('requested')
    expect(dnsRetryRequestState(request, now + 9_999)).toBe('requested')
    expect(dnsRetryRequestState(request, now + 10_000)).toBe('waiting_for_device')
    expect(dnsRetryRequestState({...request, status: 'received'}, now + 10_000)).toBe('received')
    expect(dnsRetryRequestState(request, now + 300_000)).toBe('expired')
  })

  it('shows device progress and terminal results', () => {
    expect(dnsRetryRequestState({...request, status: 'checking'}, now)).toBe('checking')
    expect(dnsRetryRequestState({...request, status: 'recovered', completed_at: request.requested_at}, now + 400_000)).toBe('recovered')
    expect(dnsRetryRequestState({...request, status: 'still_degraded', completed_at: request.requested_at}, now + 400_000)).toBe('still_degraded')
    expect(dnsRetryRequestState({...request, status: 'check_failed', completed_at: request.requested_at}, now + 400_000)).toBe('check_failed')
  })

  it('enforces one pending request and the 60-second cooldown', () => {
    expect(canRequestDnsRetry(undefined, now)).toBe(true)
    expect(canRequestDnsRetry(request, now + 60_000)).toBe(false)
    expect(canRequestDnsRetry({...request, completed_at: request.requested_at}, now + 59_999)).toBe(false)
    expect(canRequestDnsRetry({...request, completed_at: request.requested_at}, now + 60_000)).toBe(true)
    expect(canRequestDnsRetry(request, now + 300_000)).toBe(true)
  })

  it('offers the action only for degraded Android DNS', () => {
    expect(dnsRetryAvailable('android', 'degraded', 'degraded')).toBe(true)
    expect(dnsRetryAvailable('android', 'active', 'degraded')).toBe(true)
    expect(dnsRetryAvailable('android', 'active', 'monitored')).toBe(false)
    expect(dnsRetryAvailable('ios', 'degraded', 'degraded')).toBe(false)
    expect(dnsRetryAvailable('android', 'silent', undefined)).toBe(false)
  })
})
