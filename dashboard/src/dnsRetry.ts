export interface DnsRetryRequest {
  id: string
  status: string
  requested_by: string
  requested_at: string
  expires_at: string
  received_at: string | null
  completed_at: string | null
}

export function dnsRetryRequestState(request: DnsRetryRequest, now = Date.now()): string {
  if (request.completed_at) return request.status
  if (now >= Date.parse(request.expires_at)) return 'expired'
  return request.status === 'requested' && now - Date.parse(request.requested_at) >= 10_000 ? 'waiting_for_device' : request.status
}

export function canRequestDnsRetry(latest: DnsRetryRequest | undefined, now = Date.now()): boolean {
  return !latest || ((Boolean(latest.completed_at) || dnsRetryRequestState(latest, now) === 'expired') && now - Date.parse(latest.requested_at) >= 60_000)
}

export function dnsRetryAvailable(
  platform: string | undefined,
  dnsStatus: string | null | undefined,
  healthDnsProtection: string | null | undefined,
): boolean {
  return platform === 'android' && (dnsStatus === 'degraded' || healthDnsProtection === 'degraded')
}
