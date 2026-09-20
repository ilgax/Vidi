import {screenTimeCategories} from './studentScreenTime'

// Response of GET /teacher/overview/screen-time. The server aggregates with the
// same semantics as summarizeStudentScreenTime; presentation labels and colors
// stay here.
export interface OverviewScreenTimeResponse {
  window: string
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

function finite(value: unknown, fallback = 0): number {
  return typeof value === 'number' && Number.isFinite(value) ? value : fallback
}

function count(value: unknown): number {
  return Math.max(0, Math.trunc(finite(value)))
}

export function normalizeOverviewScreenTime(raw: unknown): OverviewScreenTimeResponse | null {
  if (!raw || typeof raw !== 'object') return null
  const source = raw as Record<string, unknown>
  const coverage = (source.coverage && typeof source.coverage === 'object' ? source.coverage : {}) as Record<string, unknown>
  const rawCategories = Array.isArray(source.categories) ? source.categories : []
  return {
    window: typeof source.window === 'string' ? source.window : 'today',
    timezone: typeof source.timezone === 'string' ? source.timezone : '',
    generated_at: typeof source.generated_at === 'string' ? source.generated_at : '',
    average_ms: Math.max(0, finite(source.average_ms)),
    coverage: {
      reporting_students: count(coverage.reporting_students),
      total_students: count(coverage.total_students),
      eligible_devices: count(coverage.eligible_devices),
    },
    categories: rawCategories
      .filter((category): category is {id: string; average_ms: number; share: number} => {
        if (!category || typeof category !== 'object') return false
        const candidate = category as Record<string, unknown>
        return typeof candidate.id === 'string' && Number.isFinite(candidate.average_ms) && Number.isFinite(candidate.share)
      })
      .map(category => ({id: category.id, average_ms: Math.max(0, category.average_ms), share: Math.max(0, category.share)})),
    pending_requests: count(source.pending_requests),
  }
}

// Positive-contribution categories in the fixed catalog order, with the
// frontend's colors and labels. The server already filters zero categories.
export function overviewScreenTimeCategories(response: OverviewScreenTimeResponse | null): OverviewScreenTimeCategory[] {
  if (!response) return []
  const byId = new Map(response.categories.map(category => [category.id, category]))
  return screenTimeCategories.flatMap(meta => {
    const category = byId.get(meta.id)
    if (!category || category.share <= 0) return []
    return [{id: meta.id as string, color: meta.color as string, averageMs: category.average_ms, share: category.share}]
  })
}
