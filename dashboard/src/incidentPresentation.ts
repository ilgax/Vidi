import type { Incident } from './incidents'
export function canRecover(i: Incident): boolean {
  return !!i.device_id && i.state !== 'resolved' && ['vpn_offline', 'vpn_repeated_interruptions', 'vpn_consent_required'].includes(i.type)
}

export function canRetryDns(i: Incident): boolean {
  return !!i.device_id && i.state !== 'resolved' && i.type === 'dns_degraded'
}
