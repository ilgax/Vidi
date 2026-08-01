export const SCREEN_TIME_CHART_LIMIT = 8
export const OTHER_APPS_ID = 'other_apps'

export interface ScreenTimeEntry {
  package_name: string
  app_label?: string
  foreground_ms: number
}

export interface ScreenTimeChartItem {
  id: string
  label: string
  durationMs: number
  percentage: number
  isOtherApps: boolean
  entries: readonly ScreenTimeEntry[]
}

export interface ScreenTimeDurationParts {
  hours: number
  minutes: number
  lessThanMinute: boolean
}

export function safeScreenTimeDuration(value: unknown): number {
  if (typeof value !== 'number' || !Number.isFinite(value)) return 0
  return Math.max(0, value)
}

export function screenTimeDurationParts(value: unknown): ScreenTimeDurationParts {
  const duration = safeScreenTimeDuration(value)
  const totalMinutes = Math.floor(duration / 60_000)
  return {
    hours: Math.floor(totalMinutes / 60),
    minutes: totalMinutes % 60,
    lessThanMinute: duration > 0 && totalMinutes === 0,
  }
}

export function screenTimePercentage(foregroundMs: unknown, totalForegroundMs: unknown): number {
  const total = safeScreenTimeDuration(totalForegroundMs)
  if (total === 0) return 0

  const duration = safeScreenTimeDuration(foregroundMs)
  if (duration === 0) return 0
  if (duration >= total) return 100

  const percentage = (duration / total) * 100
  if (!Number.isFinite(percentage)) return 0
  return Math.min(100, Math.max(0, percentage))
}

export function screenTimeEntryLabel(entry: ScreenTimeEntry): string {
  const appLabel = typeof entry.app_label === 'string' ? entry.app_label.trim() : ''
  return appLabel || entry.package_name
}

export function sortScreenTimeEntries(entries: readonly ScreenTimeEntry[]): ScreenTimeEntry[] {
  return [...entries].sort((left, right) => {
    const byDuration = safeScreenTimeDuration(right.foreground_ms) - safeScreenTimeDuration(left.foreground_ms)
    if (byDuration !== 0) return byDuration

    if (left.package_name < right.package_name) return -1
    if (left.package_name > right.package_name) return 1
    return 0
  })
}

export function buildScreenTimeChartItems(
  entries: readonly ScreenTimeEntry[],
  totalForegroundMs: unknown,
  otherAppsLabel: string,
): ScreenTimeChartItem[] {
  const sortedEntries = sortScreenTimeEntries(entries)
  const primaryEntries = sortedEntries.slice(0, SCREEN_TIME_CHART_LIMIT)
  const remainderEntries = sortedEntries.slice(SCREEN_TIME_CHART_LIMIT)
  const chartItems = primaryEntries.map((entry) => toChartItem(entry, totalForegroundMs))

  if (remainderEntries.length > 0) {
    const remainderDuration = sumScreenTimeDurations(remainderEntries)
    chartItems.push({
      id: OTHER_APPS_ID,
      label: otherAppsLabel,
      durationMs: remainderDuration,
      percentage: screenTimePercentage(remainderDuration, totalForegroundMs),
      isOtherApps: true,
      entries: remainderEntries,
    })
  }

  return chartItems
}

export function screenTimeEntriesForSelection(
  sortedEntries: readonly ScreenTimeEntry[],
  chartItems: readonly ScreenTimeChartItem[],
  selectedId: string | null,
): readonly ScreenTimeEntry[] {
  if (!selectedId) return sortedEntries
  return chartItems.find((item) => item.id === selectedId)?.entries ?? sortedEntries
}

function toChartItem(entry: ScreenTimeEntry, totalForegroundMs: unknown): ScreenTimeChartItem {
  const durationMs = safeScreenTimeDuration(entry.foreground_ms)
  return {
    id: `app:${entry.package_name}`,
    label: screenTimeEntryLabel(entry),
    durationMs,
    percentage: screenTimePercentage(durationMs, totalForegroundMs),
    isOtherApps: false,
    entries: [entry],
  }
}

function sumScreenTimeDurations(entries: readonly ScreenTimeEntry[]): number {
  return entries.reduce((total, entry) => {
    const duration = safeScreenTimeDuration(entry.foreground_ms)
    if (total > Number.MAX_VALUE - duration) return Number.MAX_VALUE
    return total + duration
  }, 0)
}
