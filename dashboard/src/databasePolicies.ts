export interface DatabasePolicy {
  kind: 'compression' | 'retention'; days: number; schedule_seconds: number
  current_days: number | null; current_schedule_seconds: number | null
  job_id: number | null; scheduled: boolean | null; configuration_match: boolean
  job_supported: boolean; job_state: 'Running' | 'Scheduled' | 'Paused' | 'Unknown'
  last_run: 'Success' | 'Failed' | 'Unknown'; last_started_at: number | null
  last_success_at: number | null; next_start_at: number | null
  total_runs: number; total_failures: number; ready: boolean; can_repair: boolean
}
export interface DatabasePolicySnapshot {
  format: 1; available: true; observed_at: number; fingerprint: string
  inspection_id: string; host_revision: string; inspected_at: number
  recovering: boolean; table_supported: boolean; compression_enabled: boolean; compression_settings_match: boolean
  total_chunks: number; compressed_chunks: number; retention_eligible: number; compression_eligible: number
  policies: DatabasePolicy[]
}
