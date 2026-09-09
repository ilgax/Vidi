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
  let angle = -Math.PI / 2
  const center = 120, radius = 100
  const point = (value: number) => `${center + Math.cos(value) * radius} ${center + Math.sin(value) * radius}`
  const items = geometry.items.map((item) => {
    const start = angle, end = start + item.percentage * Math.PI * 2
    const middle = (start + end) / 2
    angle = end
    // A complete circle needs two arcs; a single 360-degree SVG arc collapses.
    const path = item.percentage === 1
      ? `M120 20 A100 100 0 1 1 120 220 A100 100 0 1 1 120 20 Z`
      : `M120 120 L${point(start)} A${radius} ${radius} 0 ${item.percentage > 0.5 ? 1 : 0} 1 ${point(end)} Z`
    return {...item, path, offsetX: Math.cos(middle) * 7, offsetY: Math.sin(middle) * 7}
  })
  return {total: geometry.total, items}
}
