import {readFileSync} from 'node:fs'
import {describe, expect, it} from 'vitest'
import {
  latestUserSwitchEvent,
  mergeUserSwitchLiveSummary,
  normalizeUserSwitchHistory,
  userSwitchUiState,
} from './userSwitches'

const homeSource = readFileSync(new URL('./views/HomeView.vue', import.meta.url), 'utf8')
const alertsSource = readFileSync(new URL('./views/AlertsView.vue', import.meta.url), 'utf8')
const deviceSource = readFileSync(new URL('./views/DeviceDetailView.vue', import.meta.url), 'utf8')
const panelSource = readFileSync(new URL('./components/UserSwitchPanel.vue', import.meta.url), 'utf8')

describe('user-switch dashboard contract', () => {
  it('normalizes the frozen history response and selects the latest interval', () => {
    const history = normalizeUserSwitchHistory({
      android_user_state: 'foreground',
      last_switch_at: '2026-08-02T09:00:00Z',
      last_return_at: '2026-08-02T09:05:00Z',
      last_reported_at: '2026-08-02T09:06:00Z',
      dropped_count: 2.8,
      switch_count_30d: 4,
      events: [
        {client_event_id: 'older', background_at: '2026-08-01T09:00:00Z', returned_at: null, duration_ms: null, source: 'broadcast'},
        {client_event_id: 'newer', background_at: '2026-08-02T09:00:00Z', returned_at: '2026-08-02T09:05:00Z', duration_ms: 300000, source: 'state_check'},
      ],
    })

    expect(history.dropped_count).toBe(2)
    expect(history.events).toHaveLength(2)
    expect(history.events[0]?.source).toBe('broadcast')
    expect(latestUserSwitchEvent(history)?.client_event_id).toBe('newer')
    expect(userSwitchUiState(history)).toBe('returned')
  })

  it('maps active, returned, and missing reports without inventing identity', () => {
    expect(userSwitchUiState(normalizeUserSwitchHistory({android_user_state: 'background'}))).toBe('active')
    expect(userSwitchUiState(normalizeUserSwitchHistory({android_user_state: 'foreground'}))).toBe('returned')
    expect(userSwitchUiState(normalizeUserSwitchHistory({android_user_state: 'unknown'}))).toBe('not_reported')
    expect(normalizeUserSwitchHistory({account_count: 4})).not.toHaveProperty('account_count')
    expect(normalizeUserSwitchHistory({events: [{client_event_id: 'unknown-source', background_at: '2026-08-02T09:00:00Z', source: 'future'}]}).events[0]?.source).toBe('unknown')
  })

  it('applies summary-only live updates while retaining fetched intervals', () => {
    const previous = normalizeUserSwitchHistory({
      android_user_state: 'background',
      events: [{client_event_id: 'event-1', background_at: '2026-08-02T09:00:00Z', returned_at: null, duration_ms: null, source: 'broadcast'}],
    })
    const next = mergeUserSwitchLiveSummary(previous, {
      device_id: 'device-1',
      android_user_state: 'foreground',
      last_switch_at: '2026-08-02T09:00:00Z',
      last_return_at: '2026-08-02T09:05:00Z',
      last_reported_at: '2026-08-02T09:06:00Z',
      dropped_count: 1,
      switch_count_30d: 3,
    })

    expect(next?.android_user_state).toBe('foreground')
    expect(next?.events).toHaveLength(1)
    expect(next?.events[0]?.client_event_id).toBe('event-1')
  })

  it('refetches owned history after summary events and keeps manual resolution separate', () => {
    expect(homeSource).toContain("wsStore.on('android_user_switch', handleWsUserSwitch)")
    expect(homeSource).toContain('fetchUserSwitchSummary(update.device_id, true)')
    expect(homeSource).toContain('loadVisibleUserSwitchSummaries(alerts.value.slice(0, 5))')
    expect(homeSource).toContain('fetchUserSwitchSummary(alert.device_id, true)')
    expect(homeSource).not.toContain("filter((device) => device.platform === 'android')")
    expect(alertsSource).toContain("wsStore.on('android_user_switch', handleWsUserSwitch)")
    expect(alertsSource).toContain('fetchUserSwitchSummary(update.device_id, true)')
    expect(alertsSource).toContain('loadVisibleUserSwitchSummaries(paged.value)')
    expect(alertsSource).toContain('fetchUserSwitchSummary(a.device_id, true)')
    expect(alertsSource).not.toContain("filter((device) => device.platform === 'android')")
    expect(deviceSource).toContain("wsStore.on('android_user_switch', handleWsUserSwitch)")
    expect(deviceSource).toContain('void fetchUserSwitchHistory(false)')
    expect(deviceSource).toContain("api.put(`/teacher/alerts/${alertId}`, { resolved_at: new Date().toISOString() })")
    expect(deviceSource).toContain("@click=\"resolveAlert(a.id)\"")
    expect(panelSource).toContain("$t(`user_switch.sources.${event.source}`)")
    expect(panelSource).not.toContain('{{ event.source }}')
  })
})
