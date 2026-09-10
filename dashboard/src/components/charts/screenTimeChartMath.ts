// Match the shared pie's seven-color palette, including room for Other.
export const SCREEN_TIME_CHART_LIMIT = 6
export const SCREEN_TIME_MIN_SHARE = 0.03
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

export function sortScreenTimeEntries(entries: unknown): ScreenTimeEntry[] {
  if (!Array.isArray(entries)) return []
  const validEntries = entries.filter((entry): entry is ScreenTimeEntry =>
    entry !== null && typeof entry === 'object' &&
    typeof entry.package_name === 'string' && entry.package_name.trim().length > 0 &&
    safeScreenTimeDuration(entry.foreground_ms) > 0 && entry.foreground_ms <= Number.MAX_SAFE_INTEGER)
  // The API reports one row per package. Combine duplicates defensively so keys
  // and selection remain unique even when a snapshot contains malformed rows.
  const byPackage = new Map<string, ScreenTimeEntry>()
  for (const entry of validEntries) {
    const previous = byPackage.get(entry.package_name)
    byPackage.set(entry.package_name, previous
      ? {...previous, foreground_ms: sumScreenTimeDurations([previous, entry])}
      : entry)
  }
  return [...byPackage.values()].sort((left, right) => {
    const byDuration = safeScreenTimeDuration(right.foreground_ms) - safeScreenTimeDuration(left.foreground_ms)
    if (byDuration !== 0) return byDuration

    if (left.package_name < right.package_name) return -1
    if (left.package_name > right.package_name) return 1
    return 0
  })
}

export function buildScreenTimeChartItems(
  entries: unknown,
  totalForegroundMs: unknown,
  otherAppsLabel: string,
): ScreenTimeChartItem[] {
  const sortedEntries = sortScreenTimeEntries(entries)
  if (!sortedEntries.length || totalForegroundMs === 0) return []
  const entriesTotal = sumScreenTimeDurations(sortedEntries)
  // Retain reported time missing from individual app rows in Other. If the
  // reported total is missing/too small, use the valid app sum for a closed pie.
  const total = Math.max(safeScreenTimeDuration(totalForegroundMs), entriesTotal)
  const primaryEntries = sortedEntries.filter((entry, index) =>
    index < SCREEN_TIME_CHART_LIMIT && (index === 0 || entry.foreground_ms / total >= SCREEN_TIME_MIN_SHARE))
  const remainderEntries = sortedEntries.slice(primaryEntries.length)
  const chartItems = primaryEntries.map((entry) => toChartItem(entry, total))
  const remainderDuration = sumScreenTimeDurations(remainderEntries) + Math.max(0, total - entriesTotal)

  if (remainderDuration > 0) {
    chartItems.push({
      id: OTHER_APPS_ID,
      label: otherAppsLabel,
      durationMs: remainderDuration,
      percentage: screenTimePercentage(remainderDuration, total),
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
