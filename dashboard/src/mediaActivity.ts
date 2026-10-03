import type {ScreenTimeEntry} from './components/charts/screenTimeChartMath'

export const MEDIA_CATEGORIES = ['education', 'gaming', 'music', 'entertainment', 'social', 'news', 'sports', 'other'] as const
export type MediaCategory = typeof MEDIA_CATEGORIES[number]
/** Below this the AI's category is shown as a guess. */
export const MEDIA_CATEGORY_CONFIDENT = 60

export function isMediaCategory(value: unknown): value is MediaCategory {
  return typeof value === 'string' && (MEDIA_CATEGORIES as readonly string[]).includes(value)
}

export interface MediaActivity {
  id: string
  client_activity_id: string
  device_id: string
  package_name: string
  app_name: string
  title: string | null
  creator: string | null
  subtitle: string | null
  artwork_sha256?: string | null
  app_icon_sha256?: string | null
  category?: MediaCategory | null
  category_confidence?: number | null
  media_duration_ms: number | null
  first_started_at: string
  last_ended_at: string
  observed_playing_ms: number
  playing_ms: number
}

/** Played time per app in the shape the shared screen-time donut draws. */
export function mediaAppChartEntries(apps: readonly MediaAppTotal[]): ScreenTimeEntry[] {
  return apps.map(app => ({package_name: app.package_name, app_label: app.app_name, foreground_ms: app.playing_ms}))
}

export interface MediaAppTotal {
  icon_device_id?: string | null
  app_icon_sha256?: string | null
  package_name: string
  app_name: string
  playing_ms: number
}

export interface MediaActivitySummary {
  total_playing_ms: number
  apps: MediaAppTotal[]
}

export interface MediaActivityPage {
  items: MediaActivity[]
  next_cursor: string | null
  summary: MediaActivitySummary
}

function isRecord(value: unknown): value is Record<string, unknown> {
  return Boolean(value) && typeof value === 'object' && !Array.isArray(value)
}

function nonNegativeInteger(value: unknown): number | null {
  return typeof value === 'number' && Number.isSafeInteger(value) && value >= 0 ? value : null
}

function optionalString(value: unknown): string | null {
  return typeof value === 'string' && value.length > 0 ? value : null
}

function optionalHash(value: unknown): string | null {
  return typeof value === 'string' && /^[0-9a-f]{64}$/.test(value) ? value : null
}

function nonEmptyString(value: unknown): string | null {
  return optionalString(value)
}

function validTimestamp(value: string): boolean {
  return Number.isFinite(Date.parse(value))
}

export function normalizeMediaActivity(value: unknown): MediaActivity | null {
  if (!isRecord(value)) return null

  const id = nonEmptyString(value.id)
  const clientActivityId = nonEmptyString(value.client_activity_id)
  const deviceId = nonEmptyString(value.device_id)
  const packageName = nonEmptyString(value.package_name)
  const firstStartedAt = nonEmptyString(value.first_started_at)
  const lastEndedAt = nonEmptyString(value.last_ended_at)
  const observedPlayingMs = nonNegativeInteger(value.observed_playing_ms)
  const playingMs = nonNegativeInteger(value.playing_ms)

  if (
    id === null ||
    clientActivityId === null ||
    deviceId === null ||
    packageName === null ||
    firstStartedAt === null ||
    lastEndedAt === null ||
    observedPlayingMs === null ||
    !validTimestamp(firstStartedAt) ||
    !validTimestamp(lastEndedAt)
  ) return null

  return {
    id,
    client_activity_id: clientActivityId,
    device_id: deviceId,
    package_name: packageName,
    app_name: nonEmptyString(value.app_name) ?? packageName,
    title: optionalString(value.title),
    creator: optionalString(value.creator),
    subtitle: optionalString(value.subtitle),
    artwork_sha256: optionalHash(value.artwork_sha256),
    app_icon_sha256: optionalHash(value.app_icon_sha256),
    category: isMediaCategory(value.category) ? value.category : null,
    category_confidence: isMediaCategory(value.category) ? nonNegativeInteger(value.category_confidence) : null,
    media_duration_ms: nonNegativeInteger(value.media_duration_ms),
    first_started_at: firstStartedAt,
    last_ended_at: lastEndedAt,
    observed_playing_ms: observedPlayingMs,
    playing_ms: playingMs ?? observedPlayingMs,
  }
}

