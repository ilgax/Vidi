import type {IOSDNSSnapshot} from './iosDnsConfig'
import {vidiPublicUrl} from './vidiOrigin'

export interface EnrollmentToken {
  target_platform?: 'android' | 'ios' | null
  ios_dns_config?: IOSDNSSnapshot | null
  ios_dns_source?: 'default' | 'custom' | 'legacy' | null
  id: string
  token: string
  student_id: string
  expires_at: string
  used_at: string | null
  device_id: string | null
}

export function tokenStatus(token: EnrollmentToken, now = Date.now()): 'used' | 'expired' | 'active' {
  if (token.used_at) return 'used'
  return new Date(token.expires_at).getTime() <= now ? 'expired' : 'active'
}

export function profileUrl(token: string): string {
  return vidiPublicUrl(`/api/mdm/profile/${token}`)
}

export function validExpiration(minutes: number): boolean {
  return Number.isInteger(minutes) && minutes >= 1 && minutes <= 10080
}
