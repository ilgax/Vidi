import type {DnsActivityPoint, DnsBreakdownItem, DnsBreakdownSelection} from './types'

const TAU = Math.PI * 2

export interface ActivityPlotPoint extends DnsActivityPoint {
  index: number
  x: number
  allowedY: number
  totalY: number
  baselineY: number
}

export interface ActivityGeometry {
  points: ActivityPlotPoint[]
  maxValue: number
  allowedArea: string
  blockedArea: string
}

export interface ActivityGeometryOptions {
  width: number
  height: number
  left: number
  right: number
  top: number
  bottom: number
}

export interface DonutGeometryOptions {
  cx: number
  cy: number
  outerRadius: number
  innerRadius: number
}

export interface DonutSegmentGeometry {
  key: string
  item: DnsBreakdownItem
  selection: DnsBreakdownSelection
  count: number
  total: number
  percentage: number
  startAngle: number
  endAngle: number
  path: string
}

export interface DonutGeometry {
  total: number
  segments: DonutSegmentGeometry[]
}

function finiteCount(value: number): number {
  return Number.isFinite(value) ? Math.max(0, value) : 0
}

function pointValue(point: DnsActivityPoint): number {
  return Math.max(finiteCount(point.total), finiteCount(point.allowed) + finiteCount(point.blocked))
}

function areaPath(
  points: ActivityPlotPoint[],
  top: (point: ActivityPlotPoint) => number,
  bottom: (point: ActivityPlotPoint) => number,
): string {
  if (points.length === 0) return ''

  const reversed = [...points].reverse()
  return [
    smoothActivityLinePath(points, top),
    `L ${reversed[0].x} ${bottom(reversed[0])}`,
    smoothCurveSegments(reversed, bottom),
    'Z',
  ].filter(Boolean).join(' ')
}

function smoothCurveSegments(
  points: readonly ActivityPlotPoint[],
  y: (point: ActivityPlotPoint) => number,
): string {
  return points.slice(1).map((point, index) => {
    const previous = points[index]
    const distance = point.x - previous.x
    const firstControlX = previous.x + distance / 3
    const secondControlX = point.x - distance / 3
    return `C ${firstControlX} ${y(previous)} ${secondControlX} ${y(point)} ${point.x} ${y(point)}`
  }).join(' ')
}

export function smoothActivityLinePath(
  points: readonly ActivityPlotPoint[],
  y: (point: ActivityPlotPoint) => number,
): string {
  if (points.length === 0) return ''
  return [
    `M ${points[0].x} ${y(points[0])}`,
    smoothCurveSegments(points, y),
  ].filter(Boolean).join(' ')
}

export function buildActivityGeometry(
  activity: readonly DnsActivityPoint[],
  options: ActivityGeometryOptions,
): ActivityGeometry {
  const plotWidth = Math.max(0, options.width - options.left - options.right)
  const plotHeight = Math.max(0, options.height - options.top - options.bottom)
  const maxValue = Math.max(1, ...activity.map(pointValue))
  const baselineY = options.top + plotHeight
  const denominator = Math.max(1, activity.length - 1)

  const points = activity.map((point, index): ActivityPlotPoint => {
    const allowed = finiteCount(point.allowed)
    const blocked = finiteCount(point.blocked)
    const stackedTotal = allowed + blocked
    const x = activity.length === 1
      ? options.left + plotWidth / 2
      : options.left + (plotWidth * index) / denominator

    return {
      ...point,
      total: pointValue(point),
      allowed,
      blocked,
      index,
      x,
      allowedY: baselineY - (allowed / maxValue) * plotHeight,
      totalY: baselineY - (stackedTotal / maxValue) * plotHeight,
      baselineY,
    }
  })

  return {
    points,
    maxValue,
    allowedArea: areaPath(points, (point) => point.allowedY, (point) => point.baselineY),
    blockedArea: areaPath(points, (point) => point.totalY, (point) => point.allowedY),
  }
}

export function segmentKey(selection: DnsBreakdownSelection): string {
  return selection.kind === 'category'
    ? `category:${selection.category_id ?? ''}`
    : selection.kind
}

export function sameBreakdownSelection(
  left: DnsBreakdownSelection | null | undefined,
  right: DnsBreakdownSelection | null | undefined,
): boolean {
  if (!left || !right || left.kind !== right.kind) return false
  return left.kind !== 'category' || left.category_id === right.category_id
}

function polar(cx: number, cy: number, radius: number, angle: number) {
  return {
    x: cx + Math.cos(angle) * radius,
    y: cy + Math.sin(angle) * radius,
  }
}

function donutPath(startAngle: number, endAngle: number, options: DonutGeometryOptions): string {
  const span = endAngle - startAngle
  const outerStart = polar(options.cx, options.cy, options.outerRadius, startAngle)
  const outerEnd = polar(options.cx, options.cy, options.outerRadius, endAngle)
  const innerStart = polar(options.cx, options.cy, options.innerRadius, startAngle)
  const innerEnd = polar(options.cx, options.cy, options.innerRadius, endAngle)

  if (span >= TAU - 0.00001) {
    const midpoint = startAngle + Math.PI
    const outerMid = polar(options.cx, options.cy, options.outerRadius, midpoint)
    const innerMid = polar(options.cx, options.cy, options.innerRadius, midpoint)
    return [
      `M ${outerStart.x} ${outerStart.y}`,
      `A ${options.outerRadius} ${options.outerRadius} 0 1 1 ${outerMid.x} ${outerMid.y}`,
      `A ${options.outerRadius} ${options.outerRadius} 0 1 1 ${outerStart.x} ${outerStart.y}`,
      `L ${innerStart.x} ${innerStart.y}`,
      `A ${options.innerRadius} ${options.innerRadius} 0 1 0 ${innerMid.x} ${innerMid.y}`,
      `A ${options.innerRadius} ${options.innerRadius} 0 1 0 ${innerStart.x} ${innerStart.y}`,
      'Z',
    ].join(' ')
  }

  const largeArc = span > Math.PI ? 1 : 0
  return [
    `M ${outerStart.x} ${outerStart.y}`,
    `A ${options.outerRadius} ${options.outerRadius} 0 ${largeArc} 1 ${outerEnd.x} ${outerEnd.y}`,
    `L ${innerEnd.x} ${innerEnd.y}`,
    `A ${options.innerRadius} ${options.innerRadius} 0 ${largeArc} 0 ${innerStart.x} ${innerStart.y}`,
    'Z',
  ].join(' ')
}

export function buildDonutGeometry(
  breakdown: readonly DnsBreakdownItem[],
  options: DonutGeometryOptions,
): DonutGeometry {
  const items = breakdown.filter((item) => finiteCount(item.count) > 0)
  const total = items.reduce((sum, item) => sum + finiteCount(item.count), 0)
  if (total === 0) return {total, segments: []}

  let startAngle = -Math.PI / 2
  const segments = items.map((item): DonutSegmentGeometry => {
    const count = finiteCount(item.count)
    const endAngle = startAngle + (count / total) * TAU
    const selection: DnsBreakdownSelection = {
      kind: item.kind,
      ...(item.kind === 'category' ? {category_id: item.category_id ?? null} : {}),
    }
    const segment = {
      key: segmentKey(selection),
      item,
      selection,
      count,
      total,
      percentage: count / total,
      startAngle,
      endAngle,
      path: donutPath(startAngle, endAngle, options),
    }
    startAngle = endAngle
    return segment
  })

  return {total, segments}
}
