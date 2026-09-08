export interface Incident {
  app_compliance?: {
    bundle_id: string
    display_name: string
    first_detected_at?: string
    last_detected_at?: string
    observed_at?: string
    resolution_reason?: string
  }
  interval?: {
    background_at: string
    returned_at: string
    duration_ms: number | null
    observed_at: string
  }
  id: string
  type: string
  audience: 'teacher' | 'dev' | 'both'
  component: string
  severity: 'info' | 'warning' | 'critical'
  state: 'detected' | 'recovering' | 'active' | 'resolved'
  student_id: string | null
  device_id: string | null
  student_name: string
  device_name: string
  first_seen_at: string
  last_seen_at: string
  resolved_at: string | null
  healthy_since: string | null
  acknowledged: boolean
  requires_attention: boolean
  suppressed: boolean
  suppression_reason: string
  occurrence_count: number
  recovery_count: number
  affected_count: number
  impacted: boolean
  root_id: string | null
  version: number
  details?: Record<string, unknown>
}
export interface IncidentEvent {
  id: number
  kind: string
  occurred_at: string
  details: Record<string, unknown>
}
export interface IncidentDetail {
  incident: Incident
  events: IncidentEvent[]
  has_more_events: boolean
  has_more_affected: boolean
  affected: {
    student_id: string
    device_id: string
    student_name: string
    device_name: string
    recovered_at: string | null
  }[]
}
export function isAttention(i: Incident): boolean {
  return (
    i.state !== 'resolved' &&
    !i.suppressed &&
    !i.root_id &&
    (i.severity === 'critical' ||
      (i.severity === 'warning' && i.requires_attention))
  )
}
export function attentionBadge(items: Incident[]): number {
  return items.filter((i) => isAttention(i) && !i.acknowledged).length
}
export function mergeIncident(
  items: Incident[],
  updated: Incident,
): Incident[] {
  const old = items.find((i) => i.id === updated.id)
  if (old && old.version > updated.version) return items
  return items.map((i) => (i.id === updated.id ? updated : i))
}
