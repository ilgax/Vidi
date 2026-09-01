export interface BrowsingProtectionHealth {
  usage_access?: 'allowed' | 'denied' | 'unknown'
  vpn?: 'active' | 'inactive' | 'unknown'
  private_dns?: 'off' | 'opportunistic' | 'hostname' | 'unknown'
  dns_protection?: 'monitored' | 'degraded'
}

/** Only signals that directly affect confirmed browser DNS observability belong here. */
export function isBrowsingVisibilityLimited(
  health: BrowsingProtectionHealth | null | undefined,
  dnsStatus?: string | null,
): boolean {
  if (!health) return dnsStatus === 'degraded'

  return health.usage_access === 'denied'
    || health.vpn !== 'active'
    || health.private_dns !== 'off'
    || health.dns_protection === 'degraded'
    || (health.dns_protection === undefined && dnsStatus === 'degraded')
}
