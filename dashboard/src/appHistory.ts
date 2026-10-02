// App history: install and removal events Core derives by comparing each full
// app snapshot with the previous one.

export type AppHistoryKind = 'installed' | 'removed'

export interface AppHistoryEvent {
  id: number
  app_id: string
  name: string
  event: AppHistoryKind
  occurred_at: string | null
  detected_at: string
  window_start: string | null
}

export interface AppHistoryPage {
  events: AppHistoryEvent[]
  nextBefore: string | null
  lastSnapshotAt: string | null
}

export type AppHistoryFilter = 'all' | AppHistoryKind

const isTime = (value: unknown): value is string =>
  typeof value === 'string' && Number.isFinite(Date.parse(value))

function isEvent(value: unknown): value is AppHistoryEvent {
  if (!value || typeof value !== 'object') return false
  const e = value as Record<string, unknown>
  return (
    typeof e.id === 'number' &&
    typeof e.app_id === 'string' &&
    typeof e.name === 'string' &&
    (e.event === 'installed' || e.event === 'removed') &&
    (e.occurred_at === null || isTime(e.occurred_at)) &&
    isTime(e.detected_at) &&
    (e.window_start === null || isTime(e.window_start))
  )
}

// Drops malformed rows rather than failing the whole panel.
export function normalizeAppHistoryPage(data: unknown, meta: unknown): AppHistoryPage {
  const m = (meta && typeof meta === 'object' ? meta : {}) as Record<string, unknown>
  return {
    events: Array.isArray(data) ? data.filter(isEvent) : [],
    nextBefore: typeof m.next_before === 'string' ? m.next_before : null,
    lastSnapshotAt: isTime(m.last_snapshot_at) ? m.last_snapshot_at : null,
  }
}

// Appends a later page, ignoring rows already shown.
export function mergeAppHistory(current: AppHistoryEvent[], next: AppHistoryEvent[]): AppHistoryEvent[] {
  const seen = new Set(current.map((e) => e.id))
  return current.concat(next.filter((e) => !seen.has(e.id)))
}

// The time to sort and group by: the exact time when known, otherwise when
// the change was noticed.
export function appHistoryTime(event: AppHistoryEvent): string {
  return event.occurred_at ?? event.detected_at
}

export type AppHistoryTiming =
  | { kind: 'exact'; at: string }
  | { kind: 'window'; from: string; to: string }
  | { kind: 'detected'; at: string }

export function appHistoryTiming(event: AppHistoryEvent): AppHistoryTiming {
  if (event.occurred_at) return { kind: 'exact', at: event.occurred_at }
  if (event.window_start) return { kind: 'window', from: event.window_start, to: event.detected_at }
  return { kind: 'detected', at: event.detected_at }
}

function localDayKey(iso: string): string {
  const date = new Date(iso)
  const pad = (value: number) => String(value).padStart(2, '0')
  return `${date.getFullYear()}-${pad(date.getMonth() + 1)}-${pad(date.getDate())}`
}

export interface AppHistoryDay {
  key: string
  date: string
  events: AppHistoryEvent[]
}

// Groups filtered events by local calendar day, newest first.
export function groupAppHistory(events: AppHistoryEvent[], filter: AppHistoryFilter): AppHistoryDay[] {
  const sorted = events
    .filter((e) => filter === 'all' || e.event === filter)
    .slice()
    .sort((a, b) => Date.parse(appHistoryTime(b)) - Date.parse(appHistoryTime(a)) || b.id - a.id)
  const days: AppHistoryDay[] = []
  for (const event of sorted) {
    const time = appHistoryTime(event)
    const key = localDayKey(time)
    const last = days[days.length - 1]
    if (last?.key === key) last.events.push(event)
    else days.push({ key, date: time, events: [event] })
  }
  return days
}
