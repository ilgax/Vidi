export interface VpnRecoveryHealth {
  capability_version: number
  app_version: string
  version_code: number
  build_id: string
  api_level: number
  service_present: boolean
  tunnel_active: boolean
  monitoring_expected: boolean
  consent: string
  always_on_state: 'enabled' | 'disabled' | 'not_currently_verified' | 'unsupported'
  always_on_last_verified: boolean | null
  lockdown_last_verified: boolean | null
  verified_at_ms: number | null
  last_established_at_ms: number | null
  last_result: string | null
  repeated_interruptions: boolean
  possible_vpn_conflict: boolean
  history: unknown[]
}

export interface VpnRecoveryRequest {
  id: string
  status: string
  requested_by: string
  requested_at: string
  expires_at: string
  received_at: string | null
  completed_at: string | null
}

export function alwaysOnState(health: VpnRecoveryHealth | null | undefined, reportedAt: string | null, now = Date.now()): string {
  if (!health) return 'not_currently_verified'
  if (health.always_on_state === 'unsupported') return 'unsupported'
  const reported = Date.parse(reportedAt ?? '')
  if (!health.service_present || !health.tunnel_active || !Number.isFinite(reported) || now - reported > 300_000) return 'not_currently_verified'
  return health.always_on_state
}

export function vpnRequestState(request: VpnRecoveryRequest, now = Date.now()): string {
  if (request.completed_at) return request.status
  if (now >= Date.parse(request.expires_at)) return 'expired'
  return request.status === 'requested' && now - Date.parse(request.requested_at) >= 10_000 ? 'waiting_for_device' : request.status
}

/** A history read started before a submitted request must not overwrite its response. */
export class VpnRequestReadGuard {
  private revision = 0
  beginRead(): number { return this.revision }
  requestSubmitted(): void { this.revision++ }
  isCurrent(revision: number): boolean { return this.revision === revision }
}

export function canRequestVpnRestart(latest: VpnRecoveryRequest | undefined, now = Date.now()): boolean {
  return !latest || ((Boolean(latest.completed_at) || vpnRequestState(latest, now) === 'expired') && now - Date.parse(latest.requested_at) >= 60_000)
}

export function vpnHealthState(health: VpnRecoveryHealth | null | undefined, reportedAt: string | null, now = Date.now()): string {
  if (!health || health.capability_version < 2) return 'upgrade_required'
  const reported = Date.parse(reportedAt ?? '')
  if (!Number.isFinite(reported) || now - reported > 300_000) return 'waiting_for_device'
  if (!health.monitoring_expected) return 'monitoring_not_expected'
  if (health.repeated_interruptions) return health.possible_vpn_conflict ? 'possible_vpn_conflict' : 'repeated_interruptions'
  if (health.tunnel_active && health.service_present) return health.last_result === 'recovered' ? 'recovered' : 'running'
  if (health.consent === 'required') return 'consent_required'
  return 'background_start_restricted'
}
