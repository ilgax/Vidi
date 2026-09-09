import en from '../../i18n/locales/en.json'
import {sameBreakdownSelection} from './dnsChartMath'
import type {
  DnsActivityPoint,
  DnsChartData,
  DnsBreakdownItem,
  DnsBreakdownSelection,
  DnsLogEntry,
  DnsStatsSnapshot,
  DnsStatusFilter,
  DomainStat,
} from './types'

export const DNS_LIVE_BUFFER_LIMIT = 100
export const DNS_SEEN_ID_LIMIT = 400

export function dnsQueryShare(count: number, total: number): number {
  if (!Number.isFinite(count) || !Number.isFinite(total) || total <= 0) return 0
  return Math.min(1, Math.max(0, count / total))
}

const categoryNames = en.blocks.categories.names as Record<string, string>
export const KNOWN_DNS_CATEGORY_IDS: ReadonlySet<string> = new Set(Object.keys(categoryNames))

export function visibleDnsActivity(
  chart: Pick<DnsChartData, 'window' | 'generated_at' | 'activity'>,
): readonly DnsActivityPoint[] {
  if (chart.window !== 'today') return chart.activity

  const cutoff = Date.parse(chart.generated_at)
  if (!Number.isFinite(cutoff)) return chart.activity

  let visibleCount = 0
  for (const point of chart.activity) {
    const bucketStart = Date.parse(point.start)
    if (!Number.isFinite(bucketStart)) return chart.activity
    if (bucketStart > cutoff) break
    visibleCount += 1
  }
  return chart.activity.slice(0, visibleCount)
}

function finiteCount(value: number | null | undefined): number {
  return typeof value === 'number' && Number.isFinite(value) ? Math.max(0, value) : 0
}

export function classifyDnsLog(
  log: Pick<DnsLogEntry, 'blocked' | 'block_reason' | 'block_categories'>,
  knownCategories: ReadonlySet<string> = KNOWN_DNS_CATEGORY_IDS,
): DnsBreakdownSelection | null {
  if (!log.blocked) return null

  if (log.block_reason === 'manual') return {kind: 'manual'}
  const categoryId = log.block_categories?.[0]
  if (categoryId && knownCategories.has(categoryId)) {
    return {kind: 'category', category_id: categoryId}
  }
  return {kind: 'other'}
}

export function matchesDnsFilters(
  log: DnsLogEntry,
  statusFilter: DnsStatusFilter,
  breakdownFilter: DnsBreakdownSelection | null,
  knownCategories: ReadonlySet<string> = KNOWN_DNS_CATEGORY_IDS,
): boolean {
  if (statusFilter === 'allowed' && log.blocked) return false
  if (statusFilter === 'blocked' && !log.blocked) return false
  if (!breakdownFilter) return true
  return sameBreakdownSelection(classifyDnsLog(log, knownCategories), breakdownFilter)
}

export function filterDnsLogs(
  logs: readonly DnsLogEntry[],
  statusFilter: DnsStatusFilter,
  breakdownFilter: DnsBreakdownSelection | null,
  knownCategories: ReadonlySet<string> = KNOWN_DNS_CATEGORY_IDS,
): DnsLogEntry[] {
  return logs.filter((log) => matchesDnsFilters(log, statusFilter, breakdownFilter, knownCategories))
}

export function rememberDnsLogId(
  seenIds: Set<number>,
  seenOrder: number[],
  id: number,
  limit = DNS_SEEN_ID_LIMIT,
): boolean {
  if (seenIds.has(id)) return false

  seenIds.add(id)
  seenOrder.push(id)
  const safeLimit = Math.max(1, limit)
  while (seenOrder.length > safeLimit) {
    const oldest = seenOrder.shift()
    if (oldest !== undefined) seenIds.delete(oldest)
  }
  return true
}

export function mergeRecentDnsLogs(
  existing: readonly DnsLogEntry[],
  incoming: readonly DnsLogEntry[],
  limit = DNS_LIVE_BUFFER_LIMIT,
): DnsLogEntry[] {
  const byId = new Map<number, DnsLogEntry>()
  for (const log of existing) byId.set(log.id, log)
  for (const log of incoming) byId.set(log.id, log)
  return [...byId.values()]
    .sort((left, right) => right.id - left.id)
    .slice(0, Math.max(1, limit))
}

