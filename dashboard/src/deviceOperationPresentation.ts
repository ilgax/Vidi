import type {DeviceOperation} from './composables/useDeviceOperations'

/** Presentation is evidence-specific; it never projects current protection health. */
export function operationPresentationKey(operation: Pick<DeviceOperation, 'kind' | 'state' | 'result_code' | 'evidence'>): string {
  const {kind, state, result_code: code, evidence} = operation
  const copy = (key: string) => `device_operations.results.${key}`
  const neutral = copy('unconfirmed')
  if (!['none', 'server_state', 'device_receipt', 'device_report', 'os_acknowledgement', 'committed_snapshot', 'observed_profile'].includes(evidence)) return neutral
  if (state === 'responded_without_verification') {
    if (kind === 'lock' && evidence === 'server_state' && code === 'desired_state_cleared') return copy('lock_cleared')
    if (kind === 'lock' && evidence === 'os_acknowledgement' && code === 'command_acknowledged') return copy('lock_acknowledged')
    if (kind === 'lock' && evidence === 'device_report' && code === 'desired_revision_applied') return copy('lock_reported')
    if (kind === 'dns_retry' && evidence === 'device_report' && code === 'still_degraded') return copy('dns_degraded')
    if (['ios_inventory', 'ios_status'].includes(kind) && evidence === 'os_acknowledgement' && code === 'command_acknowledged') return copy('command_acknowledged')
    return neutral
  }
  if (state === 'verified') {
    const snapshot = ['screen_time', 'ios_inventory', 'ios_status'].includes(kind) && evidence === 'committed_snapshot' && code === 'snapshot_committed'
    const profile = kind === 'ios_profile_repair' && evidence === 'observed_profile' && code === 'profile_observed'
    const report = ['vpn_recovery', 'dns_retry'].includes(kind) && evidence === 'device_report' && ['succeeded', 'already_running', 'recovered'].includes(code ?? '')
    return snapshot || profile || report ? 'device_operations.states.verified' : neutral
  }
  if (state === 'verifying' && kind === 'ios_profile_repair' && evidence === 'os_acknowledgement') return copy('profile_pending')
  if (state === 'device_received' && evidence !== 'device_receipt') return neutral
  if (state === 'waiting_for_device' && code === 'device_busy' && evidence === 'device_receipt') return copy('device_busy')
  if (state === 'rejected' && ['vpn_recovery', 'dns_retry', 'screen_time'].includes(kind) && evidence === 'device_report' && ['consent_required', 'background_start_restricted', 'monitoring_not_expected', 'check_failed', 'permission_denied'].includes(code ?? '')) return copy(code!)
  if (['accepted', 'queued', 'waiting_for_device', 'device_received', 'verifying', 'failed', 'rejected', 'unsupported', 'expired', 'superseded', 'cancelled', 'partial'].includes(state)) return `device_operations.states.${state}`
  return neutral
}
