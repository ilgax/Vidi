import {screenTimeCategories} from './studentScreenTime'
import type {DnsWindow} from './types'

// Response of GET /teacher/overview/screen-time. The server aggregates with the
// same semantics as summarizeStudentScreenTime; presentation labels and colors
// stay here.
export interface OverviewScreenTimeResponse {
  window: DnsWindow
  timezone: string
  generated_at: string
  average_ms: number
  coverage: {reporting_students: number; total_students: number; eligible_devices: number}
  categories: {id: string; average_ms: number; share: number}[]
  pending_requests: number
}

export interface OverviewScreenTimeCategory {
  id: string
  color: string
  averageMs: number
  share: number
}

const windows = new Set<DnsWindow>(['today', '7d', '30d'])

export function isValidOverviewWindow(value: unknown): value is DnsWindow {
  return typeof value === 'string' && windows.has(value as DnsWindow)
}

export function isValidTimeZone(timezone: string): boolean {
  if (!timezone) return false
  try {
    new Intl.DateTimeFormat('en-US', {timeZone: timezone}).format(0)
    return true
  } catch {
    return false
  }
}

/**
 * Monotonic elapsed-time source for server-clock anchoring. Unlike `Date.now`,
 * a device wall-clock change cannot move reporting-period boundaries built from
 * this value.
 */
export function monotonicNow(): number {
  return typeof performance !== 'undefined' && typeof performance.now === 'function' ? performance.now() : Date.now()
}

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === 'object' && value !== null && !Array.isArray(value)
}

function finiteNumber(value: unknown): number | null {
  return typeof value === 'number' && Number.isFinite(value) ? value : null
}

function nonNegativeNumber(value: unknown): number | null {
  const number = finiteNumber(value)
  return number !== null && number >= 0 ? number : null
}

function nonNegativeCount(value: unknown): number | null {
  const number = finiteNumber(value)
  return number !== null && Number.isInteger(number) && number >= 0 ? number : null
}

function parseableTimestamp(value: unknown): string | null {
  if (typeof value !== 'string' || value.length === 0) return null
  const parsed = Date.parse(value)
  return Number.isFinite(parsed) ? value : null
}

/**
 * Strictly validates the aggregate response. Malformed envelopes are rejected
 * instead of being defaulted into a legitimate-looking zero summary, so the
 * caller keeps the last authorized data and an honest error indication.
 * Unknown extra fields are ignored for forward compatibility.
 */
export function normalizeOverviewScreenTime(raw: unknown, requestedWindow: DnsWindow): OverviewScreenTimeResponse | null {
  if (!isRecord(raw)) return null
  if (raw.window !== requestedWindow || !isValidOverviewWindow(raw.window)) return null
  const timezone = typeof raw.timezone === 'string' ? raw.timezone : ''
  if (!isValidTimeZone(timezone)) return null
  const generatedAt = parseableTimestamp(raw.generated_at)
  if (generatedAt === null) return null
  const averageMs = nonNegativeNumber(raw.average_ms)
  if (averageMs === null) return null
  const pendingRequests = nonNegativeCount(raw.pending_requests)
  if (pendingRequests === null) return null
  if (!isRecord(raw.coverage)) return null
  const reportingStudents = nonNegativeCount(raw.coverage.reporting_students)
  const totalStudents = nonNegativeCount(raw.coverage.total_students)
  const eligibleDevices = nonNegativeCount(raw.coverage.eligible_devices)
  if (reportingStudents === null || totalStudents === null || eligibleDevices === null) return null
  if (!Array.isArray(raw.categories)) return null
  const categories: {id: string; average_ms: number; share: number}[] = []
  for (const category of raw.categories) {
    if (!isRecord(category)) return null
    if (typeof category.id !== 'string' || category.id.length === 0) return null
    const categoryAverage = nonNegativeNumber(category.average_ms)
    const categoryShare = nonNegativeNumber(category.share)
    if (categoryAverage === null || categoryShare === null) return null
    categories.push({id: category.id, average_ms: categoryAverage, share: categoryShare})
  }
  return {
    window: raw.window,
    timezone,
    generated_at: generatedAt,
    average_ms: averageMs,
    coverage: {
      reporting_students: reportingStudents,
      total_students: totalStudents,
      eligible_devices: eligibleDevices,
    },
    categories,
    pending_requests: pendingRequests,
  }
}

function timeZoneParts(timezone: string, timestamp: number): {year: number; month: number; day: number; hour: number; minute: number; second: number} | null {
  try {
    const parts = new Intl.DateTimeFormat('en-US', {
      timeZone: timezone, year: 'numeric', month: '2-digit', day: '2-digit',
      hour: '2-digit', minute: '2-digit', second: '2-digit', hourCycle: 'h23',
    }).formatToParts(timestamp)
    const part = (type: string) => Number(parts.find(candidate => candidate.type === type)?.value)
    const values = {year: part('year'), month: part('month'), day: part('day'), hour: part('hour'), minute: part('minute'), second: part('second')}
    return Object.values(values).every(Number.isFinite) ? values : null
  } catch {
    return null
  }
}

/** School-local calendar day (`YYYY-MM-DD`) in the authoritative timezone. */
export function schoolLocalDay(timezone: string, timestamp = Date.now()): string | null {
  const parts = timeZoneParts(timezone, timestamp)
  if (!parts) return null
  return `${parts.year}-${String(parts.month).padStart(2, '0')}-${String(parts.day).padStart(2, '0')}`
}

function timeZoneOffsetMs(timezone: string, timestamp: number): number | null {
  const parts = timeZoneParts(timezone, timestamp)
  if (!parts) return null
  const asUtc = Date.UTC(parts.year, parts.month - 1, parts.day, parts.hour, parts.minute, parts.second)
  return asUtc - (timestamp - timestamp % 1000)
}

/**
 * UTC instant of the next school-local midnight, using only the authoritative
 * timezone. Handles DST transitions by re-resolving the offset for the
 * candidate instant.
 */
export function nextSchoolMidnight(timezone: string, timestamp = Date.now()): number | null {
  const parts = timeZoneParts(timezone, timestamp)
  if (!parts) return null
  const nextDayUtcGuess = Date.UTC(parts.year, parts.month - 1, parts.day + 1, 0, 0, 0)
  let candidate = nextDayUtcGuess
  for (let attempt = 0; attempt < 3; attempt++) {
    const offset = timeZoneOffsetMs(timezone, candidate)
    if (offset === null) return null
    const resolved = nextDayUtcGuess - offset
    if (resolved === candidate) break
    candidate = resolved
  }
  return candidate
}

// Positive-contribution categories sorted by time (largest first; ties keep the
// catalog order), with the frontend's colors and labels. The server already
// filters zero categories.
export function overviewScreenTimeCategories(response: OverviewScreenTimeResponse | null): OverviewScreenTimeCategory[] {
  if (!response) return []
  const byId = new Map(response.categories.map(category => [category.id, category]))
  return screenTimeCategories.flatMap(meta => {
    const category = byId.get(meta.id)
    if (!category || category.share <= 0) return []
    return [{id: meta.id as string, color: meta.color as string, averageMs: category.average_ms, share: category.share}]
  }).sort((a, b) => b.averageMs - a.averageMs)
}