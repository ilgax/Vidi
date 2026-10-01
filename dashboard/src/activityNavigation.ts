import type { LocationQuery, RouteLocationRaw } from 'vue-router'
export const deviceSections = [
  'overview',
  'apps',
  'protection',
  'settings',
] as const
export const activitySections = [
  'overview',
  'screen-time',
  'media',
  'network',
  'blocks',
] as const
export type ActivitySection = (typeof activitySections)[number]
export const queryValue = (value: LocationQuery[string]): string =>
  typeof value === 'string' ? value : ''
export function activityLocation(
  section: ActivitySection = 'overview',
  deviceId?: string,
  studentId?: string,
): RouteLocationRaw {
  return {
    path: `/activity/${section}`,
    query: {
      ...(deviceId ? { device_id: deviceId } : {}),
      ...(studentId ? { student_id: studentId } : {}),
    },
  }
}
// Each protection check opens the page where that component is managed or
// observed: remote management, app restrictions, or the network activity log.
export function protectionCheckLocation(
  check: 'management' | 'restrictions' | 'dns' | 'network',
  deviceId: string,
): RouteLocationRaw {
  if (check === 'management') return `/devices/${deviceId}/settings`
  if (check === 'restrictions') return `/devices/${deviceId}/apps`
  return activityLocation('network', deviceId)
}
export interface ActivityEvent {
  key: string
  timestamp: string
  type: 'media' | 'network' | 'blocked' | 'device'
  title: string
  subtitle?: string | null
  device_id: string
  device_name: string
  student_id: string
  student_name: string
  categories?: string[]
  reason?: string | null
  target: ActivitySection
  uploaded: number
  downloaded: number
  period_start: string
  connections: number
}
export function legacyDeviceLocation(
  id: string,
  hash: string,
): RouteLocationRaw | undefined {
  const section: Record<string, ActivitySection> = {
    '#screen-time': 'screen-time',
    '#media': 'media',
    '#media-activity': 'media',
    '#network': 'network',
    '#dns-logs': 'network',
    '#browsing-activity': 'network',
    '#blocks': 'blocks',
    '#user-switches': 'overview',
  }
  if (section[hash]) return activityLocation(section[hash], id)
  if (['#vpn-recovery', '#dns-retry', '#profile-integrity'].includes(hash))
    return `/devices/${id}/protection`
  if (hash === '#app-compliance') return `/devices/${id}/apps`
}
