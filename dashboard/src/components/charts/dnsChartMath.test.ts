import {describe, expect, it} from 'vitest'
import {buildActivityGeometry, smoothActivityLinePath} from './dnsChartMath'

const activityOptions = {
  width: 760,
  height: 236,
  left: 36,
  right: 18,
  top: 18,
  bottom: 32,
}

describe('DNS chart geometry', () => {
  it('returns finite empty geometry with a deterministic zero-inclusive scale', () => {
    const geometry = buildActivityGeometry([], activityOptions)

    expect(geometry.points).toEqual([])
    expect(geometry.maxValue).toBe(1)
    expect(geometry.ticks.map((tick) => tick.value)).toEqual([0, 1])
    expect(geometry.allowedLine).toBe('')
    expect(geometry.blockedLine).toBe('')
    expect(geometry.allowedArea).toBe('')
    expect(geometry.blockedArea).toBe('')
  })

  it('uses independent allowed and blocked coordinates instead of a stacked total', () => {
    const geometry = buildActivityGeometry([
      {start: '2026-08-01T00:00:00Z', total: 99, allowed: 2, blocked: 3},
      {start: '2026-08-01T01:00:00Z', total: 99, allowed: 2, blocked: 3},
    ], activityOptions)

    const point = geometry.points[0]
    expect(geometry.maxValue).toBe(3)
    expect(point?.allowedY).toBeCloseTo(point?.baselineY - (2 / 3) * 186)
    expect(point?.blockedY).toBeCloseTo(point?.baselineY - 186)
    expect(point?.allowedY).toBeGreaterThan(point?.blockedY ?? 0)
    expect(geometry.blockedLine).toMatch(new RegExp(`^M ${point?.x} ${point?.blockedY}`))
    expect(geometry.blockedLine).not.toContain('totalY')
  })

  it('uses deterministic integer-friendly ticks with no more than five labels', () => {
    const geometry = buildActivityGeometry([
      {start: '2026-08-01T00:00:00Z', total: 10, allowed: 7, blocked: 3},
    ], activityOptions)

    expect(geometry.maxValue).toBe(8)
    expect(geometry.maxValue).toBeGreaterThanOrEqual(7)
    expect(geometry.ticks.map((tick) => tick.value)).toEqual([0, 2, 4, 6, 8])
    expect(geometry.ticks).toHaveLength(5)
    expect(geometry.ticks.every((tick) => Number.isFinite(tick.value) && Number.isFinite(tick.y))).toBe(true)
  })

  it('keeps single and constant data finite on the shared scale', () => {
    const single = buildActivityGeometry([
      {start: '2026-08-01T00:00:00Z', total: 4, allowed: 4, blocked: 0},
    ], activityOptions)
    const constant = buildActivityGeometry([
      {start: '2026-08-01T00:00:00Z', total: 2, allowed: 2, blocked: 2},
      {start: '2026-08-01T01:00:00Z', total: 2, allowed: 2, blocked: 2},
    ], activityOptions)

    expect(single.points[0]?.x).toBe(389)
    expect(single.allowedLine).not.toMatch(/NaN|Infinity/)
    expect(single.blockedLine).not.toMatch(/NaN|Infinity/)
    expect(constant.points[0]?.allowedY).toBe(constant.points[0]?.blockedY)
    expect(constant.allowedLine).toContain(' C ')
    expect(constant.blockedLine).toContain(' C ')
  })

  it('sanitizes invalid counts without producing NaN or Infinity', () => {
    const geometry = buildActivityGeometry([
      {start: '2026-08-01T00:00:00Z', total: Number.NaN, allowed: Number.POSITIVE_INFINITY, blocked: -2},
      {start: '2026-08-01T01:00:00Z', total: Number.POSITIVE_INFINITY, allowed: 3, blocked: Number.NaN},
    ], activityOptions)

    expect(JSON.stringify(geometry)).not.toMatch(/NaN|Infinity/)
    expect(geometry.points.every((point) => (
      Number.isFinite(point.x)
      && Number.isFinite(point.allowedY)
      && Number.isFinite(point.blockedY)
      && Number.isFinite(point.baselineY)
    ))).toBe(true)
  })

  it('smooths through exact bucket points without overshooting endpoint values', () => {
    const geometry = buildActivityGeometry([
      {start: '2026-08-01T00:00:00Z', total: 0, allowed: 0, blocked: 0},
      {start: '2026-08-01T01:00:00Z', total: 10, allowed: 4, blocked: 6},
      {start: '2026-08-01T02:00:00Z', total: 0, allowed: 0, blocked: 0},
    ], {width: 200, height: 100, left: 0, right: 0, top: 0, bottom: 0})

    const path = smoothActivityLinePath(geometry.points, (point) => point.allowedY)
    expect(path).toMatch(/^M 0 100 C /)
    expect(path).toContain(` ${geometry.points[1]?.x} ${geometry.points[1]?.allowedY} C `)
    expect(path).toMatch(/ 200 100$/)
    expect(path).not.toContain(' L ')
    expect(path).not.toMatch(/NaN|Infinity/)
    expect(geometry.allowedArea).toBe(`${path} L 200 100 L 0 100 Z`)
    expect(geometry.blockedArea).toBe(`${geometry.blockedLine} L 200 100 L 0 100 Z`)

    const segments = Array.from(path.matchAll(/C\s+[-\d.e]+\s+([-\d.e]+)\s+[-\d.e]+\s+([-\d.e]+)\s+[-\d.e]+\s+([-\d.e]+)/g))
    expect(segments).toHaveLength(2)
    segments.forEach((segment, index) => {
      const startY = geometry.points[index]?.allowedY ?? 0
      const endY = geometry.points[index + 1]?.allowedY ?? startY
      const lower = Math.min(startY, endY)
      const upper = Math.max(startY, endY)
      expect([Number(segment[1]), Number(segment[2]), Number(segment[3])].every((value) => value >= lower && value <= upper)).toBe(true)
    })
  })
})
