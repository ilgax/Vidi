import { describe, expect, it } from 'vitest'
import {
  appHistoryTiming,
  groupAppHistory,
  mergeAppHistory,
  normalizeAppHistoryPage,
  type AppHistoryEvent,
} from './appHistory'

function event(id: number, overrides: Partial<AppHistoryEvent> = {}): AppHistoryEvent {
  return {
    id,
    app_id: `com.app${id}`,
    name: `App ${id}`,
    event: 'installed',
    occurred_at: null,
    detected_at: '2026-10-02T10:00:00Z',
    window_start: '2026-10-01T10:00:00Z',
    ...overrides,
  }
}

describe('app history', () => {
  it('drops malformed rows and reads paging metadata', () => {
    const page = normalizeAppHistoryPage(
      [event(1), { ...event(2), event: 'updated' }, { id: 3 }, null],
      { next_before: '1', last_snapshot_at: '2026-10-02T10:00:00Z' },
    )
    expect(page.events.map((e) => e.id)).toEqual([1])
    expect(page.nextBefore).toBe('1')
    expect(page.lastSnapshotAt).toBe('2026-10-02T10:00:00Z')
    expect(normalizeAppHistoryPage(undefined, undefined)).toEqual({ events: [], nextBefore: null, lastSnapshotAt: null })
  })

  it('merges later pages without duplicates', () => {
    expect(mergeAppHistory([event(3), event(2)], [event(2), event(1)]).map((e) => e.id)).toEqual([3, 2, 1])
  })

  it('describes exact, window and detected-only timing', () => {
    expect(appHistoryTiming(event(1, { occurred_at: '2026-10-02T09:00:00Z' }))).toEqual({ kind: 'exact', at: '2026-10-02T09:00:00Z' })
    expect(appHistoryTiming(event(1))).toEqual({ kind: 'window', from: '2026-10-01T10:00:00Z', to: '2026-10-02T10:00:00Z' })
    expect(appHistoryTiming(event(1, { window_start: null }))).toEqual({ kind: 'detected', at: '2026-10-02T10:00:00Z' })
  })

  it('groups by day newest first and filters by kind', () => {
    const events = [
      event(1, { detected_at: '2026-09-30T12:00:00Z' }),
      event(2, { event: 'removed', detected_at: '2026-10-02T12:00:00Z' }),
      event(3, { occurred_at: '2026-10-02T08:00:00Z' }),
    ]
    const days = groupAppHistory(events, 'all')
    expect(days).toHaveLength(2)
    expect(days[0].events.map((e) => e.id)).toEqual([2, 3])
    expect(days[1].events.map((e) => e.id)).toEqual([1])
    expect(groupAppHistory(events, 'removed').flatMap((d) => d.events.map((e) => e.id))).toEqual([2])
    expect(groupAppHistory(events, 'installed').flatMap((d) => d.events.map((e) => e.id))).toEqual([3, 1])
  })
})