export function normalizeMediaActivitySummary(value: unknown): MediaActivitySummary {
  const summary = isRecord(value) ? value : {}
  const apps = Array.isArray(summary.apps)
    ? summary.apps
        .map((entry): MediaAppTotal | null => {
          if (!isRecord(entry)) return null
          const packageName = nonEmptyString(entry.package_name)
          const playingMs = nonNegativeInteger(entry.playing_ms)
          if (packageName === null || playingMs === null) return null
          return {
            package_name: packageName,
            app_name: nonEmptyString(entry.app_name) ?? packageName,
            playing_ms: playingMs,
            icon_device_id: optionalString(entry.icon_device_id),
            app_icon_sha256: optionalHash(entry.app_icon_sha256),
          }
        })
        .filter((entry): entry is MediaAppTotal => entry !== null)
    : []
  return {
    total_playing_ms: nonNegativeInteger(summary.total_playing_ms) ?? 0,
    apps,
  }
}

export function normalizeMediaActivityPage(value: unknown): MediaActivityPage {
  const page = isRecord(value) ? value : {}
  const items = Array.isArray(page.items)
    ? page.items.map(normalizeMediaActivity).filter((item): item is MediaActivity => item !== null)
    : []
  return {
    items: sortMediaActivities(items),
    next_cursor: nonEmptyString(page.next_cursor),
    summary: normalizeMediaActivitySummary(page.summary),
  }
}

export function sortMediaActivities(activities: readonly MediaActivity[]): MediaActivity[] {
  return [...activities].sort(compareMediaActivities)
}

export function compareMediaActivities(left: MediaActivity, right: MediaActivity): number {
  const leftTime = Date.parse(left.last_ended_at)
  const rightTime = Date.parse(right.last_ended_at)
  if (Number.isFinite(leftTime) && Number.isFinite(rightTime) && leftTime !== rightTime) {
    return rightTime - leftTime
  }
  if (Number.isFinite(leftTime) !== Number.isFinite(rightTime)) {
    return Number.isFinite(rightTime) ? 1 : -1
  }
  return right.id.localeCompare(left.id)
}

/** Merge persisted rows by their stable client-generated activity identity. */
export function mergeMediaActivities(
  current: readonly MediaActivity[],
  incoming: readonly MediaActivity[],
): MediaActivity[] {
  const byId = new Map<string, MediaActivity>()
  for (const activity of current) byId.set(activity.id, activity)
  for (const activity of incoming) byId.set(activity.id, activity)
  return sortMediaActivities([...byId.values()])
}

export function upsertMediaActivity(
  current: readonly MediaActivity[],
  incoming: MediaActivity,
): MediaActivity[] {
  return mergeMediaActivities(current, [incoming])
}

export function mediaActivityBelongsToScope(
  activity: MediaActivity,
  scope: { deviceId?: string; deviceIds?: readonly string[] },
): boolean {
  if (scope.deviceId) return activity.device_id === scope.deviceId
  if (scope.deviceIds) return scope.deviceIds.includes(activity.device_id)
  return false
}

export function mediaActivityRequestParams(scope: {
  deviceId?: string
  studentId?: string
  since?: string
  until?: string
  before?: string | null
}): Record<string, string | number> {
  const params: Record<string, string | number> = { limit: 20 }
  if (scope.deviceId) params.device_id = scope.deviceId
  else if (scope.studentId) params.student_id = scope.studentId
  if (scope.since) params.since = scope.since
  if (scope.until) params.until = scope.until
  if (scope.before !== null && scope.before !== undefined) params.before = scope.before
  return params
}

export interface MediaDurationParts {
  hours: number
  minutes: number
  seconds: number
}

/**
 * Observed playing duration is always read from interval-derived milliseconds,
 * never from first_started_at -> last_ended_at (merged activities may contain
 * long pauses).
 */
export function mediaDurationParts(milliseconds: number): MediaDurationParts {
  const safe = Number.isFinite(milliseconds) && milliseconds > 0 ? Math.floor(milliseconds) : 0
  const totalSeconds = Math.floor(safe / 1000)
  return {
    hours: Math.floor(totalSeconds / 3600),
    minutes: Math.floor((totalSeconds % 3600) / 60),
    seconds: totalSeconds % 60,
  }
}

export function mediaRangeNeedsDate(firstStartedAt: string, now = new Date()): boolean {
  const first = new Date(firstStartedAt)
  if (!Number.isFinite(first.getTime())) return false
  return first.toDateString() !== now.toDateString()
}