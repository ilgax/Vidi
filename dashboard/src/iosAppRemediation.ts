export interface IOSAppRemediation {
  id: string
  state: string
  rejection_count: number
  automatic_attempts_exhausted: boolean
  manual_attempt: boolean
  next_retry_at?: string
  completed_at?: string
  reason?: string
  retry_available: boolean
}

export function remediationStatus(remediation: IOSAppRemediation): string {
  const known = ['confirming', 'confirmed', 'management_requested', 'awaiting_user', 'managed', 'removal_ready', 'removal_requested', 'verifying_removal', 'removed', 'rejected', 'exhausted', 'canceled', 'failed']
  return known.includes(remediation.state) ? remediation.state : 'pending'
}
