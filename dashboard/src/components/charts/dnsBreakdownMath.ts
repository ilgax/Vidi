import {withPiePaths} from './pieGeometry'
import type {DnsBreakdownItem, DnsBreakdownSelection} from './types'

export interface DnsBreakdownBarItem {
  key: string
  item: DnsBreakdownItem
  selection: DnsBreakdownSelection
  count: number
  percentage: number
  width: number
}

export interface DnsBreakdownBarGeometry {
  total: number
  items: DnsBreakdownBarItem[]
}

export function finiteNonNegativeCount(value: number): number {
  return Number.isFinite(value) ? Math.max(0, value) : 0
}

export function breakdownSelection(item: DnsBreakdownItem): DnsBreakdownSelection {
  return item.kind === 'category'
    ? {kind: 'category', category_id: item.category_id ?? null}
    : {kind: item.kind}
}

export function segmentKey(selection: DnsBreakdownSelection): string {
  return selection.kind === 'category'
    ? `category:${selection.category_id ?? ''}`
    : selection.kind
}

export const deterministicSegmentKey = segmentKey

export function buildDnsBreakdownGeometry(
  breakdown: readonly DnsBreakdownItem[],
): DnsBreakdownBarGeometry {
  const candidates: Array<{
    item: DnsBreakdownItem
    selection: DnsBreakdownSelection
    baseKey: string
    count: number
  }> = []

  for (const item of breakdown) {
    const count = finiteNonNegativeCount(item.count)
    if (count === 0) continue

    const selection = breakdownSelection(item)
    candidates.push({
      item: {...item, count},
      selection,
      baseKey: segmentKey(selection),
      count,
    })
  }

  const total = candidates.reduce((sum, item) => sum + item.count, 0)
  if (total === 0) return {total, items: []}

  const rankedCandidates = candidates
    .map((candidate, index) => ({candidate, index}))
    .sort((left, right) => {
      if (left.candidate.count === right.candidate.count) return left.index - right.index
      return right.candidate.count > left.candidate.count ? 1 : -1
    })

  const keyOccurrences = new Map<string, number>()
  const items = rankedCandidates.map(({candidate: {item, selection, baseKey, count}}): DnsBreakdownBarItem => {
    const occurrence = keyOccurrences.get(baseKey) ?? 0
    keyOccurrences.set(baseKey, occurrence + 1)
    const percentage = count / total

    return {
      key: occurrence === 0 ? baseKey : `${baseKey}:${occurrence}`,
      item,
      selection,
      count,
      percentage,
      width: percentage * 100,
    }
  })

  return {total, items}
}

export const normalizeDnsBreakdown = buildDnsBreakdownGeometry

export interface DnsPieSlice extends DnsBreakdownBarItem {
  path: string
  offsetX: number
  offsetY: number
}

export function buildDnsPieGeometry(breakdown: readonly DnsBreakdownItem[]): {total: number; items: DnsPieSlice[]} {
  const geometry = buildDnsBreakdownGeometry(breakdown)
  return {total: geometry.total, items: withPiePaths(geometry.items)}
}
