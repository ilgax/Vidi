import { describe, expect, it } from 'vitest'
import {
  OTHER_APPS_ID,
  buildScreenTimeChartItems,
  screenTimeDurationParts,
  screenTimeEntriesForSelection,
  screenTimeEntryLabel,
  screenTimePercentage,
  sortScreenTimeEntries,
  type ScreenTimeEntry,
} from './screenTimeChartMath'

describe('screen-time chart math', () => {
  it('ranks eight longest apps and aggregates the remaining exact entries', () => {
    const entries = Array.from({ length: 10 }, (_, index) => ({
      package_name: `app.${index + 1}`,
      app_label: `App ${index + 1}`,
      foreground_ms: (index + 1) * 1_000,
    })).reverse()

    const items = buildScreenTimeChartItems(entries, 55_000, 'Other apps')

    expect(items).toHaveLength(9)
    expect(items.slice(0, 8).map((item) => item.id)).toEqual([
      'app:app.10',
      'app:app.9',
      'app:app.8',
      'app:app.7',
      'app:app.6',
      'app:app.5',
      'app:app.4',
      'app:app.3',
    ])
    expect(items[0]!.percentage).toBeCloseTo(10_000 / 550)

    const otherApps = items[items.length - 1]!
    expect(otherApps).toMatchObject({
      id: OTHER_APPS_ID,
      label: 'Other apps',
      durationMs: 3_000,
      isOtherApps: true,
    })
    expect(otherApps.percentage).toBeCloseTo(3_000 / 550)
    expect(otherApps.entries.map((entry) => entry.package_name)).toEqual(['app.2', 'app.1'])
    expect(screenTimeEntriesForSelection(sortScreenTimeEntries(entries), items, OTHER_APPS_ID)
      .map((entry) => entry.package_name)).toEqual(['app.2', 'app.1'])
  })

  it('filters the retained sorted table to the selected bar without discarding entries', () => {
    const entries: ScreenTimeEntry[] = [
      { package_name: 'app.beta', foreground_ms: 2_000 },
      { package_name: 'app.alpha', foreground_ms: 2_000 },
      { package_name: 'app.gamma', foreground_ms: 1_000 },
    ]
    const sortedEntries = sortScreenTimeEntries(entries)
    const items = buildScreenTimeChartItems(sortedEntries, 5_000, 'Other apps')

    expect(sortedEntries.map((entry) => entry.package_name)).toEqual(['app.alpha', 'app.beta', 'app.gamma'])
    expect(screenTimeEntriesForSelection(sortedEntries, items, 'app:app.beta')).toEqual([entries[0]])
    expect(screenTimeEntriesForSelection(sortedEntries, items, null)).toEqual(sortedEntries)
  })

  it('clamps invalid totals and values so chart widths never become NaN or Infinity', () => {
    expect(screenTimePercentage(500, 0)).toBe(0)
    expect(screenTimePercentage(500, -1)).toBe(0)
    expect(screenTimePercentage(Number.POSITIVE_INFINITY, 1_000)).toBe(0)
    expect(screenTimePercentage(1_500, 1_000)).toBe(100)

    const items = buildScreenTimeChartItems([
      { package_name: 'app.invalid', foreground_ms: Number.NaN },
      { package_name: 'app.negative', foreground_ms: -10 },
      { package_name: 'app.valid', foreground_ms: 250 },
    ], Number.NaN, 'Other apps')

    expect(items.map((item) => item.durationMs)).toEqual([250, 0, 0])
    expect(items.every((item) => Number.isFinite(item.durationMs) && Number.isFinite(item.percentage))).toBe(true)
    expect(items.every((item) => item.percentage === 0)).toBe(true)
  })

  it('distinguishes positive sub-minute usage from zero', () => {
    expect(screenTimeDurationParts(0)).toEqual({hours: 0, minutes: 0, lessThanMinute: false})
    expect(screenTimeDurationParts(59_999)).toEqual({hours: 0, minutes: 0, lessThanMinute: true})
    expect(screenTimeDurationParts(3_720_000)).toEqual({hours: 1, minutes: 2, lessThanMinute: false})
  })

  it('falls back to the package name when an app label is blank or malformed', () => {
    const items = buildScreenTimeChartItems([
      { package_name: 'app.blank', app_label: '   ', foreground_ms: 2_000 },
      { package_name: 'app.malformed', app_label: undefined, foreground_ms: 1_000 },
    ], 3_000, 'Other apps')

    expect(items.map((item) => item.label)).toEqual(['app.blank', 'app.malformed'])
    expect(screenTimeEntryLabel({ package_name: 'app.label', app_label: '  Mail  ', foreground_ms: 1 })).toBe('Mail')
  })
})
