export interface BrowsingActivity {
  id: number
  device_id: string
  site: string
  classification: 'browsing'
  confidence: number
  foreground_package: string
  started_at: string
  last_observed_at: string
  dns_query_count: number
}

export interface BrowsingActivityPage {
  items: BrowsingActivity[]
  next_cursor: string | null
}

export type BrowsingBrowserKey =
  | 'chrome'
  | 'firefox'
  | 'edge'
  | 'brave'
  | 'samsung_internet'
  | 'generic'

// Keep this mapping intentionally small. Android may discover additional
// browser packages at runtime; unknown packages use the generic browser label
// so package names never leak to normal teacher accounts.
const browserKeys: Record<string, Exclude<BrowsingBrowserKey, 'generic'>> = {
  'com.android.chrome': 'chrome',
  'com.chrome.beta': 'chrome',
  'com.chrome.dev': 'chrome',
  'com.chrome.canary': 'chrome',
  'org.mozilla.firefox': 'firefox',
  'org.mozilla.firefox_beta': 'firefox',
  'com.microsoft.emmx': 'edge',
  'com.brave.browser': 'brave',
  'com.sec.android.app.sbrowser': 'samsung_internet',
}

export function browserKeyForPackage(packageName: string | null | undefined): BrowsingBrowserKey {
  return (packageName && browserKeys[packageName]) || 'generic'
}

function isRecord(value: unknown): value is Record<string, unknown> {
  return Boolean(value) && typeof value === 'object' && !Array.isArray(value)
}

function finiteInteger(value: unknown): number | null {
  return typeof value === 'number' && Number.isSafeInteger(value) ? value : null
}

function nonEmptyString(value: unknown): string | null {
  return typeof value === 'string' && value.length > 0 ? value : null
}

function validTimestamp(value: string): boolean {
  return Number.isFinite(Date.parse(value))
}

export function normalizeBrowsingActivity(value: unknown): BrowsingActivity | null {
  if (!isRecord(value)) return null

  const id = finiteInteger(value.id)
  const confidence = finiteInteger(value.confidence)
  const dnsQueryCount = finiteInteger(value.dns_query_count)
  const deviceId = nonEmptyString(value.device_id)
  const site = nonEmptyString(value.site)
  const foregroundPackage = nonEmptyString(value.foreground_package)
  const startedAt = nonEmptyString(value.started_at)
  const lastObservedAt = nonEmptyString(value.last_observed_at)

  if (
    id === null ||
    id < 1 ||
    value.classification !== 'browsing' ||
    confidence === null ||
    deviceId === null ||
    site === null ||
    foregroundPackage === null ||
    startedAt === null ||
    lastObservedAt === null ||
    dnsQueryCount === null ||
    !validTimestamp(startedAt) ||
    !validTimestamp(lastObservedAt)
  ) return null

  return {
    id,
    device_id: deviceId,
    site,
    classification: 'browsing',
    confidence,
    foreground_package: foregroundPackage,
    started_at: startedAt,
    last_observed_at: lastObservedAt,
    dns_query_count: dnsQueryCount,
  }
}

export function normalizeBrowsingActivityPage(value: unknown): BrowsingActivityPage {
  const page = isRecord(value) ? value : {}
  const items = Array.isArray(page.items)
    ? page.items.map(normalizeBrowsingActivity).filter((item): item is BrowsingActivity => item !== null)
    : []
  const nextCursor = nonEmptyString(page.next_cursor)

  return {
    items: sortBrowsingActivities(items),
    next_cursor: nextCursor,
  }
}

export function sortBrowsingActivities(activities: readonly BrowsingActivity[]): BrowsingActivity[] {
  return [...activities].sort(compareBrowsingActivities)
}

export function compareBrowsingActivities(left: BrowsingActivity, right: BrowsingActivity): number {
  const leftTime = Date.parse(left.started_at)
  const rightTime = Date.parse(right.started_at)
  if (Number.isFinite(leftTime) && Number.isFinite(rightTime) && leftTime !== rightTime) {
    return rightTime - leftTime
  }
  if (Number.isFinite(leftTime) !== Number.isFinite(rightTime)) {
    return Number.isFinite(rightTime) ? 1 : -1
  }
  return right.id - left.id
}

/** Merge persisted rows by their stable database identity. */
export function mergeBrowsingActivities(
  current: readonly BrowsingActivity[],
  incoming: readonly BrowsingActivity[],
): BrowsingActivity[] {
  const byId = new Map<number, BrowsingActivity>()
  for (const activity of current) byId.set(activity.id, activity)
  for (const activity of incoming) byId.set(activity.id, activity)
  return sortBrowsingActivities([...byId.values()])
}

export function upsertBrowsingActivity(
  current: readonly BrowsingActivity[],
  incoming: BrowsingActivity,
): BrowsingActivity[] {
  return mergeBrowsingActivities(current, [incoming])
}

export function browsingActivityBelongsToScope(
  activity: BrowsingActivity,
  scope: { deviceId?: string; deviceIds?: readonly string[] },
): boolean {
  if (scope.deviceId) return activity.device_id === scope.deviceId
  if (scope.deviceIds) return scope.deviceIds.includes(activity.device_id)
  return false
}

export function browsingActivityRequestParams(scope: {
  deviceId?: string
  studentId?: string
  since?: string
  until?: string
  before?: string | null
}): Record<string, string | number> {
  const params: Record<string, string | number> = {limit: 20}
  if (scope.deviceId) params.device_id = scope.deviceId
  else if (scope.studentId) params.student_id = scope.studentId
  if (scope.since) params.since = scope.since
  if (scope.until) params.until = scope.until
  if (scope.before !== null && scope.before !== undefined) params.before = scope.before
  return params
}
