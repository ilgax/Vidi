export type DnsWindow = 'today' | '7d' | '30d'

export type DnsBreakdownKind = 'category' | 'manual' | 'other'

export interface DnsActivityPoint {
  start: string
  total: number
  allowed: number
  blocked: number
}

export interface DnsBreakdownItem {
  kind: DnsBreakdownKind
  category_id?: string | null
  count: number
}

export interface DnsChartData {
  window: DnsWindow
  timezone: string
  range_start: string
  range_end: string
  generated_at: string
  granularity: string
  through_log_id: number | null
  activity: DnsActivityPoint[]
  breakdown: DnsBreakdownItem[]
}

export interface DomainStat {
  domain: string
  count: number
  blocked_count: number
}

export interface DnsStatsSnapshot {
  total: number
  blocked: number
  top_domains: DomainStat[]
  chart: DnsChartData
}

export interface DnsLogEntry {
  id: number
  device_id: string
  domain: string
  queried_at: string
  blocked: boolean
  block_reason?: string
  block_categories?: string[]
}

export type DnsStatusFilter = 'allowed' | 'blocked' | null

export interface DnsBreakdownSelection {
  kind: DnsBreakdownKind
  category_id?: string | null
}
