import {describe, it, expect} from 'vitest'
import {activitySummary, relayCopy, relayStateLabel, type RelayBucket} from '../iosRelay'
describe('Relay Network Activity', () => {
  it('does not substitute DNS for absent Relay evidence', () => {
    const summary = activitySummary([])
    expect(summary.destinations).toEqual([])
    expect(summary.series).toEqual([])
    expect(relayCopy('en').enabled).toBe('Enabled')
  })
  it('aggregates periodic traffic without inventing new connections', () => {
    const base: RelayBucket = {start: '2026-09-16T10:00:00Z', hostname: '', ip: '2001:db8::1', transport: 'udp', decision: 'allow', connections: 1, blocked: 0, uploaded: 100, downloaded: 200, flow_milliseconds: 60000}
    const summary = activitySummary([base, {...base, start: '2026-09-16T10:01:00Z', connections: 0}, {...base, hostname: 'blocked.example', connections: 1, blocked: 1, uploaded: 0, downloaded: 0}])
    expect(summary.totals).toEqual({uploaded: 200, downloaded: 400})
    expect(summary.destinations[0]).toMatchObject({name: '2001:db8::1', allowed: 1})
    expect(summary.destinations[1]).toMatchObject({blocked: 1, allowed: 0})
    expect(summary.series.filter(p => p.bytes > 0)).toHaveLength(1)
  })
  it('labels weaker and pending-auth states honestly in both locales', () => {
    expect(relayStateLabel('en', 'weaker')).toContain('user-disableable')
    expect(relayStateLabel('tr', 'issuing_identity_unavailable')).toContain('kullanılamıyor')
    expect(relayStateLabel('en', 'storage_key_unavailable')).toContain('storage unavailable')
  })
})
