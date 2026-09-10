import type {DnsActivityPoint, DnsBreakdownSelection} from './types'

export interface ActivityPlotPoint extends DnsActivityPoint {
  index: number
  x: number
  allowedY: number
  blockedY: number
  baselineY: number
}

export interface ActivityTick {
  value: number
  y: number
}

export interface ActivityGeometry {
  points: ActivityPlotPoint[]
  maxValue: number
  ticks: ActivityTick[]
  allowedLine: string
  blockedLine: string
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

function finiteCount(value: unknown): number {
  return typeof value === 'number' && Number.isFinite(value) ? Math.max(0, value) : 0
}

function finiteCoordinate(value: unknown, fallback: number): number {
  return typeof value === 'number' && Number.isFinite(value) ? value : fallback
}

function niceTickStep(maxValue: number): number {
  if (maxValue <= 0) return 1

  const roughStep = maxValue / 4
  if (roughStep <= 1) return 1

  const magnitude = 10 ** Math.floor(Math.log10(roughStep))
  const normalized = roughStep / magnitude
  const factor = normalized <= 1 ? 1 : normalized <= 2 ? 2 : normalized <= 5 ? 5 : 10
  const step = factor * magnitude
  return Number.isFinite(step) && step > 0 ? Math.max(1, step) : Math.max(1, maxValue)
}

function axisMaximum(maxValue: number, step: number): number {
  const rounded = Math.ceil(maxValue / step) * step
  if (Number.isFinite(rounded) && rounded >= maxValue && rounded > 0) return rounded
  return Math.max(1, maxValue)
}

function buildActivityTicks(
  maxValue: number,
  step: number,
  baselineY: number,
  plotHeight: number,
): ActivityTick[] {
  const ticks: ActivityTick[] = [{value: 0, y: baselineY}]
  for (let value = step; value < maxValue && ticks.length < 4; value += step) {
    if (!Number.isFinite(value)) break
    ticks.push({
      value,
      y: baselineY - (value / maxValue) * plotHeight,
    })
  }

  if (ticks[ticks.length - 1]?.value !== maxValue) {
    ticks.push({
      value: maxValue,
      y: baselineY - plotHeight,
    })
  }
  return ticks
}

function smoothCurveSegments(
  points: readonly ActivityPlotPoint[],
  y: (point: ActivityPlotPoint) => number,
): string {
  return points.slice(1).map((point, index) => {
    const previous = points[index]
    const previousX = finiteCoordinate(previous.x, 0)
    const pointX = finiteCoordinate(point.x, previousX)
    const previousY = finiteCoordinate(y(previous), 0)
    const pointY = finiteCoordinate(y(point), previousY)
    const distance = pointX - previousX
    const firstControlX = previousX + distance / 3
    const secondControlX = pointX - distance / 3
    return `C ${firstControlX} ${previousY} ${secondControlX} ${pointY} ${pointX} ${pointY}`
  }).join(' ')
}

export function smoothActivityLinePath(
  points: readonly ActivityPlotPoint[],
  y: (point: ActivityPlotPoint) => number,
): string {
  if (points.length === 0) return ''
  const firstX = finiteCoordinate(points[0].x, 0)
  const firstY = finiteCoordinate(y(points[0]), 0)
  return [
    `M ${firstX} ${firstY}`,
    smoothCurveSegments(points, y),
  ].filter(Boolean).join(' ')
}

export function buildActivityGeometry(
  activity: readonly DnsActivityPoint[],
  options: ActivityGeometryOptions,
): ActivityGeometry {
  const width = Math.max(0, finiteCoordinate(options.width, 0))
  const height = Math.max(0, finiteCoordinate(options.height, 0))
  const left = Math.max(0, finiteCoordinate(options.left, 0))
  const right = Math.max(0, finiteCoordinate(options.right, 0))
  const top = Math.max(0, finiteCoordinate(options.top, 0))
  const bottom = Math.max(0, finiteCoordinate(options.bottom, 0))
  const plotWidth = Math.max(0, width - left - right)
  const plotHeight = Math.max(0, height - top - bottom)
  const rawMaxValue = activity.reduce((maximum, point) => Math.max(
    maximum,
    finiteCount(point.allowed),
    finiteCount(point.blocked),
  ), 0)
  const tickStep = niceTickStep(rawMaxValue)
  const maxValue = axisMaximum(rawMaxValue, tickStep)
  const baselineY = top + plotHeight
  const denominator = Math.max(1, activity.length - 1)
  const ticks = buildActivityTicks(maxValue, tickStep, baselineY, plotHeight)

  const points = activity.map((point, index): ActivityPlotPoint => {
    const allowed = finiteCount(point.allowed)
    const blocked = finiteCount(point.blocked)
    const x = activity.length === 1
      ? left + plotWidth / 2
      : left + (plotWidth * index) / denominator

    return {
      ...point,
      total: finiteCount(point.total),
      allowed,
      blocked,
      index,
      x,
      allowedY: baselineY - (allowed / maxValue) * plotHeight,
      blockedY: baselineY - (blocked / maxValue) * plotHeight,
      baselineY,
    }
  })

  return {
    points,
    maxValue,
    ticks,
    allowedLine: smoothActivityLinePath(points, (point) => point.allowedY),
    blockedLine: smoothActivityLinePath(points, (point) => point.blockedY),
    allowedArea: activityAreaPath(points, (point) => point.allowedY),
    blockedArea: activityAreaPath(points, (point) => point.blockedY),
  }
}

function activityAreaPath(points: readonly ActivityPlotPoint[], y: (point: ActivityPlotPoint) => number): string {
  const first = points[0], last = points.at(-1)
  if (!first || !last) return ''
  return `${smoothActivityLinePath(points, y)} L ${last.x} ${last.baselineY} L ${first.x} ${first.baselineY} Z`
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
