export type AccessDuration = '10m' | '30m' | '1h' | 'day'
export interface AccessRequest {
  id: string
  student_id: string
  student_name: string
  device_id: string
  device_name: string
  package_name: string
  app_label: string
  reason: 'schoolwork' | 'teacher' | 'break' | 'other'
  student_message: string
  requested_duration: AccessDuration
  created_at: string
  expires_at: string
  resolved_at: string | null
  status: 'pending' | 'approved' | 'denied' | 'expired' | 'cancelled'
  grant: null | { id: string; expires_at: string; status: 'active' | 'expired' | 'revoked'; granted_by: string }
}
export const pendingAccess = (r: AccessRequest, now: number) => r.status === 'pending' && Date.parse(r.expires_at) > now
export const activeAccess = (r: AccessRequest, now: number) => r.grant?.status === 'active' && Date.parse(r.grant.expires_at) > now
