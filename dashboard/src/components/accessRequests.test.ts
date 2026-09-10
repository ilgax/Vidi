import { describe, expect, it } from 'vitest'
import { activeAccess, pendingAccess, type AccessRequest } from './accessRequests'

const request: AccessRequest = {
  id: 'request', student_id: 'student', student_name: 'Student', device_id: 'device', device_name: 'Tablet',
  package_name: 'com.video.app', app_label: 'Video', reason: 'schoolwork', student_message: 'Tutorial',
  requested_duration: '30m', created_at: '2026-09-10T10:00:00Z', expires_at: '2026-09-10T10:30:00Z', resolved_at: null,
  status: 'pending', grant: null,
}
describe('access request lifecycle presentation', () => {
  it('removes pending actions exactly at the deadline and for all resolved states', () => {
    expect(pendingAccess(request, Date.parse(request.expires_at) - 1)).toBe(true)
    expect(pendingAccess(request, Date.parse(request.expires_at))).toBe(false)
    for (const status of ['approved', 'denied', 'expired', 'cancelled'] as const) {
      expect(pendingAccess({ ...request, status }, Date.parse(request.created_at))).toBe(false)
    }
  })
  it('shows only active unexpired grants as currently allowed', () => {
    const granted: AccessRequest = { ...request, status: 'approved', grant: { id: 'grant', status: 'active', expires_at: request.expires_at, granted_by: 'Teacher' } }
    expect(activeAccess(granted, Date.parse(request.created_at))).toBe(true)
    expect(activeAccess(granted, Date.parse(request.expires_at))).toBe(false)
    for (const status of ['revoked', 'expired'] as const) expect(activeAccess({ ...granted, grant: { ...granted.grant!, status } }, Date.parse(request.created_at))).toBe(false)
  })
})
