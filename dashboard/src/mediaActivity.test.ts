import {readFileSync} from 'node:fs'
import {describe, expect, it} from 'vitest'
import {
  mediaActivityRequestParams,
  mediaDurationParts,
  mediaRangeNeedsDate,
  mergeMediaActivities,
  normalizeMediaActivityPage,
  sortMediaActivities,
  upsertMediaActivity,
  type MediaActivity,
} from './mediaActivity'
import en from './i18n/locales/en.json'
import tr from './i18n/locales/tr.json'

const panelSource = readFileSync(
  new URL('./components/MediaActivityPanel.vue', import.meta.url),
  'utf8',
)
const studentSource = readFileSync(
  new URL('./views/StudentDetailView.vue', import.meta.url),
  'utf8',
)

function activity(overrides: Partial<MediaActivity> = {}): MediaActivity {
  return {
    id: 'activity-1',
    client_activity_id: 'client-1',
    device_id: 'device-1',
    package_name: 'com.spotify.music',
    app_name: 'Spotify',
    title: 'Usseewa',
    creator: 'Ado',
    subtitle: 'Kyougen',
    media_duration_ms: 200_000,
    first_started_at: '2026-09-20T20:04:00Z',
    last_ended_at: '2026-09-20T20:08:12Z',
    observed_playing_ms: 252_000,
    playing_ms: 252_000,
    ...overrides,
  }
}

function page(overrides: Record<string, unknown> = {}) {
  return {
    items: [activity()],
    next_cursor: null,
    summary: {
      total_playing_ms: 252_000,
      apps: [
        {package_name: 'com.spotify.music', app_name: 'Spotify', playing_ms: 252_000},
      ],
    },
    ...overrides,
  }
}

describe('media activity normalization', () => {
  it('normalizes a server page and drops malformed entries', () => {
    const normalized = normalizeMediaActivityPage(
      page({
        items: [
          activity(),
          {id: 'broken'},
          activity({id: 'activity-2', first_started_at: 'not-a-date'}),
          activity({id: 'activity-3', playing_ms: -5, app_name: ''}),
        ],
      }),
    )

    expect(normalized.items.map(item => item.id)).toEqual(['activity-3', 'activity-1'])
    expect(normalized.items[0]?.app_name).toBe('com.spotify.music')
    expect(normalized.next_cursor).toBeNull()
    expect(normalized.summary.total_playing_ms).toBe(252_000)
  })

  it('falls back to observed playing time when clipping is absent', () => {
    const normalized = normalizeMediaActivityPage(
      page({items: [activity({playing_ms: undefined as unknown as number})]}),
    )
    expect(normalized.items[0]?.playing_ms).toBe(252_000)
  })

  it('accepts a page without a summary', () => {
    const normalized = normalizeMediaActivityPage({items: []})
    expect(normalized.summary).toEqual({total_playing_ms: 0, apps: []})
  })

  it('sorts newest first and merges by stable id', () => {
    const newer = activity({id: 'a', last_ended_at: '2026-09-20T21:00:00Z'})
    const older = activity({id: 'b', last_ended_at: '2026-09-20T20:00:00Z'})
    expect(sortMediaActivities([older, newer]).map(item => item.id)).toEqual(['a', 'b'])
    expect(
      mergeMediaActivities([older], [newer]).map(item => item.id),
    ).toEqual(['a', 'b'])
    expect(upsertMediaActivity([older, newer], activity({id: 'a', title: 'Odo'})).find(item => item.id === 'a')?.title).toBe('Odo')
  })

  it('builds bounded request params with the selected range', () => {
    expect(
      mediaActivityRequestParams({
        studentId: 'student-1',
        since: '2026-09-20T00:00:00Z',
        until: '2026-09-20T12:00:00Z',
        before: 'cursor',
      }),
    ).toEqual({
      limit: 20,
      student_id: 'student-1',
      since: '2026-09-20T00:00:00Z',
      until: '2026-09-20T12:00:00Z',
      before: 'cursor',
    })
    expect(mediaActivityRequestParams({deviceId: 'device-1'})).toEqual({
      limit: 20,
      device_id: 'device-1',
    })
  })
})

describe('media activity duration', () => {
  it('formats observed playing time including seconds', () => {
    expect(mediaDurationParts(252_000)).toEqual({hours: 0, minutes: 4, seconds: 12})
    expect(mediaDurationParts(3_661_000)).toEqual({hours: 1, minutes: 1, seconds: 1})
    expect(mediaDurationParts(-1)).toEqual({hours: 0, minutes: 0, seconds: 0})
    expect(mediaDurationParts(Number.NaN)).toEqual({hours: 0, minutes: 0, seconds: 0})
  })

  it('only prefixes a date when the range is not on the current day', () => {
    expect(mediaRangeNeedsDate('2026-09-20T20:00:00', new Date('2026-09-20T23:00:00'))).toBe(false)
    expect(mediaRangeNeedsDate('2026-09-18T20:00:00', new Date('2026-09-20T23:00:00'))).toBe(true)
  })
})

describe('media activity UI contract', () => {
  it('shows the Media filter on the student Activity page with a range control', () => {
    expect(studentSource).toContain('MediaActivityPanel')
    expect(studentSource).toContain("student_detail.activity.filter_media")
    expect(studentSource).toContain(':since="activitySince"')
    expect(studentSource).toContain(':until="activityUntil"')
    expect(studentSource).toContain('activityRange')
  })

  it('uses authenticated artwork without album names or foreground inference', () => {
    expect(panelSource).not.toMatch(/album|foreground|screen_on|picture-in-picture/i)
    expect(panelSource).toContain('MediaActivityImage')
    expect(panelSource).toContain(':artwork-sha256="activity.artwork_sha256"')
    expect(panelSource).not.toContain('<img')
  })

  it('uses interval-derived playing time instead of the boundary span', () => {
    expect(panelSource).toContain('activity.playing_ms')
    expect(panelSource).not.toMatch(/last_ended_at\s*-\s*first_started_at/)
    expect(panelSource).not.toMatch(/first_started_at\s*-\s*last_ended_at/)
  })

  it('defines every media translation key in both locales', () => {
    const english = en.media_activity as Record<string, unknown>
    const turkish = tr.media_activity as Record<string, unknown>
    expect(Object.keys(turkish).sort()).toEqual(Object.keys(english).sort())
    const studentActivity = en.student_detail.activity as Record<string, unknown>
    const studentActivityTr = tr.student_detail.activity as Record<string, unknown>
    expect(Object.keys(studentActivityTr).sort()).toEqual(Object.keys(studentActivity).sort())
  })
})