export function eventsAfterCutoff(
  events: readonly DnsLogEntry[],
  throughLogId: number,
): DnsLogEntry[] {
  const unique = new Map<number, DnsLogEntry>()
  for (const event of events) {
    if (event.id > throughLogId) unique.set(event.id, event)
  }
  return [...unique.values()].sort((left, right) => left.id - right.id)
}

function rangeContains(stats: DnsStatsSnapshot, timestamp: number): boolean {
  const rangeStart = Date.parse(stats.chart.range_start)
  const rangeEnd = Date.parse(stats.chart.range_end)
  if (Number.isFinite(rangeStart) && timestamp < rangeStart) return false
  if (Number.isFinite(rangeEnd) && timestamp >= rangeEnd) return false
  return true
}

function findActivityBucket(stats: DnsStatsSnapshot, timestamp: number): number {
  if (!rangeContains(stats, timestamp)) return -1

  const starts = stats.chart.activity.map((bucket) => Date.parse(bucket.start))
  let candidate = -1
  for (let index = 0; index < starts.length; index += 1) {
    if (Number.isFinite(starts[index]) && starts[index] <= timestamp) candidate = index
  }
  return candidate
}

function updateBreakdown(
  breakdown: readonly DnsBreakdownItem[],
  selection: DnsBreakdownSelection,
): DnsBreakdownItem[] {
  const targetIndex = breakdown.findIndex((item) => sameBreakdownSelection(item, selection))
  if (targetIndex === -1) {
    return [...breakdown, {
      kind: selection.kind,
      ...(selection.kind === 'category' ? {category_id: selection.category_id ?? null} : {}),
      count: 1,
    }]
  }

  return breakdown.map((item, index) => index === targetIndex
    ? {...item, count: finiteCount(item.count) + 1}
    : item)
}

function updateTopDomains(
  domains: readonly DomainStat[],
  log: DnsLogEntry,
): DomainStat[] {
  const index = domains.findIndex((domain) => domain.domain === log.domain)
  const next = index === -1
    ? [...domains, {domain: log.domain, count: 1, blocked_count: log.blocked ? 1 : 0}]
    : domains.map((domain, domainIndex) => domainIndex === index
      ? {
          ...domain,
          count: finiteCount(domain.count) + 1,
          blocked_count: finiteCount(domain.blocked_count) + (log.blocked ? 1 : 0),
        }
      : domain)

  return next
    .sort((left, right) => right.count - left.count || right.blocked_count - left.blocked_count || left.domain.localeCompare(right.domain))
    .slice(0, 10)
}

export function applyLiveDnsLog(
  stats: DnsStatsSnapshot,
  log: DnsLogEntry,
  knownCategories: ReadonlySet<string> = KNOWN_DNS_CATEGORY_IDS,
): DnsStatsSnapshot {
  if (log.id <= (stats.chart.through_log_id ?? -1)) return stats

  const timestamp = Date.parse(log.queried_at)
  if (!Number.isFinite(timestamp)) return stats

  const bucketIndex = findActivityBucket(stats, timestamp)
  if (bucketIndex === -1) return stats

  const selection = classifyDnsLog(log, knownCategories)
  const generatedAt = Date.parse(stats.chart.generated_at)
  const activity = stats.chart.activity.map((bucket, index) => index === bucketIndex
    ? {
        ...bucket,
        total: finiteCount(bucket.total) + 1,
        allowed: finiteCount(bucket.allowed) + (log.blocked ? 0 : 1),
        blocked: finiteCount(bucket.blocked) + (log.blocked ? 1 : 0),
      }
    : bucket)

  return {
    ...stats,
    total: finiteCount(stats.total) + 1,
    blocked: finiteCount(stats.blocked) + (log.blocked ? 1 : 0),
    top_domains: updateTopDomains(stats.top_domains, log),
    chart: {
      ...stats.chart,
      generated_at: !Number.isFinite(generatedAt) || timestamp > generatedAt ? log.queried_at : stats.chart.generated_at,
      through_log_id: Math.max(finiteCount(stats.chart.through_log_id), log.id),
      activity,
      breakdown: selection ? updateBreakdown(stats.chart.breakdown, selection) : stats.chart.breakdown,
    },
  }
}
