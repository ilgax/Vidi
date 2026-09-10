import type {DnsWindow} from './types'

// Android ApplicationInfo category IDs. Labels/colors describe platform metadata,
// never individual package identities. Unknown and missing IDs belong to Other.
export const screenTimeCategories = [
  {id: 'games', androidId: 0, color: '#f6ca78'},
  {id: 'audio', androidId: 1, color: '#31ad91'},
  {id: 'video', androidId: 2, color: '#ee92be'},
  {id: 'images', androidId: 3, color: '#d19b68'},
  {id: 'social', androidId: 4, color: '#aa88d5'},
  {id: 'news', androidId: 5, color: '#74b5ac'},
  {id: 'maps', androidId: 6, color: '#a6b86b'},
  {id: 'productivity', androidId: 7, color: '#69a9ed'},
  {id: 'accessibility', androidId: 8, color: '#cc92a3'},
  {id: 'other', androidId: null, color: '#9b9cae'},
] as const
type Category = typeof screenTimeCategories[number]['id']

export interface StudentScreenTimeSnapshot {
  day_start?: string
  captured_at: string
  device_timezone?: string
  total_foreground_ms: number
  entries: {package_name: string; foreground_ms: number; app_category?: number | null}[]
}

export function summarizeStudentScreenTime(
  reports: readonly {studentId: string; snapshot: StudentScreenTimeSnapshot}[],
  timezone: string,
  now = Date.now(),
  window: DnsWindow = 'today',
) {
  const students = new Map<string, {days: Set<number>; totals: Record<Category, number>}>()
  const emptyTotals = () => Object.fromEntries(screenTimeCategories.map(category => [category.id, 0])) as Record<Category, number>
  const dayNumber = (timestamp: number) => {
    const parts = new Intl.DateTimeFormat('en', {timeZone: timezone, year: 'numeric', month: '2-digit', day: '2-digit'}).formatToParts(timestamp)
    const part = (type: string) => Number(parts.find(part => part.type === type)?.value)
    return Date.UTC(part('year'), part('month') - 1, part('day')) / 86_400_000
  }
  const days = window === '30d' ? 30 : window === '7d' ? 7 : 1
  for (const {studentId, snapshot} of reports) {
    const captured = Date.parse(snapshot.captured_at)
    if (!Number.isFinite(captured) || captured > now || !timezone) continue
    let day: number
    try {
      day = dayNumber(Date.parse(snapshot.day_start ?? snapshot.captured_at))
      const today = dayNumber(now)
      if (day < today - days + 1 || day > today) continue
    } catch { continue }
    if (!Number.isFinite(snapshot.total_foreground_ms) || snapshot.total_foreground_ms < 0) continue
    const student = students.get(studentId) ?? {days: new Set<number>(), totals: emptyTotals()}
    student.days.add(day)
    students.set(studentId, student)
    const totals = student.totals
    let remaining = snapshot.total_foreground_ms
    for (const entry of snapshot.entries ?? []) {
      if (!Number.isFinite(entry.foreground_ms) || entry.foreground_ms <= 0) continue
      const duration = Math.min(remaining, entry.foreground_ms)
      const category = screenTimeCategories.find(category => category.androidId === entry.app_category)
      totals[category?.id ?? 'other'] += duration
      remaining -= duration
    }
    totals.other += remaining
  }
  // Average each student's reporting days first, then weight students equally.
  // Missing days are unknown, not zero usage; multiple devices share one day.
  const totals = emptyTotals()
  for (const student of students.values()) {
    for (const category of screenTimeCategories) totals[category.id] += student.totals[category.id] / student.days.size
  }
  const total = Object.values(totals).reduce((sum, value) => sum + value, 0)
  return {
    studentCount: students.size,
    averageMs: students.size ? total / students.size : 0,
    categories: screenTimeCategories.filter(category => totals[category.id] > 0).map(category => ({
      ...category,
      averageMs: students.size ? totals[category.id] / students.size : 0,
      share: total ? totals[category.id] / total : 0,
    })),
  }
}
