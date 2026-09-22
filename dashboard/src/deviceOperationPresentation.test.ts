import {expect, it} from 'vitest'
import {operationPresentationKey} from './deviceOperationPresentation'
import type {DeviceOperation} from './composables/useDeviceOperations'

const cases: [DeviceOperation['kind'], string, string, string, string][] = [
  ['lock', 'responded_without_verification', 'desired_state_cleared', 'server_state', 'results.lock_cleared'],
  ['lock', 'responded_without_verification', 'command_acknowledged', 'os_acknowledgement', 'results.lock_acknowledged'],
  ['lock', 'responded_without_verification', 'desired_revision_applied', 'device_report', 'results.lock_reported'],
  ['dns_retry', 'responded_without_verification', 'still_degraded', 'device_report', 'results.dns_degraded'],
  ['ios_profile_repair', 'verifying', '', 'os_acknowledgement', 'results.profile_pending'],
  ['ios_profile_repair', 'verified', 'profile_observed', 'os_acknowledgement', 'results.unconfirmed'],
  ['ios_profile_repair', 'verified', 'profile_observed', 'observed_profile', 'states.verified'],
  ['ios_inventory', 'verified', 'snapshot_committed', 'committed_snapshot', 'states.verified'],
  ['lock', 'verified', 'desired_revision_applied', 'device_report', 'results.unconfirmed'],
  ['lock', 'responded_without_verification', 'unknown', 'server_state', 'results.unconfirmed'],
  ['lock', 'verified', 'unknown', 'future_evidence', 'results.unconfirmed'],
  ['dns_retry', 'verified', 'still_degraded', 'device_report', 'results.unconfirmed'],
  ['vpn_recovery', 'rejected', 'consent_required', 'device_report', 'results.consent_required'],
  ['ios_status', 'waiting_for_device', 'device_busy', 'device_receipt', 'results.device_busy'],
]
it.each(cases)('maps %s / %s / %s / %s to supported evidence copy', (kind, state, result_code, evidence, suffix) => {
  expect(operationPresentationKey({kind, state, result_code, evidence})).toBe(`device_operations.${suffix}`)
})
it.each(['accepted', 'queued', 'failed', 'rejected', 'expired', 'superseded'])('preserves ordinary %s status', state => {
  expect(operationPresentationKey({kind: 'ios_inventory', state, evidence: 'none'})).toBe(`device_operations.states.${state}`)
})
