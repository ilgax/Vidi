import type { SecureLockHealth } from './secureLock'
import type { VpnRecoveryHealth } from './vpnRecovery'
export interface Device {
  id: string
  student_id: string
  udid: string
  platform: string
  name: string | null
  model: string | null
  os_version: string | null
  last_checkin: string | null
  last_management_checkin: string | null
  last_dns_at: string | null
  last_private_relay_attempt_at: string | null
  last_ip: string | null
  last_asn: string | null
  last_ip_type: string | null
  enrollment_status: 'enrolled' | 'removed'
  management_status: 'online' | 'offline'
  dns_status: 'active' | 'silent' | 'degraded' | 'unknown'
  vpn_suspected: boolean
  enrolled_at: string
  dev_portal_blocked?: boolean
  locked_until: string | null
  lock_revision: number
  command_delivery?: 'sent' | 'pending_reconciliation'
  protection_health: ProtectionHealth | null
  protection_health_reported_at: string | null
  integrity: DeviceIntegrity | null
  ios?: IOSDeviceStatus | null
  app_update?: AppUpdateStatus | null
}
// Teachers receive only the status (required is reported as outdated); build
// numbers are present for the dev dashboard alone.
export interface AppUpdateStatus {
  status: 'current' | 'outdated' | 'required' | 'unknown'
  version?: string
  version_code?: number
  latest_release?: string | null
  latest_version_code?: number | null
  restricted_version_code?: number | null
}
export function appIsOutdated(update: AppUpdateStatus | null | undefined): boolean {
  return update?.status === 'outdated' || update?.status === 'required'
}
export interface ProtectionHealth {
  accessibility?: 'enabled' | 'disabled' | 'not_setup' | 'unknown'
  secure_lock?: SecureLockHealth
  vpn_recovery?: VpnRecoveryHealth
  vpn: 'active' | 'inactive' | 'unknown'
  device_admin: 'active' | 'inactive'
  notifications: 'allowed' | 'denied' | 'not_required'
  notification_access?: 'allowed' | 'denied' | 'unknown'
  android_profile_count?: number
  full_screen_intent: 'allowed' | 'denied' | 'not_required'
  private_dns: 'off' | 'opportunistic' | 'hostname' | 'unknown'
  usage_access?: 'allowed' | 'denied' | 'unknown'
  dns_protection?: 'monitored' | 'degraded'
  overlay_permission?: 'allowed' | 'denied' | 'unknown'
  overall: 'healthy' | 'degraded'
}
export interface DeviceIntegrity {
  state: 'trusted' | 'untrusted' | 'unavailable' | 'unknown'
  app_recognition_verdict?: string | null
  device_integrity_verdicts?: string[]
  version_code?: number
  last_attempted_at?: string | null
  last_success_at?: string | null
  last_error_category?: string
  last_error_message?: string
}
export interface IOSProfile {
  identifier: string
  display_name: string
  state: 'current' | 'missing' | 'outdated' | 'unknown'
  desired_revision: number
  observed_payload_identifier?: string | null
  observed_payload_uuid?: string | null
  observed_payload_version?: number | null
}
export interface IOSDeviceStatus {
  mdm_state: string
  last_mdm_contact: string | null
  os_version?: string | null
  model?: string | null
  battery_level?: number | null
  available_storage?: number
  profiles: IOSProfile[]
  inventory_timestamp: string | null
  installed_apps_timestamp: string | null
  inventory_state: 'not_requested' | 'pending' | 'success' | 'failed'
  profiles_state: 'not_requested' | 'pending' | 'success' | 'failed'
  apps_state: 'not_requested' | 'pending' | 'success' | 'failed'
  dns_state: 'not_requested' | 'waiting' | 'healthy' | 'missing'
  dns_last_activity?: string | null
  management_removed: boolean
}
export interface IOSApp {
  bundle_id: string
  name: string
  version: string | null
  captured_at: string
}

export interface TeacherProtection {
  classification: 'healthy' | 'device' | 'vidi' | 'offline'
  state: 'active' | 'needs_attention' | 'unavailable' | 'checking'
  checks: {
    name: 'management' | 'restrictions' | 'dns' | 'network'
    state: TeacherProtection['state']
  }[]
  can_retry: boolean
  can_relaunch: boolean
  can_retry_dns: boolean
  can_repair_profile: boolean
}
