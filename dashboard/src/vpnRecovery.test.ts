import {describe, expect, it} from 'vitest'
import {alwaysOnState, canRequestVpnRestart, vpnHealthState, vpnRequestState, VpnRequestReadGuard, type VpnRecoveryHealth, type VpnRecoveryRequest} from './vpnRecovery'

const now = Date.parse('2026-09-09T10:00:00Z')
const health = {capability_version: 2, always_on_state: 'disabled', service_present: true, tunnel_active: true, monitoring_expected: true} as VpnRecoveryHealth
const request: VpnRecoveryRequest = {id: 'request', requested_by: 'teacher', status: 'requested', requested_at: new Date(now).toISOString(), expires_at: new Date(now + 300_000).toISOString(), received_at: null, completed_at: null}

describe('VPN resilience presentation', () => {
  it('does not turn unavailable or stale Always-on into disabled', () => {
    expect(alwaysOnState(health, new Date(now).toISOString(), now)).toBe('disabled')
    expect(alwaysOnState(health, new Date(now - 300_001).toISOString(), now)).toBe('not_currently_verified')
    expect(alwaysOnState({...health, service_present: false}, new Date(now).toISOString(), now)).toBe('not_currently_verified')
    expect(alwaysOnState({...health, always_on_state: 'unsupported'}, null, now)).toBe('unsupported')
  })
  it('push/request acceptance shows waiting and never success', () => {
    expect(vpnRequestState(request, now)).toBe('requested')
    expect(vpnRequestState(request, now + 9_999)).toBe('requested')
    expect(vpnRequestState(request, now + 10_000)).toBe('waiting_for_device')
    expect(vpnRequestState({...request, status: 'received'}, now + 10_000)).toBe('received')
    expect(vpnRequestState(request, now + 300_000)).toBe('expired')
    expect(vpnRequestState({...request, status: 'already_running', completed_at: request.requested_at}, now)).toBe('already_running')
  })
  it('rejects a history response started before a newly submitted request', () => {
    const guard = new VpnRequestReadGuard()
    const initialRead = guard.beginRead()
    guard.requestSubmitted()
    expect(guard.isCurrent(initialRead)).toBe(false)
    const nextPoll = guard.beginRead()
    expect(guard.isCurrent(nextPoll)).toBe(true)
  })
  it('enforces pending and cooldown and permits retry after expiry', () => {
    expect(canRequestVpnRestart(request, now + 60_000)).toBe(false)
    expect(canRequestVpnRestart({...request, completed_at: request.requested_at}, now + 59_999)).toBe(false)
    expect(canRequestVpnRestart({...request, completed_at: request.requested_at}, now + 60_000)).toBe(true)
    expect(canRequestVpnRestart(request, now + 300_000)).toBe(true)
  })
  it('distinguishes old builds, action required and repeated interruptions', () => {
    expect(vpnHealthState(null, null, now)).toBe('upgrade_required')
    expect(vpnHealthState({...health, repeated_interruptions: true}, new Date(now).toISOString(), now)).toBe('repeated_interruptions')
    expect(vpnHealthState({...health, repeated_interruptions: true, possible_vpn_conflict: true}, new Date(now).toISOString(), now)).toBe('possible_vpn_conflict')
    expect(vpnHealthState({...health, tunnel_active: false, consent: 'required'}, new Date(now).toISOString(), now)).toBe('consent_required')
  })
})
