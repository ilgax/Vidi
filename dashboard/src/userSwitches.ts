export type AndroidUserState = 'foreground' | 'background' | 'unknown' | 'not_reported'

export type UserSwitchUiState = 'active' | 'returned' | 'not_reported'

export type UserSwitchSource = 'broadcast' | 'state_check' | 'unknown'

export interface UserSwitchEvent {
  client_event_id: string
  background_at: string
  returned_at: string | null
  duration_ms: number | null
  source: UserSwitchSource
}

export interface UserSwitchHistory {
  android_user_state: AndroidUserState
  last_switch_at: string | null
  last_return_at: string | null
  last_reported_at: string | null
  dropped_count: number
  switch_count_30d: number
  events: UserSwitchEvent[]
}

export interface UserSwitchLiveSummary extends Omit<UserSwitchHistory, 'events'> {
  device_id: string
}

export const USER_SWITCH_HISTORY_LIMIT = 20

function isRecord(value: unknown): value is Record<string, unknown> {
  return Boolean(value) && typeof value === 'object' && !Array.isArray(value)
}

function normalizeTimestamp(value: unknown): string | null {
  return typeof value === 'string' && value.length > 0 ? value : null
}

function normalizeCount(value: unknown): number {
  return typeof value === 'number' && Number.isFinite(value) && value >= 0 ? Math.floor(value) : 0
}

function normalizeState(value: unknown): AndroidUserState {
  if (value === 'foreground' || value === 'background' || value === 'unknown' || value === 'not_reported') return value
  return 'unknown'
}

function normalizeSource(value: unknown): UserSwitchSource {
  if (value === 'broadcast' || value === 'state_check') return value
  return 'unknown'
}

function normalizeEvent(value: unknown): UserSwitchEvent | null {
  if (!isRecord(value) || typeof value.client_event_id !== 'string' || typeof value.background_at !== 'string') return null
  const duration = typeof value.duration_ms === 'number' && Number.isFinite(value.duration_ms) && value.duration_ms >= 0
    ? Math.floor(value.duration_ms)
    : null
  return {
    client_event_id: value.client_event_id,
    background_at: value.background_at,
    returned_at: normalizeTimestamp(value.returned_at),
    duration_ms: duration,
    source: normalizeSource(value.source),
  }
}

export function emptyUserSwitchHistory(): UserSwitchHistory {
  return {
    android_user_state: 'unknown',
    last_switch_at: null,
    last_return_at: null,
    last_reported_at: null,
    dropped_count: 0,
    switch_count_30d: 0,
    events: [],
  }
}

export function normalizeUserSwitchHistory(raw: unknown): UserSwitchHistory {
  const input = isRecord(raw) && isRecord(raw.data) ? raw.data : raw
  if (!isRecord(input)) return emptyUserSwitchHistory()
  return {
    android_user_state: normalizeState(input.android_user_state),
    last_switch_at: normalizeTimestamp(input.last_switch_at),
    last_return_at: normalizeTimestamp(input.last_return_at),
    last_reported_at: normalizeTimestamp(input.last_reported_at),
    dropped_count: normalizeCount(input.dropped_count),
    switch_count_30d: normalizeCount(input.switch_count_30d),
    events: Array.isArray(input.events)
      ? input.events.map(normalizeEvent).filter((event): event is UserSwitchEvent => event !== null)
      : [],
  }
}

export function userSwitchUiState(summary: UserSwitchHistory | null | undefined): UserSwitchUiState {
  if (summary?.android_user_state === 'background') return 'active'
  if (summary?.android_user_state === 'foreground') return 'returned'
  return 'not_reported'
}

export function latestUserSwitchEvent(summary: UserSwitchHistory | null | undefined): UserSwitchEvent | null {
  if (!summary?.events.length) return null
  return [...summary.events].sort((left, right) => (
    new Date(right.background_at).getTime() - new Date(left.background_at).getTime()
  ))[0] ?? null
}

export function isUserSwitchSummaryForDevice(raw: unknown, deviceId: string): raw is UserSwitchLiveSummary {
  return isRecord(raw) && raw.device_id === deviceId
}

export function mergeUserSwitchLiveSummary(
  previous: UserSwitchHistory | null | undefined,
  raw: unknown,
): UserSwitchHistory | null {
  if (!isRecord(raw) || typeof raw.device_id !== 'string') return null
  const incoming = normalizeUserSwitchHistory(raw)
  return {
    ...(previous ?? emptyUserSwitchHistory()),
    ...incoming,
    events: previous?.events ?? [],
  }
}
